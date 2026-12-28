package web

import (
	"testing"

	"qmc-attendance/internal/api"
)

func TestWorkDurationSuffix(t *testing.T) {
	tests := []struct {
		name    string
		records []api.CheckinRecord
		want    string
	}{
		{name: "秒数借位取整分钟", records: []api.CheckinRecord{
			{ShiftType: 1, Clocked: true, ClockTime: "08:15:30"},
			{ShiftType: 2, Clocked: true, ClockTime: "16:15:29"},
		}, want: "，共计工作时长：7小时59分"},
		{name: "整小时", records: []api.CheckinRecord{
			{ShiftType: 1, Clocked: true, ClockTime: "08:00"},
			{ShiftType: 2, Clocked: true, ClockTime: "16:00"},
		}, want: "，共计工作时长：8小时00分"},
		{name: "未完成保留原文", records: []api.CheckinRecord{
			{ShiftType: 1, Clocked: true, ClockTime: "08:00"},
			{ShiftType: 2, Clocked: false},
		}, want: ""},
		{name: "时间缺失", records: []api.CheckinRecord{
			{ShiftType: 1, Clocked: true, ClockTime: "08:00"},
			{ShiftType: 2, Clocked: true},
		}, want: ""},
		{name: "时间无效", records: []api.CheckinRecord{
			{ShiftType: 1, Clocked: true, ClockTime: "不是时间"},
			{ShiftType: 2, Clocked: true, ClockTime: "16:00"},
		}, want: ""},
		{name: "倒置且无跨日依据", records: []api.CheckinRecord{
			{ShiftType: 1, Clocked: true, ClockTime: "18:00"},
			{ShiftType: 2, Clocked: true, ClockTime: "08:00"},
		}, want: ""},
		{name: "倒置且有跨日日期", records: []api.CheckinRecord{
			{ShiftType: 1, Clocked: true, ClockTime: "22:00", ClockDate: "2026-12-28 20:00:00"},
			{ShiftType: 2, Clocked: true, ClockTime: "06:00", ClockDate: "2026-12-29 08:00:00"},
		}, want: "，共计工作时长：8小时00分"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := workDurationSuffix(test.records); got != test.want {
				t.Fatalf("workDurationSuffix() = %q, want %q", got, test.want)
			}
		})
	}
}
