package analysis

import (
	"testing"
	"time"

	"qmc-attendance/internal/api"
)

// 缺卡只认服务端明确标记且场次已到正常时间的记录；其余情况不推断。
func TestClassifyNeverInfersMissing(t *testing.T) {
	now := time.Date(2026, 3, 5, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		record api.HistoryRecord
		date   string
		want   Status
	}{
		{"过去日期服务端标记缺卡", api.HistoryRecord{ShiftType: api.ShiftOnDuty, ClockState: api.ClockMissingCard, NormalTime: "08:30"}, "2026-03-04", StatusMissing},
		{"今天已过正常时间且标记缺卡", api.HistoryRecord{ShiftType: api.ShiftOnDuty, ClockState: api.ClockMissingCard, NormalTime: "08:30"}, "2026-03-05", StatusMissing},
		{"今天未到正常时间不算缺卡", api.HistoryRecord{ShiftType: api.ShiftOnDuty, ClockState: api.ClockMissingCard, NormalTime: "18:00"}, "2026-03-05", StatusNotYet},
		{"今天正常时间缺失不推断", api.HistoryRecord{ShiftType: api.ShiftOnDuty, ClockState: api.ClockMissingCard}, "2026-03-05", StatusUnverified},
		{"未来日期不算缺卡", api.HistoryRecord{ShiftType: api.ShiftOnDuty, ClockState: api.ClockMissingCard, NormalTime: "08:30"}, "2026-03-06", StatusNotYet},
		{"过去日期没有打卡也没有结论", api.HistoryRecord{ShiftType: api.ShiftOnDuty, ClockState: api.ClockNotClockedIn, NormalTime: "18:00"}, "2026-03-04", StatusUnverified},
		{"今天已过正常时间仍未打卡", api.HistoryRecord{ShiftType: api.ShiftOnDuty, ClockState: api.ClockNotClockedIn, NormalTime: "08:30"}, "2026-03-05", StatusNotClocked},
		{"今天未到正常时间", api.HistoryRecord{ShiftType: api.ShiftOnDuty, ClockState: api.ClockNotClockedIn, NormalTime: "18:00"}, "2026-03-05", StatusNotYet},
		{"未来日期未打卡", api.HistoryRecord{ShiftType: api.ShiftOnDuty, ClockState: api.ClockNotClockedIn, NormalTime: "18:00"}, "2026-03-06", StatusNotYet},
		{"补卡算正常", api.HistoryRecord{ShiftType: api.ShiftOnDuty, ClockState: api.ClockCorrection}, "2026-03-04", StatusNormal},
		{"未知状态码待核实", api.HistoryRecord{ShiftType: api.ShiftOnDuty, ClockState: 99}, "2026-03-04", StatusUnverified},
		{"外勤待生效", api.HistoryRecord{ShiftType: api.ShiftOnDuty, ClockState: api.ClockToBeEffective}, "2026-03-04", StatusPending},
	}
	for _, item := range cases {
		if got := Classify(item.record, item.date, now); got != item.want {
			t.Errorf("%s: Classify = %q, want %q", item.name, got, item.want)
		}
	}
}

// 一天里最需要关注的状态代表这一天；没有需打卡场次是无需打卡。
func TestDayStatusPicksMostSevere(t *testing.T) {
	now := time.Date(2026, 3, 5, 10, 0, 0, 0, time.UTC)
	day := api.HistoryDay{Date: "2026-03-05", Records: []api.HistoryRecord{
		{ShiftType: api.ShiftOnDuty, ClockState: api.ClockSuccess, ActualTime: "08:20"},
		{ShiftType: api.ShiftOffDuty, ClockState: api.ClockMissingCard, NormalTime: "18:00"},
	}}
	if got := DayStatus(day, now); got != StatusNormal {
		t.Fatalf("DayStatus = %q, want %q（上班正常，下班还没到时间）", got, StatusNormal)
	}
	day.Records[0].ClockState = api.ClockLate
	if got := DayStatus(day, now); got != StatusLate {
		t.Fatalf("DayStatus = %q, want %q", got, StatusLate)
	}
	if got := DayStatus(api.HistoryDay{Date: "2026-03-05"}, now); got != StatusNone {
		t.Fatalf("DayStatus = %q, want %q", got, StatusNone)
	}
}
