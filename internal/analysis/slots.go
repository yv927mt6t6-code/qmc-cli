package analysis

import (
	"fmt"

	"qmc-attendance/internal/api"
)

// SlotReport 只统计月历中命中某个原始状态码的场次及其涉及的日期。
type SlotReport struct {
	Month      string         `json:"month"`
	Through    string         `json:"through"`
	ClockState int            `json:"clock_state"`
	Status     Status         `json:"status"`
	SlotCount  int            `json:"slot_count"`
	DateCount  int            `json:"date_count"`
	Items      []ExportRecord `json:"items"`
}

// Classify 会把补卡归入正常。这里直接匹配原始码，状态文案也只取本地定义。
var slotStatuses = map[int]Status{
	api.ClockAskForLeave:  StatusLeave,
	api.ClockCorrection:   StatusCorrected,
	api.ClockBusinessTrip: StatusTrip,
	api.ClockGoOut:        StatusGoOut,
	api.ClockField:        StatusField,
}

// FilterSlots 接收 ParseHistoryMonth 已按日期和节点标识去重的月历。
// 同一天可以有多次上班或下班，只在计算涉及日期数时合并日期。
func FilterSlots(days []api.HistoryDay, period Period, state int) (SlotReport, bool) {
	status, ok := slotStatuses[state]
	if !ok {
		return SlotReport{}, false
	}
	report := SlotReport{Month: period.Label, Through: period.End, ClockState: state, Status: status, Items: []ExportRecord{}}
	dates := make(map[string]bool)
	for _, day := range days {
		if !period.Contains(day.Date) {
			continue
		}
		for _, record := range day.Records {
			if record.ClockState != state {
				continue
			}
			if !knownShift(record) {
				return SlotReport{}, false
			}
			dates[day.Date] = true
			report.Items = append(report.Items, ExportRecord{
				Date: day.Date, Shift: ShiftName(record), Status: status,
				NormalTime: NormalTimeOf(record), ActualTime: ActualTimeOf(record),
			})
		}
	}
	report.SlotCount = len(report.Items)
	report.DateCount = len(dates)
	return report, true
}

// FormatSlots 在没有实打卡时间时不拿排班时间填充。
func FormatSlots(report SlotReport) string {
	lines := []string{fmt.Sprintf("%s场次（%s，截至 %s）", report.Status, report.Month, report.Through)}
	if len(report.Items) == 0 {
		lines = append(lines, "没有匹配的考勤场次。")
	}
	for _, item := range report.Items {
		detail := joinParts(timePart("正常时间 ", item.NormalTime), timePart("实际 ", item.ActualTime))
		if detail != "" {
			detail = "（" + detail + "）"
		}
		lines = append(lines, fmt.Sprintf("  %s  %s  %s%s", item.Date, item.Shift, item.Status, detail))
	}
	lines = append(lines, fmt.Sprintf("共 %d 个场次，涉及 %d 个日期。", report.SlotCount, report.DateCount))
	return joinLines(lines)
}
