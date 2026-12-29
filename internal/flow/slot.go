package flow

import (
	"context"
	"fmt"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/geo"
	"strings"
	"time"
)

// fallbackEffectiveTime 接口没下发有效时段时的兜底值。
var fallbackEffectiveTime = []string{"07:00:00-09:30:00", "08:30:00-17:30:00", "17:30:00-23:59:00"}

// ClockWindow 表示一个有效时段。
type ClockWindow struct {
	Start clock.Clock
	End   clock.Clock
}

// QueryState 查今天的签到状态。
func QueryState(ctx context.Context, client CheckinClient) (map[string]any, error) {
	result, err := client.QueryClock(ctx)
	if err != nil {
		return nil, err
	}
	state, _ := result["result"].(map[string]any)
	if state == nil {
		state = map[string]any{}
	}
	return state, nil
}

// SlotWindows 解析今天各场次的有效时段。
func SlotWindows(state map[string]any) map[int][]ClockWindow {
	raw, ok := state["effectiveTime"].([]any)
	if !ok || len(raw) == 0 {
		raw = make([]any, len(fallbackEffectiveTime))
		for index, item := range fallbackEffectiveTime {
			raw[index] = item
		}
	}
	windows := map[int][]ClockWindow{api.ShiftOnDuty: {}, api.ShiftOffDuty: {}}
	for index, item := range raw {
		text := geo.StringValue(item)
		parts := strings.SplitN(text, "-", 2)
		if len(parts) != 2 {
			continue
		}
		start, okStart := clock.ParseClock(parts[0])
		end, okEnd := clock.ParseClock(parts[1])
		if !okStart || !okEnd {
			continue
		}
		shift := api.ShiftOffDuty
		if index == 0 {
			shift = api.ShiftOnDuty
		}
		windows[shift] = append(windows[shift], ClockWindow{Start: start, End: end})
	}
	return windows
}

// DecideSlot 判断现在该不该签到、打哪个场次。
func DecideSlot(cfg *config.Config, state map[string]any, now time.Time) (slot int, reason string, shouldRun bool) {
	done := api.ClockedShifts(api.ParseCheckinRecords(state))
	slot = api.ShiftOffDuty
	label := "下班卡"
	if now.Hour() < cfg.MorningSlotEndHour {
		slot = api.ShiftOnDuty
		label = "上班卡"
	}
	windows := SlotWindows(state)
	current := clock.Clock{Hour: now.Hour(), Minute: now.Minute()}
	inWindow := false
	spans := []string{}
	for _, window := range windows[slot] {
		if clock.CompareClock(current, window.Start) >= 0 && clock.CompareClock(current, window.End) <= 0 {
			inWindow = true
		}
		spans = append(spans, fmt.Sprintf("%s-%s", window.Start, window.End))
	}
	if !inWindow {
		return 0, fmt.Sprintf("当前 %s 不在%s有效时段（%s），跳过", current, label, strings.Join(spans, "、")), false
	}
	record, hasRecord := done[slot]
	if slot == api.ShiftOnDuty {
		limit := clock.ParseHM(cfg.MorningDeadline, config.DefaultMorningDeadline)
		deadline := time.Date(now.Year(), now.Month(), now.Day(), limit.Hour, limit.Minute, 0, 0, now.Location())
		if now.After(deadline) {
			return 0, fmt.Sprintf("已过上班卡截止时间 %02d:%02d（当前 %s），跳过上班卡", limit.Hour, limit.Minute, now.Format("15:04")), false
		}
		if hasRecord {
			return 0, fmt.Sprintf("今日上班卡已打过（%s %s），跳过", record.ClockTime, record.State), false
		}
		return slot, "需要打上班卡", true
	}
	if hasRecord {
		return slot, fmt.Sprintf("补打下班卡（当前 %s %s，会覆盖该记录）", record.ClockTime, record.State), true
	}
	return slot, "需要打下班卡", true
}

// 复查时已有记录消失也不能视为可提交。下班卡只允许覆盖本轮开始前的记录，
// 以免首次查询较慢时，两次查询都读到另一进程刚提交的新下班卡。
func autoRecordChanged(slot int, initial, current map[string]any, runStart, now time.Time) bool {
	before, hadRecord := api.RecordForSlot(initial, slot)
	after, hasRecord := api.RecordForSlot(current, slot)
	if !hasRecord {
		return hadRecord
	}
	if !hadRecord || before.ClockTime != after.ClockTime || before.RecordID != after.RecordID || before.DailyID != after.DailyID {
		return true
	}
	elapsed, err := clock.ParseClockTime(after.ClockTime)
	if err != nil {
		return true
	}
	precision := time.Second
	if strings.Count(after.ClockTime, ":") == 1 {
		precision = time.Minute
	}
	stamp := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, int(elapsed/time.Second), 0, now.Location())
	return !stamp.Before(runStart.Truncate(precision))
}
