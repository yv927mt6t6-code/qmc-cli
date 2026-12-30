package analysis

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
)

func TestFilterSlotsUsesRawCodeAndOnlyValidTimes(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	month, err := MonthPeriod("", now)
	if err != nil {
		t.Fatal(err)
	}
	corrected := api.HistoryRecord{ShiftType: api.ShiftOnDuty, Shift: "上班（张三）", ClockState: api.ClockCorrection,
		State: "示例园区", NormalTime: "08:30", ActualTime: "08:27:15"}
	other := corrected
	other.ClockState = api.ClockSuccess
	other.State = "补卡（正常）"
	badTime := corrected
	badTime.NormalTime, badTime.ActualTime = "示例园区", "张三"
	days := []api.HistoryDay{
		{Date: "2025-12-31", Records: []api.HistoryRecord{corrected}},
		{Date: "2026-01-01", Records: []api.HistoryRecord{other, corrected, badTime}},
		{Date: "2026-01-02", Records: []api.HistoryRecord{corrected}},
	}
	report, ok := FilterSlots(days, month.Clip(now), api.ClockCorrection)
	if !ok || report.SlotCount != 2 || report.DateCount != 1 || len(report.Items) != 2 ||
		report.Items[0].ActualTime != "08:27:15" || report.Items[1].NormalTime != "" || report.Items[1].ActualTime != "" {
		t.Fatalf("场次或时间错误：%+v", report)
	}
	if Classify(corrected, days[1].Date, now) != StatusNormal || report.Items[0].Status != StatusCorrected {
		t.Fatal("报表的正常口径与补卡筛选应分别保留")
	}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	text := FormatSlots(report)
	if !strings.Contains(text, "正常时间 08:30，实际 08:27:15") {
		t.Errorf("未分别展示正常与实际时间：%s", text)
	}
	for _, value := range []string{"张三", "示例园区", "2025-12-31", "2026-01-02"} {
		if strings.Contains(text+string(data), value) {
			t.Errorf("不应展示 %q：%s\n%s", value, text, data)
		}
	}
}

func TestFilterSlotsExcludesPendingFieldWork(t *testing.T) {
	period := Period{Label: "2026-03", Start: "2026-03-01", End: "2026-03-05"}
	days := []api.HistoryDay{{Date: period.End, Records: []api.HistoryRecord{
		{ShiftType: api.ShiftOffDuty, ClockState: api.ClockToBeEffective, State: "外勤", ActualTime: "18:05"},
	}}}
	for _, state := range []int{api.ClockField, api.ClockGoOut} {
		report, ok := FilterSlots(days, period, state)
		if !ok || report.Items == nil || !strings.Contains(FormatSlots(report), "没有匹配的考勤场次") {
			t.Errorf("待生效不应计入：%+v", report)
		}
	}
	if _, ok := FilterSlots(days, period, api.ClockToBeEffective); ok {
		t.Error("不应允许把待生效作为已生效场次查询")
	}
}
