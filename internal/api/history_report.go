package api

import (
	"fmt"
	"strings"
)

// historyStatesSeparator 分隔同一天多条考勤状态。
const historyStatesSeparator = " / "

// HistoryStatusText 返回可展示的考勤状态；缺失时用待核实占位。
func HistoryStatusText(value string) string {
	if value == "" || value == "-" {
		return "待核实"
	}
	return value
}

// JoinHistoryStates 合并同一天各场次状态。
func JoinHistoryStates(values []string) string {
	states := make([]string, 0, len(values))
	for _, value := range values {
		states = append(states, HistoryStatusText(value))
	}
	return strings.Join(states, historyStatesSeparator)
}

// HistoryReport 是最近考勤的只读报告；ActualTime 为空表示没有实打卡，
// JSON 结果不含节点标识。
type HistoryReport struct {
	AsOf  string       `json:"as_of"`
	Days  int          `json:"days"`
	Items []HistoryDay `json:"items"`
}

// FormatHistoryText renders a one-line summary per attendance slot.
func FormatHistoryText(report HistoryReport) string {
	lines := []string{fmt.Sprintf("最近 %d 天考勤（截至 %s）", report.Days, report.AsOf)}
	for _, day := range report.Items {
		if len(day.Records) == 0 {
			lines = append(lines, fmt.Sprintf("%s  无需打卡记录", day.Date))
			continue
		}
		for _, record := range day.Records {
			actual := record.ActualTime
			if actual == "" {
				actual = "-"
			}
			state := record.State
			if state == "" || state == "-" {
				state = HistoryStatusText(state)
			}
			lines = append(lines, fmt.Sprintf("%s  %s  实际 %s  %s", day.Date, record.Shift, actual, state))
		}
	}
	return joinLines(lines)
}

func joinLines(lines []string) string {
	joined := ""
	for index, line := range lines {
		if index > 0 {
			joined += "\n"
		}
		joined += line
	}
	return joined
}
