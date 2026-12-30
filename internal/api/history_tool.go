package api

import (
	"time"

	"qmc-attendance/internal/clock"
)

// HistoryToolItem 是 MCP 历史工具返回的按日考勤项。
// 它只保留展示需要的字段，不带服务端节点标识。
type HistoryToolItem struct {
	Date        string `json:"date"`
	CheckIn     string `json:"check_in"`
	CheckOut    string `json:"check_out"`
	Status      string `json:"status"`
	WorkMinutes *int   `json:"work_minutes,omitempty"`
}

// HistoryToolReport 是 qmc_att_history 的结构化结果。
type HistoryToolReport struct {
	AsOf  string            `json:"as_of"`
	Days  int               `json:"days"`
	Items []HistoryToolItem `json:"items"`
}

// noPunchStatus 是当天没有需要打卡的场次时的状态文案。
const noPunchStatus = "无需打卡"

// BuildHistoryToolReport 按同一对有效实打卡时间相减后截到整分钟，不扣午休。
// 缺卡、无需打卡或无效打卡不虚构时间或工时。
func BuildHistoryToolReport(report HistoryReport) HistoryToolReport {
	items := make([]HistoryToolItem, 0, len(report.Items))
	for _, day := range report.Items {
		item := HistoryToolItem{Date: day.Date, CheckIn: "-", CheckOut: "-", Status: historyDayStatus(day)}
		in, out := HistoryPunchPair(day)
		inTime, inOK := ValidPunchTime(in)
		outTime, outOK := ValidPunchTime(out)
		if inOK {
			item.CheckIn = in.ActualTime
		}
		if outOK {
			item.CheckOut = out.ActualTime
		}
		if inOK && outOK && outTime >= inTime {
			minutes := int((outTime - inTime) / time.Minute)
			item.WorkMinutes = &minutes
		}
		items = append(items, item)
	}
	return HistoryToolReport{AsOf: report.AsOf, Days: report.Days, Items: items}
}

// historyDayStatus 合并当天各场次状态；没有需要打卡的场次时说明无需打卡。
func historyDayStatus(day HistoryDay) string {
	if len(day.Records) == 0 {
		return noPunchStatus
	}
	states := make([]string, 0, len(day.Records))
	for _, record := range day.Records {
		states = append(states, record.State)
	}
	return JoinHistoryStates(states)
}

// HistoryPunchPair 取当天的一对打卡记录：上班场次与下班场次。
// 场次代码认不出来时退回按顺序取第一条与最后一条；只有一条记录时不成对。
func HistoryPunchPair(day HistoryDay) (*HistoryRecord, *HistoryRecord) {
	var in, out, first, last *HistoryRecord
	for index := range day.Records {
		record := &day.Records[index]
		switch record.ShiftType {
		case ShiftOnDuty:
			if in == nil {
				in = record
			}
		case ShiftOffDuty:
			out = record
		}
		if first == nil {
			first = record
		}
		last = record
	}
	if in == nil {
		in = first
	}
	if out == nil {
		out = last
	}
	if in == out {
		return nil, nil
	}
	return in, out
}

// ValidPunchTime 判断一条记录有没有可用的实打卡时间，返回当天第几秒的时长。
func ValidPunchTime(record *HistoryRecord) (time.Duration, bool) {
	if record == nil || record.ActualTime == "" {
		return 0, false
	}
	parsed, err := clock.ParseClockTime(record.ActualTime)
	if err != nil {
		return 0, false
	}
	return parsed, true
}
