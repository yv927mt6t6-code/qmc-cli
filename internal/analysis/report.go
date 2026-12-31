package analysis

import (
	"fmt"
	"slices"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/clock"
)

// 跨度阈值（分钟）：超过 10 / 11 / 12 小时。
const (
	TenHours    = 10 * 60
	ElevenHours = 11 * 60
	TwelveHours = 12 * 60
)

// Stats 是一个区间的考勤报表。
// 跨度只由当天一对有效的上下班实打卡相减得到，不扣午休，不代表官方工时或加班。
type Stats struct {
	Period
	AsOf             string      `json:"as_of"`
	DaysWithData     int         `json:"days_with_data"` // 拿到完整明细的日期数
	ExpectedDays     int         `json:"expected_days"`  // 应出勤：有需打卡场次的日期数
	CompleteDays     int         `json:"complete_days"`  // 打卡完整：每个需打卡场次都有实打卡时间
	MissingDays      int         `json:"missing_days"`
	MissingSlots     int         `json:"missing_slots"`
	LateDays         int         `json:"late_days"`
	EarlyDays        int         `json:"early_days"`
	ExcusedSlots     int         `json:"excused_slots"` // 请假 / 外出 / 出差 / 外勤 / 待生效的场次
	PendingSlots     int         `json:"pending_slots"` // 未到时间 / 未打卡 / 待核实的场次
	PairedDays       int         `json:"paired_days"`   // 有效配对的天数
	TotalSpanMinutes int         `json:"total_span_minutes"`
	DeductMinutes    int         `json:"deduct_minutes,omitempty"`
	NetMinutes       *int        `json:"net_minutes,omitempty"` // 扣休后的净时长估算，每日不低于 0
	AvgCheckIn       string      `json:"avg_check_in,omitempty"`
	AvgCheckOut      string      `json:"avg_check_out,omitempty"`
	LongestDate      string      `json:"longest_date,omitempty"`
	LongestMinutes   int         `json:"longest_minutes"`
	Over10Hours      int         `json:"over_10h_days"` // 严格超过阈值的有效配对天数
	Over11Hours      int         `json:"over_11h_days"`
	Over12Hours      int         `json:"over_12h_days"`
	DataComplete     bool        `json:"data_complete"`
	MissingMonths    []string    `json:"missing_months,omitempty"`
	Notes            []string    `json:"notes"`
	Compare          *Comparison `json:"compare,omitempty"`
}

// Comparison 是与上一同类型区间的对比。
type Comparison struct {
	Previous DeltaSource `json:"previous"`
	Delta    ReportDelta `json:"delta"`
}

// DeltaSource 是对比时上一期需要展示的字段。
type DeltaSource struct {
	Label            string `json:"label"`
	ExpectedDays     int    `json:"expected_days"`
	CompleteDays     int    `json:"complete_days"`
	MissingSlots     int    `json:"missing_slots"`
	TotalSpanMinutes int    `json:"total_span_minutes"`
	DataComplete     bool   `json:"data_complete"`
}

// ReportDelta 是本期减上一期的差值。
type ReportDelta struct {
	ExpectedDays     int `json:"expected_days"`
	CompleteDays     int `json:"complete_days"`
	MissingSlots     int `json:"missing_slots"`
	TotalSpanMinutes int `json:"total_span_minutes"`
}

// NormalTimeOf 返回可解析的正常时间，格式不对时返回空串。
func NormalTimeOf(record api.HistoryRecord) string {
	if _, ok := clock.ParseClock(record.NormalTime); !ok {
		return ""
	}
	return record.NormalTime
}

// ActualTimeOf 返回可解析的实打卡时间，没有或不合法时返回空串。
func ActualTimeOf(record api.HistoryRecord) string {
	if _, ok := api.ValidPunchTime(&record); !ok {
		return ""
	}
	return record.ActualTime
}

// verifiedPunch 要求明确的场次、实际打卡状态和可解析的时间。
func verifiedPunch(record api.HistoryRecord) (time.Duration, bool) {
	if !knownShift(record) {
		return 0, false
	}
	switch record.ClockState {
	case api.ClockSuccess, api.ClockCorrection, api.ClockField:
	case api.ClockLate:
		if record.ShiftType != api.ShiftOnDuty {
			return 0, false
		}
	case api.ClockLeaveEarly:
		if record.ShiftType != api.ShiftOffDuty {
			return 0, false
		}
	default:
		return 0, false
	}
	return api.ValidPunchTime(&record)
}

