package api

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"qmc-attendance/internal/geo"
)

// HistoryRecord 是最近考勤记录里的一条班次记录。
// ActualTime 只取服务端返回的 clockTime；没有实打卡就是空串。
// ClockState 与 NormalTime 不进 JSON：前者是状态码，后者是该场次的正常时间，
// 供本地分析（缺卡判断、月历、报表）使用，输出口径仍只认实打卡时间与状态文案。
type HistoryRecord struct {
	Date       string `json:"date"`
	Shift      string `json:"shift"`
	ShiftType  int    `json:"shift_type"`
	ActualTime string `json:"actual_time"`
	State      string `json:"state"`
	ClockState int    `json:"-"`
	NormalTime string `json:"-"`
}

// HistoryDay 是一天的两条班次记录，缺失场次仍是空记录。
type HistoryDay struct {
	Date    string          `json:"date"`
	Records []HistoryRecord `json:"records"`
}

// ParseHistoryDays 把 /census/month/ev 的原样节点整理成按日记录。
// monthly=true 会保留未打卡、无效与待生效节点，由状态字段说明它们没有实打卡。
func ParseHistoryDays(groups []any, days int, now time.Time) ([]HistoryDay, bool) {
	if days <= 0 {
		return nil, false
	}
	months := RequiredHistoryMonths(days, now)
	allDays := make([]HistoryDay, 0, days)
	for _, month := range months {
		calendar, ok := historyCalendar(groups, month, now)
		if !ok {
			return nil, false
		}
		allDays = append(allDays, calendar...)
	}
	// 月份接口重叠一个月时，固定日期只保留一次，冲突视为不可核对。
	deduped := make([]HistoryDay, 0, days)
	seen := make(map[string]HistoryDay)
	for _, day := range allDays {
		if previous, exists := seen[day.Date]; exists {
			if len(previous.Records) != len(day.Records) {
				return nil, false
			}
			for index, record := range day.Records {
				if previous.Records[index] != record {
					return nil, false
				}
			}
			continue
		}
		seen[day.Date] = day
		deduped = append(deduped, day)
	}
	if len(deduped) > days {
		deduped = deduped[len(deduped)-days:]
	}
	return deduped, true
}

// ParseHistoryMonth 把 /census/month/ev 的原样节点整理成指定月份的按日记录：
// 已过去的月份取整月，当月截至今天。月份格式不对、晚于当月或月历缺天都返回 false。
func ParseHistoryMonth(groups []any, month string, now time.Time) ([]HistoryDay, bool) {
	return historyCalendar(groups, month, now)
}

// RequiredHistoryMonths 从今天往回取覆盖 N 天的月份，最多两个月。
func RequiredHistoryMonths(days int, now time.Time) []string {
	current := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	previous := current.AddDate(0, -1, 0)
	if days <= now.Day() {
		return []string{current.Format("2006-01")}
	}
	return []string{previous.Format("2006-01"), current.Format("2006-01")}
}

func daysInMonth(month time.Time) int {
	return month.AddDate(0, 1, -1).Day()
}

func historyCalendar(groups []any, month string, now time.Time) ([]HistoryDay, bool) {
	complete, days := censusHistoryCalendar(groups, month, now)
	if !complete {
		return nil, false
	}
	sortHistoryDays(days)
	return days, true
}

func sortHistoryDays(days []HistoryDay) {
	slices.SortStableFunc(days, func(left, right HistoryDay) int {
		return cmp.Compare(left.Date, right.Date)
	})
	for index := range days {
		slices.SortStableFunc(days[index].Records, func(left, right HistoryRecord) int {
			return cmp.Or(cmp.Compare(left.ShiftType, right.ShiftType), cmp.Compare(left.Shift, right.Shift))
		})
	}
}

func historyRecord(node map[string]any) HistoryRecord {
	shiftType := parseShiftType(node["shiftType"])
	shift := strings.TrimSpace(geo.StringValue(node["shiftTypeText"]))
	if shift == "" {
		shift = fmt.Sprintf("场次%v", node["shiftType"])
	}
	return HistoryRecord{
		ShiftType:  shiftType,
		Shift:      shift,
		ActualTime: strings.TrimSpace(geo.StringValue(node["clockTime"])),
		State:      stateTextOf(geo.StringValue(node["clockStateText"])),
		ClockState: censusCode(node["clockState"]),
		NormalTime: strings.TrimSpace(geo.StringValue(node["normalTime"])),
	}
}
