package flow

import (
	"context"
	"errors"
	"fmt"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/log"
	"strings"
	"time"
)

var ErrUnconfirmed = errors.New("签到结果无法确认，已停止重试，请先查询今日记录")

type submission struct {
	slot       int
	before     map[string]any
	started    time.Time
	opened     time.Time
	now        func() time.Time
	sleep      func(time.Duration)
	beforePost func(time.Time) error
}

func (attempt submission) review(ctx context.Context, client CheckinClient, uncertain bool) (map[string]any, bool) {
	if ctx.Err() != nil {
		return nil, false
	}
	after, err := QueryState(ctx, client)
	finished := attempt.now()
	if err != nil || finished.Format(time.DateOnly) != attempt.started.Format(time.DateOnly) {
		return nil, false
	}
	record, ok := api.RecordForSlot(after, attempt.slot)
	if !ok {
		return nil, false
	}
	if uncertain {
		lower := attempt.started
		if !attempt.opened.IsZero() {
			lower = attempt.opened
		}
		stamp, err := time.ParseInLocation(time.DateTime, attempt.started.Format(time.DateOnly)+" "+record.ClockTime, attempt.started.Location())
		if err != nil || stamp.Before(lower.Truncate(time.Second)) || stamp.After(finished) {
			return nil, false
		}
	}
	if record.ClockDate != "" {
		stamp, err := time.ParseInLocation(time.DateTime, record.ClockDate, attempt.started.Location())
		if err != nil || stamp.Format(time.DateOnly) != attempt.started.Format(time.DateOnly) || stamp.Format(time.TimeOnly) != record.ClockTime {
			return nil, false
		}
	}
	for _, prior := range api.ParseCheckinRecords(attempt.before) {
		if prior.ShiftType != attempt.slot {
			continue
		}
		if prior.DailyID != "" && record.DailyID != "" && prior.DailyID != record.DailyID {
			return nil, false
		}
		if prior.Clocked && prior.ClockTime == record.ClockTime {
			return nil, false
		}
	}
	return after, true
}

func (attempt submission) submit(ctx context.Context, client CheckinClient, picked api.PickedLocation) (map[string]any, error) {
	lng, lat := picked.Lng, picked.Lat
	anchor := picked.Center
	attempts := SubmitAttempts
	var lastError error
	for number := 1; number <= attempts; number++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		submitted := attempt.now()
		if submitted.Format(time.DateOnly) != attempt.started.Format(time.DateOnly) {
			return nil, errors.New("已跨日，请重新查询考勤状态")
		}
		if attempt.opened.IsZero() {
			attempt.opened = attempt.started
		}
		attempt.started = submitted
		if attempt.beforePost != nil {
			if err := attempt.beforePost(submitted); err != nil {
				return nil, err
			}
		}
		_, err := client.SubmitClock(ctx, lng, lat, "0", "", "")
		if err == nil {
			after, confirmed := attempt.review(ctx, client, false)
			if !confirmed {
				return nil, nil
			}
			return after, nil
		}
		if _, rejected := errors.AsType[*api.SubmitRejected](err); !rejected {
			if after, ok := attempt.review(ctx, client, true); ok {
				return after, nil
			}
			return nil, fmt.Errorf("%w：%w", ErrUnconfirmed, err)
		}
		lastError = err
		log.Info(fmt.Sprintf("提交签到被拒绝（第 %d/%d 次）", number, attempts))
		if number == attempts {
			break
		}
		delay := 5 * time.Second
		message := err.Error()
		switch {
		case strings.Contains(message, "外勤"):
			lng = lng*0.5 + anchor[0]*0.5
			lat = lat*0.5 + anchor[1]*0.5
			log.Info("坐标超出考勤范围，向圆心收敛后重试")
			delay = 2 * time.Second
		// 这里匹配的是服务端原话（「N 秒内不能再次打卡」），不是本程序的说法。
		case strings.Contains(message, "秒内不能再次打卡"):
			log.Info("  → 触发提交限流，等待 8 秒后重试")
			delay = 8 * time.Second
		}
		if attempt.sleep != nil {
			attempt.sleep(delay)
		} else {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
		}
	}
	return nil, fmt.Errorf("提交签到连续 %d 次失败: %w", attempts, lastError)
}