// verifiedPair 在同一日取最早的有效上班和最晚的有效下班。
// 不复用历史展示在缺少方向时按首尾记录推断的逻辑。
func verifiedPair(day api.HistoryDay) (time.Duration, time.Duration, bool) {
	var in, out time.Duration
	var haveIn, haveOut bool
	for _, r := range day.Records {
		stamp, ok := verifiedPunch(r)
		if !ok {
			continue
		}
		if r.ShiftType == api.ShiftOnDuty {
			if !haveIn || stamp < in {
				in, haveIn = stamp, true
			}
		} else if !haveOut || stamp > out {
			out, haveOut = stamp, true
		}
	}
	return in, out, haveIn && haveOut && out >= in
}

// SpanMinutesOf 返回一天里有效配对的跨度（分钟）；上下班缺一侧、时间无效或下班早于上班时没有配对。
func SpanMinutesOf(day api.HistoryDay) (int, bool) {
	in, out, ok := verifiedPair(day)
	if !ok {
		return 0, false
	}
	return int((out - in) / time.Minute), true
}

// Summarize 按统一口径统计区间内的按日记录；missingMonths 是没拿到完整数据的月份。
// deductMinutes 大于 0 时另算每日扣休后的净时长估算，单日不低于 0。
func Summarize(days []api.HistoryDay, period Period, deductMinutes int, missingMonths []string, now time.Time) Stats {
	stats := Stats{Period: period, AsOf: now.Format(time.DateOnly), DataComplete: len(missingMonths) == 0,
		MissingMonths: slices.Clone(missingMonths), Notes: []string{}}
	if deductMinutes > 0 {
		stats.DeductMinutes = deductMinutes
	}
	var inSum, outSum, net int
	for _, day := range days {
		if !period.Contains(day.Date) || len(day.Records) == 0 {
			continue
		}
		stats.ExpectedDays++
		complete, late, early := true, false, false
		// 同一天同方向可能有多个节点（正常时刻不同）：按场次 + 正常时刻计数，
		// 不把两个缺卡场次合并成一场。
		missing := make(map[string]bool)
		for _, record := range day.Records {
			switch Classify(record, day.Date, now) {
			case StatusMissing:
				missing[fmt.Sprintf("%d|%s", record.ShiftType, record.NormalTime)] = true
			case StatusLate:
				late = true
			case StatusEarly:
				early = true
			case StatusLeave, StatusGoOut, StatusTrip, StatusField, StatusPending:
				stats.ExcusedSlots++
			case StatusNotYet, StatusNotClocked, StatusUnverified:
				stats.PendingSlots++
			}
			if _, ok := verifiedPunch(record); !ok {
				complete = false
			}
		}
		if complete {
			stats.CompleteDays++
		}
		if late {
			stats.LateDays++
		}
		if early {
			stats.EarlyDays++
		}
		if len(missing) > 0 {
			stats.MissingSlots += len(missing)
			stats.MissingDays++
		}
		stats.DaysWithData++
		inTime, outTime, paired := verifiedPair(day)
		if !paired {
			continue
		}
		stats.PairedDays++
		minutes := int((outTime - inTime) / time.Minute)
		stats.TotalSpanMinutes += minutes
		inSum += int(inTime / time.Minute)
		outSum += int(outTime / time.Minute)
		if deductMinutes > 0 {
			net += max(minutes-deductMinutes, 0)
		}
		if minutes > stats.LongestMinutes {
			stats.LongestMinutes, stats.LongestDate = minutes, day.Date
		}
		if minutes > TenHours {
			stats.Over10Hours++
		}
		if minutes > ElevenHours {
			stats.Over11Hours++
		}
		if minutes > TwelveHours {
			stats.Over12Hours++
		}
	}
	if stats.PairedDays > 0 {
		stats.AvgCheckIn = minutesToClock(inSum / stats.PairedDays)
		stats.AvgCheckOut = minutesToClock(outSum / stats.PairedDays)
	}
	if deductMinutes > 0 {
		stats.NetMinutes = &net
	}
	today := now.Format(time.DateOnly)
	switch {
	case len(missingMonths) > 0:
		stats.Notes = append(stats.Notes, fmt.Sprintf("数据不完整：%s 没有拿到完整明细，统计只覆盖拿到的 %d 天，缺卡结论不可靠",
			joinMonths(missingMonths), stats.DaysWithData))
	case stats.DaysWithData == 0:
		stats.Notes = append(stats.Notes, "数据不足：范围内没有拿到任何一天的记录")
	}
	if stats.ExpectedDays == 0 {
		stats.Notes = append(stats.Notes, "范围内没有需要打卡的记录，应出勤为 0")
	} else if stats.PairedDays == 0 {
		stats.Notes = append(stats.Notes, "数据不足：没有有效配对（上下班都有可解析的实打卡时间），跨度、平均时间与长时天数无法计算")
	}
	if period.Start <= today && today <= period.End {
		stats.Notes = append(stats.Notes, "区间包含今天，今天的记录照常计入；还没到正常时间的场次不计缺卡")
	}
	stats.Notes = append(stats.Notes, "跨度是上下班实打卡相减，不扣午休，不代表官方工时或加班")
	return stats
}

