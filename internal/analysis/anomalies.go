package analysis

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"qmc-attendance/internal/api"
)

// AnomalyKind 是异常类型。
type AnomalyKind string

const (
	AnomalyMissing    AnomalyKind = "缺卡"  // 服务端明确标记缺卡
	AnomalyNotClocked AnomalyKind = "未打卡" // 今天已过正常时间仍没有打卡记录，不是缺卡
	AnomalyLate       AnomalyKind = "迟到"
	AnomalyEarly      AnomalyKind = "早退"
	AnomalyInvalid    AnomalyKind = "无效打卡"
	AnomalyUnverified AnomalyKind = "待核实" // 过去日期没有打卡也没有明确结论
)

// Anomaly 是一条去重后的异常提醒；只含考勤字段，不含身份、凭据或地点。
type Anomaly struct {
	Date     string      `json:"date"`
	Shift    string      `json:"shift"`
	Kind     AnomalyKind `json:"kind"`
	Expected string      `json:"expected,omitempty"` // 该场次的正常时间
	Actual   string      `json:"actual,omitempty"`   // 实打卡时间
	State    string      `json:"state,omitempty"`    // 服务端状态文案
}

// Anomalies 是异常检查结果。
type Anomalies struct {
	Range         string    `json:"range"`
	AsOf          string    `json:"as_of"`
	CheckedDays   int       `json:"checked_days"` // 范围内有需打卡场次的日期数
	DataComplete  bool      `json:"data_complete"`
	MissingMonths []string  `json:"missing_months,omitempty"`
	Items         []Anomaly `json:"items"`
}

// anomalyKinds 把统一状态映射为异常类型；其余状态不是异常。
var anomalyKinds = map[Status]AnomalyKind{
	StatusMissing:    AnomalyMissing,
	StatusNotClocked: AnomalyNotClocked,
	StatusLate:       AnomalyLate,
	StatusEarly:      AnomalyEarly,
	StatusInvalid:    AnomalyInvalid,
	StatusUnverified: AnomalyUnverified,
}

// FindAnomalies 找出范围内的异常，按「账号 + 日期 + 场次 + 异常类型」去重。
// 未到时间、未来日期、无需打卡与没有明确结论的状态不会被推断成缺卡。
func FindAnomalies(days []api.HistoryDay, account, label string, now time.Time) Anomalies {
	result := Anomalies{Range: label, AsOf: now.Format(time.DateOnly), DataComplete: true, Items: []Anomaly{}}
	seen := make(map[string]bool)
	for _, day := range days {
		if len(day.Records) > 0 {
			result.CheckedDays++
		}
		for _, record := range day.Records {
			kind, isAnomaly := anomalyKinds[Classify(record, day.Date, now)]
			if !isAnomaly {
				continue
			}
			shift := ShiftName(record)
			// 同方向不同正常时刻是两场：键里带上该场次的正常时刻。
			key := account + "|" + day.Date + "|" + shift + "|" + record.NormalTime + "|" + string(kind)
			if seen[key] {
				continue
			}
			seen[key] = true
			result.Items = append(result.Items, Anomaly{
				Date: day.Date, Shift: shift, Kind: kind, Expected: NormalTimeOf(record),
				Actual: ActualTimeOf(record), State: record.State,
			})
		}
	}
	slices.SortStableFunc(result.Items, func(left, right Anomaly) int {
		return cmp.Or(cmp.Compare(left.Date, right.Date), cmp.Compare(shiftOrder(left.Shift), shiftOrder(right.Shift)),
			cmp.Compare(left.Kind, right.Kind))
	})
	return result
}

func shiftOrder(shift string) int {
	switch shift {
	case "上班":
		return 0
	case "下班":
		return 1
	}
	return 2
}

// CountByKind 统计各异常类型的条数，用于文本摘要。
func (a Anomalies) CountByKind() map[AnomalyKind]int {
	counts := make(map[AnomalyKind]int)
	for _, item := range a.Items {
		counts[item.Kind]++
	}
	return counts
}

// FormatAnomalies 渲染异常提醒文本；只在终端展示，不推送。
func FormatAnomalies(result Anomalies) string {
	lines := []string{fmt.Sprintf("考勤异常检查（%s，截至 %s）", result.Range, result.AsOf)}
	lines = append(lines, fmt.Sprintf("已检查 %d 天有需打卡场次的记录。", result.CheckedDays))
	if len(result.MissingMonths) > 0 {
		lines = append(lines, fmt.Sprintf("数据不完整：%s 没有拿到完整明细，这部分日期不作判断。", joinMonths(result.MissingMonths)))
	}
	if len(result.Items) == 0 {
		lines = append(lines, "未发现异常（还没到正常时间的场次不计缺卡）。")
	}
	for _, item := range result.Items {
		lines = append(lines, FormatAnomaly(item))
	}
	lines = append(lines, "仅在终端展示：不推送通知，也不自动补卡。")
	return joinLines(lines)
}

// FormatAnomaly 渲染一条异常提醒。
func FormatAnomaly(item Anomaly) string {
	detail := ""
	switch item.Kind {
	case AnomalyMissing, AnomalyNotClocked, AnomalyUnverified:
		if item.Expected != "" {
			detail = "正常时间 " + item.Expected
		}
		if item.Actual != "" {
			detail = joinParts(detail, "实际 "+item.Actual)
		}
	default:
		detail = joinParts(timePart("正常时间 ", item.Expected), timePart("实际 ", item.Actual))
	}
	if detail != "" {
		detail = "（" + detail + "）"
	}
	return fmt.Sprintf("  %s  %s  %s%s", item.Date, item.Shift, item.Kind, detail)
}

func timePart(prefix, value string) string {
	if value == "" {
		return ""
	}
	return prefix + value
}

func joinParts(parts ...string) string {
	joined := ""
	for _, part := range parts {
		if part == "" {
			continue
		}
		if joined != "" {
			joined += "，"
		}
		joined += part
	}
	return joined
}
