package flow

import (
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"strings"
	"testing"
	"time"
)

func TestDecideSlotWindowComparison(t *testing.T) {
	cfg := &config.Config{MorningDeadline: "08:30", MorningSlotEndHour: 12}
	state := map[string]any{"effectiveTime": []any{"07:00:00-09:30:00", "08:30:00-17:30:00", "17:30:00-23:59:00"}}

	morning := time.Date(2026, 12, 21, 8, 20, 0, 0, time.Local)
	slot, reason, ok := DecideSlot(cfg, state, morning)
	if !ok || slot != api.ShiftOnDuty {
		t.Fatalf("08:20 应打上班卡，实际 slot=%d ok=%v reason=%s", slot, ok, reason)
	}

	// 08:29 仍在 07:00-09:30 时段内，且未过 08:30 截止时间
	inside := time.Date(2026, 12, 21, 8, 29, 0, 0, time.Local)
	slot, reason, ok = DecideSlot(cfg, state, inside)
	if !ok || slot != api.ShiftOnDuty {
		t.Fatalf("08:29 应打上班卡，实际 slot=%d ok=%v reason=%s", slot, ok, reason)
	}

	// 09:31 超出 09:30
	outside := time.Date(2026, 12, 21, 9, 31, 0, 0, time.Local)
	_, _, ok = DecideSlot(cfg, state, outside)
	if ok {
		t.Fatal("09:31 不应再处于上班时段")
	}

	// 过截止时间
	afterDeadline := time.Date(2026, 12, 21, 8, 45, 0, 0, time.Local)
	_, reason, ok = DecideSlot(cfg, state, afterDeadline)
	if ok {
		t.Fatal("过了上班卡截止时间应跳过")
	}
	if !strings.Contains(reason, "截止时间") {
		t.Fatalf("说明里应包含截止时间，实际: %s", reason)
	}
}

func TestDecideSlotOffDutyCanRepeat(t *testing.T) {
	cfg := &config.Config{MorningDeadline: "08:30", MorningSlotEndHour: 12}
	state := map[string]any{
		"effectiveTime": []any{"07:00:00-09:30:00", "08:30:00-17:30:00", "17:30:00-23:59:00"},
		"attCensusNodes": []any{
			map[string]any{"shiftType": float64(2), "clockTime": "18:10:00", "clockStateText": "正常"},
		},
	}
	evening := time.Date(2026, 12, 21, 19, 30, 0, 0, time.Local)
	slot, reason, ok := DecideSlot(cfg, state, evening)
	if !ok || slot != api.ShiftOffDuty {
		t.Fatalf("下班卡应可重复打，实际 slot=%d ok=%v reason=%s", slot, ok, reason)
	}
	if !strings.Contains(reason, "补打下班卡") {
		t.Fatalf("说明应提示补打，实际: %s", reason)
	}
}

func TestAutomaticMorningAlreadyClocked(test *testing.T) {
	cfg := &config.Config{MorningDeadline: "09:00", MorningSlotEndHour: 12}
	state := map[string]any{"effectiveTime": []any{"07:00-09:30", "08:30-17:30"}, "attCensusNodes": []any{map[string]any{"shiftType": float64(1), "clockTime": "08:02:00"}}}
	if _, reason, ok := DecideSlot(cfg, state, time.Date(2026, 12, 21, 8, 45, 0, 0, time.UTC)); ok || !strings.Contains(reason, "已打过") {
		test.Fatal("自动签到不能重复上班卡或按缺卡切换场次")
	}
}