func minutesToClock(minutes int) string {
	return (clock.Clock{Hour: minutes / 60 % 24, Minute: minutes % 60}).String()
}

// Compare 生成本期减上一期的差值。
func Compare(current, previous Stats) Comparison {
	return Comparison{
		Previous: DeltaSource{Label: previous.Label, ExpectedDays: previous.ExpectedDays, CompleteDays: previous.CompleteDays,
			MissingSlots: previous.MissingSlots, TotalSpanMinutes: previous.TotalSpanMinutes, DataComplete: previous.DataComplete},
		Delta: ReportDelta{ExpectedDays: current.ExpectedDays - previous.ExpectedDays, CompleteDays: current.CompleteDays - previous.CompleteDays,
			MissingSlots: current.MissingSlots - previous.MissingSlots, TotalSpanMinutes: current.TotalSpanMinutes - previous.TotalSpanMinutes},
	}
}

func joinMonths(months []string) string {
	joined := ""
	for index, month := range months {
		if index > 0 {
			joined += "、"
		}
		joined += month
	}
	return joined
}

// FormatMinutes 把分钟写成「X 小时 Y 分」。
func FormatMinutes(minutes int) string {
	if minutes < 60 {
		return fmt.Sprintf("%d 分钟", minutes)
	}
	return fmt.Sprintf("%d 小时 %d 分", minutes/60, minutes%60)
}

// FormatStats 渲染报表文本。
func FormatStats(stats Stats) string {
	lines := []string{fmt.Sprintf("考勤报表（%s，%s 至 %s，截至 %s）", stats.Label, stats.Start, stats.End, stats.AsOf)}
	lines = append(lines, fmt.Sprintf("  应出勤：%d 天（有需打卡场次的日期）", stats.ExpectedDays))
	lines = append(lines, fmt.Sprintf("  打卡完整：%d 天（每个需打卡场次都有实打卡时间）", stats.CompleteDays))
	lines = append(lines, fmt.Sprintf("  缺卡：%d 天（%d 场次） / 迟到：%d 天 / 早退：%d 天",
		stats.MissingDays, stats.MissingSlots, stats.LateDays, stats.EarlyDays))
	lines = append(lines, fmt.Sprintf("  请假、外出、出差、外勤、待生效：%d 场次 / 未到时间、未打卡或待核实：%d 场次",
		stats.ExcusedSlots, stats.PendingSlots))
	lines = append(lines, fmt.Sprintf("  有效配对：%d 天，累计跨度 %s", stats.PairedDays, FormatMinutes(stats.TotalSpanMinutes)))
	if stats.PairedDays > 0 {
		lines = append(lines, fmt.Sprintf("  平均上班 %s / 平均下班 %s", stats.AvgCheckIn, stats.AvgCheckOut))
		lines = append(lines, fmt.Sprintf("  最长一天：%s，%s", stats.LongestDate, FormatMinutes(stats.LongestMinutes)))
	}
	lines = append(lines, fmt.Sprintf("  超过 10 小时：%d 天 / 超过 11 小时：%d 天 / 超过 12 小时：%d 天",
		stats.Over10Hours, stats.Over11Hours, stats.Over12Hours))
	if stats.NetMinutes != nil {
		lines = append(lines, fmt.Sprintf("  净时长估算（每个有效配对日扣休 %d 分钟，单日不低于 0）：%s", stats.DeductMinutes, FormatMinutes(*stats.NetMinutes)))
	}
	for _, note := range stats.Notes {
		lines = append(lines, "  说明："+note)
	}
	if stats.Compare != nil {
		lines = append(lines, formatComparison(*stats.Compare))
	}
	return joinLines(lines)
}

func formatComparison(comparison Comparison) string {
	text := fmt.Sprintf("对比上一期（%s）：应出勤 %s，打卡完整 %s，缺卡场次 %s，累计跨度 %s", comparison.Previous.Label,
		signed(comparison.Delta.ExpectedDays, " 天"), signed(comparison.Delta.CompleteDays, " 天"), signed(comparison.Delta.MissingSlots, " 场次"),
		signed(comparison.Delta.TotalSpanMinutes, " 分钟"))
	if !comparison.Previous.DataComplete {
		text += "（上一期数据不完整，仅供参考）"
	}
	return text
}

func signed(value int, unit string) string {
	if value > 0 {
		return fmt.Sprintf("+%d%s", value, unit)
	}
	return fmt.Sprintf("%d%s", value, unit)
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
