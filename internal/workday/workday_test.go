package workday

import (
	"qmc-attendance/internal/config"
	"testing"
	"time"
)

func TestHolidayFlagParsing(t *testing.T) {
	cases := []struct {
		value    any
		expected bool
		ok       bool
	}{
		{"0", false, true},
		{"1", true, true},
		{float64(0), false, true},
		{float64(1), true, true},
		{"", false, false},
		{nil, false, false},
	}
	for _, item := range cases {
		got, ok := holidayFlag(item.value)
		if got != item.expected || ok != item.ok {
			t.Fatalf("holidayFlag(%v) = %v,%v，期望 %v,%v", item.value, got, ok, item.expected, item.ok)
		}
	}
}

func TestPlanRandomStartReturnsPlanInsideWindow(t *testing.T) {
	cfg := &config.Config{
		RandomStart:  true,
		WindowLead:   600,
		MorningStart: "08:18", MorningEnd: "08:25",
		EveningStart: "19:20", EveningEnd: "20:30",
	}
	now := time.Date(2026, 12, 21, 8, 15, 0, 0, time.Local)
	plan := Plan(cfg, now)
	if !plan.HasTarget {
		t.Fatal("08:15 触发应落在上班窗口的提前量内")
	}
	start := time.Date(2026, 12, 21, 8, 18, 0, 0, time.Local)
	end := time.Date(2026, 12, 21, 8, 25, 0, 0, time.Local)
	if plan.Target.Before(start) || plan.Target.After(end) {
		t.Fatalf("随机时刻 %s 超出窗口 %s - %s", plan.Target, start, end)
	}
	if plan.Delay <= 0 {
		t.Fatalf("08:15 触发应等待到窗口内的随机时刻，实际 delay=%d", plan.Delay)
	}
}
