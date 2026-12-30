package analysis

import (
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
)

func pair(date, in, out string) api.HistoryDay {
	return api.HistoryDay{Date: date, Records: []api.HistoryRecord{
		{ShiftType: api.ShiftOnDuty, ClockState: api.ClockSuccess, ActualTime: in, NormalTime: "08:00"},
		{ShiftType: api.ShiftOffDuty, ClockState: api.ClockSuccess, ActualTime: out, NormalTime: "18:00"},
	}}
}

// 跨度只由有效配对计算；时间无效、下班早于上班、缺一侧都不参与。
func TestSummarizeCountsOnlyValidPairs(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
	period, _ := MonthPeriod("2026-12", now)
	days := []api.HistoryDay{
		pair("2026-12-01", "08:00", "18:00"),       // 600 分钟，不超过 10 小时
		pair("2026-12-02", "08:00", "18:01"),       // 601
		pair("2026-12-03", "08:00:30", "19:01:00"), // 660，截到整分钟
		pair("2026-12-04", "08:00", "20:01"),       // 721
		pair("2026-12-05", "19:00", "08:00"),       // 下班早于上班
		pair("2026-12-06", "ab:cd", "18:00"),       // 无效时间
		pair("2026-12-07", "08:00", ""),            // 缺一侧
		{Date: "2026-12-08"},
		{Date: "2026-12-09", Records: []api.HistoryRecord{{ShiftType: api.ShiftOnDuty, ClockState: api.ClockAskForLeave}}},
		pair("2026-11-30", "08:00", "18:00"), // 区间外
	}
	stats := Summarize(days, period, 0, nil, now)
	// 打卡完整看的是有没有实打卡：12-05 两个时间都有（只是不成对），12-06 时间无效、12-07 缺一侧。
	if stats.ExpectedDays != 8 || stats.CompleteDays != 5 || stats.PairedDays != 4 || stats.ExcusedSlots != 1 {
		t.Fatalf("天数统计错误：%+v", stats)
	}
	// 平均下班：(1080 + 1081 + 1141 + 1201) / 4 = 1125 分钟 = 18:45。
	if stats.TotalSpanMinutes != 600+601+660+721 || stats.AvgCheckIn != "08:00" || stats.AvgCheckOut != "18:45" {
		t.Fatalf("跨度与平均时间错误：%+v", stats)
	}
	if stats.LongestDate != "2026-12-04" || stats.LongestMinutes != 721 {
		t.Fatalf("最长一天错误：%s %d", stats.LongestDate, stats.LongestMinutes)
	}
	// 601 / 660 / 721 超过 10 小时；721 超过 11 小时（660 不严格大于）与 12 小时。
	if stats.Over10Hours != 3 || stats.Over11Hours != 1 || stats.Over12Hours != 1 {
		t.Fatalf("超长天数错误：%d / %d / %d", stats.Over10Hours, stats.Over11Hours, stats.Over12Hours)
	}
	if stats.MissingSlots != 0 || !stats.DataComplete || stats.NetMinutes != nil {
		t.Fatalf("其余统计错误：%+v", stats)
	}
}

// 净时长按天扣休且不为负；缺卡、待核实与数据不完整都要如实标注。
func TestSummarizeDeductAndIncompleteData(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
	period, _ := MonthPeriod("2026-12", now)
	days := []api.HistoryDay{
		pair("2026-12-01", "08:00", "18:00"),
		pair("2026-12-02", "08:00", "09:30"),
		{Date: "2026-12-03", Records: []api.HistoryRecord{
			{ShiftType: api.ShiftOnDuty, ClockState: api.ClockMissingCard, NormalTime: "08:00", State: "缺卡"},
			{ShiftType: api.ShiftOffDuty, ClockState: api.ClockNotClockedIn, NormalTime: "18:00"},
		}},
	}
	stats := Summarize(days, period, 60, nil, now)
	if stats.NetMinutes == nil || *stats.NetMinutes != 540+30 || stats.DeductMinutes != 60 {
		t.Fatalf("净时长错误：%+v", stats)
	}
	if stats.MissingSlots != 1 || stats.MissingDays != 1 || stats.PendingSlots != 1 {
		t.Fatalf("缺卡与待核实统计错误：%+v", stats)
	}
	stats = Summarize(days, period, 1000, nil, now)
	if stats.NetMinutes == nil || *stats.NetMinutes != 0 {
		t.Fatalf("扣休超过跨度时净时长应为 0：%+v", stats.NetMinutes)
	}
	stats = Summarize(days, period, 0, []string{"2026-12"}, now)
	if stats.DataComplete || strings.Join(stats.MissingMonths, ",") != "2026-12" || !strings.Contains(strings.Join(stats.Notes, "\n"), "数据不完整") {
		t.Fatalf("数据不完整应明确标注：%+v", stats)
	}
	stats = Summarize(nil, period, 0, nil, now)
	text := strings.Join(stats.Notes, "\n")
	if !strings.Contains(text, "数据不足") || !strings.Contains(text, "没有需要打卡") {
		t.Fatalf("空数据应标注数据不足：%q", text)
	}
	stats = Summarize(days, period, 0, nil, now)
	if !strings.Contains(FormatStats(stats), "不代表官方工时或加班") {
		t.Fatalf("报表应注明跨度不是官方工时：%s", FormatStats(stats))
	}
	previousDays := []api.HistoryDay{pair("2026-11-30", "08:00", "18:30")}
	comparison := Compare(Summarize(days, period, 0, nil, now), Summarize(previousDays, period.Previous(now), 0, nil, now))
	if comparison.Delta.TotalSpanMinutes != 60 || comparison.Delta.ExpectedDays != 2 || comparison.Previous.Label != "2026-11" ||
		!comparison.Previous.DataComplete {
		t.Fatalf("对比结果错误：%+v", comparison)
	}
}

// 今天还没到下班时间：不算缺卡，报表注明区间包含今天且没有有效配对。
func TestSummarizeTodayIsNotMissing(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	period, _ := MonthPeriod("2026-12", now)
	days := []api.HistoryDay{{Date: "2026-12-03", Records: []api.HistoryRecord{
		{ShiftType: api.ShiftOnDuty, ClockState: api.ClockSuccess, ActualTime: "08:20", NormalTime: "08:30"},
		{ShiftType: api.ShiftOffDuty, ClockState: api.ClockMissingCard, NormalTime: "18:00", State: "缺卡"},
	}}}
	stats := Summarize(days, period, 0, nil, now)
	if stats.MissingSlots != 0 || stats.PendingSlots != 1 || stats.PairedDays != 0 {
		t.Fatalf("今天未到时间的场次不该算缺卡：%+v", stats)
	}
	text := strings.Join(stats.Notes, "\n")
	if !strings.Contains(text, "区间包含今天") || !strings.Contains(text, "没有有效配对") {
		t.Fatalf("报表应注明区间包含今天且没有有效配对：%q", text)
	}
}
