package api

import (
	"math"
	"slices"
	"time"
)

// ClockState 是 /census/month/ev 里 clockState 的枚举（考勤 H5 模块 797d）。
const (
	ClockNotClockedIn  = -1 // 未打卡
	ClockSuccess       = 0  // 正常
	ClockLate          = 1  // 迟到
	ClockLeaveEarly    = 2  // 早退
	ClockMissingCard   = 3  // 缺卡
	ClockCorrection    = 4  // 补卡（正常）
	ClockAskForLeave   = 5  // 请假
	ClockGoOut         = 6  // 外出
	ClockBusinessTrip  = 7  // 出差
	ClockField         = 8  // 外勤
	ClockInvalid       = 10 // 无效
	ClockToBeEffective = 11 // 外勤打卡待生效
)

// CensusSummary 是 /census/month/user 的统计汇总。
// 缺失或未结算的字段保持 nil，不当 0。
type CensusSummary struct {
	AbsentDays *float64 `json:"absent_days,omitempty"`
	AvgHours   *float64 `json:"avg_hours,omitempty"`
	LateTimes  *int     `json:"late_times,omitempty"`
	EarlyTimes *int     `json:"early_times,omitempty"`
	MissTimes  *int     `json:"miss_times,omitempty"`
}

type CensusDetail struct {
	Date   string `json:"date"`
	States []int  `json:"states"`
}

type CensusMonth struct {
	Month      string            `json:"month"`
	AsOf       string            `json:"as_of"`
	HasSummary bool              `json:"has_summary"`
	Summary    CensusSummary     `json:"summary"`
	HasDetails bool              `json:"has_details"`
	Details    []CensusDetail    `json:"details,omitempty"`
	Stats      *CensusMonthStats `json:"stats,omitempty"`
}

type CensusMonthStats struct {
	Through      string `json:"through"`
	WorkDays     int    `json:"work_days"`
	LateDays     int    `json:"late_days"`
	EarlyDays    int    `json:"early_days"`
	MissingDays  int    `json:"missing_days"`
	MissingCount int    `json:"missing_count"`
}

func ParseCensusSummary(result map[string]any) (CensusSummary, bool) {
	summary := CensusSummary{
		AbsentDays: censusNumber(result["absent"]),
		AvgHours:   censusNumber(result["avgTimes"]),
		LateTimes:  censusCount(result["late"]),
		EarlyTimes: censusCount(result["leaEarly"]),
		MissTimes:  censusCount(result["missCard"]),
	}
	return summary, summary != (CensusSummary{})
}

func censusNumber(value any) *float64 {
	var number float64
	switch typed := value.(type) {
	case float64:
		number = typed
	case int:
		number = float64(typed)
	case int64:
		number = float64(typed)
	default:
		return nil
	}
	if number < 0 || math.IsNaN(number) || math.IsInf(number, 0) {
		return nil
	}
	return &number
}

func censusCount(value any) *int {
	number := censusNumber(value)
	if number == nil || *number != float64(int(*number)) {
		return nil
	}
	count := int(*number)
	return &count
}

type censusEntry struct {
	state int
	id    string
	slot  MissingSlot
}

type censusCalendarDay struct {
	date    string
	entries []censusEntry
	nodes   []map[string]any
}

func ParseCensusDetails(groups []any, month string, now time.Time) ([]CensusDetail, *CensusMonthStats) {
	calendar, complete := censusCalendar(groups, month, now, false, false)
	if !complete || len(calendar) == 0 {
		return nil, nil
	}
	stats := &CensusMonthStats{Through: calendar[len(calendar)-1].date}
	var details []CensusDetail
	for _, day := range calendar {
		date := day.date
		states := make([]int, 0, len(day.entries))
		for _, entry := range day.entries {
			states = append(states, entry.state)
		}
		if len(states) == 0 {
			continue
		}
		details = append(details, CensusDetail{Date: date, States: states})
		stats.WorkDays++
		if slices.Contains(states, ClockLate) {
			stats.LateDays++
		}
		if slices.Contains(states, ClockLeaveEarly) {
			stats.EarlyDays++
		}
		if slices.Contains(states, ClockMissingCard) {
			stats.MissingDays++
		}
		for _, state := range states {
			if state == ClockMissingCard {
				stats.MissingCount++
			}
		}
	}
	if len(details) == 0 {
		return nil, nil
	}
	return details, stats
}

func censusHistoryCalendar(groups []any, month string, now time.Time) (bool, []HistoryDay) {
	calendar, complete := censusCalendar(groups, month, now, true, true)
	if !complete {
		return false, nil
	}
	days := make([]HistoryDay, 0, len(calendar))
	for _, day := range calendar {
		records := make([]HistoryRecord, 0, len(day.nodes))
		for _, node := range day.nodes {
			records = append(records, historyRecord(node))
		}
		days = append(days, HistoryDay{Date: day.date, Records: records})
	}
	return true, days
}

func censusCalendar(groups []any, month string, now time.Time, monthly, includeToday bool) ([]censusCalendarDay, bool) {
	start, err := time.ParseInLocation("2006-01", month, now.Location())
	if err != nil {
		return nil, false
	}
	end := start.AddDate(0, 1, 0)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if includeToday {
		tomorrow := today.AddDate(0, 0, 1)
		if tomorrow.Before(end) {
			end = tomorrow
		}
	} else if today.Before(end) {
		end = today
	}
	if !start.Before(end) {
		return nil, false
	}

	first, limit := start.Format(time.DateOnly), end.Format(time.DateOnly)
	days := make(map[string]censusCalendarDay)
	for _, group := range groups {
		items, grouped := group.([]any)
		if !grouped {
			items = []any{group}
		}
		for _, item := range items {
			day, _ := item.(map[string]any)
			date, _ := day["dayOfMonth"].(string)
			if date < first || date >= limit || censusCode(day["preOrNext"]) != 2 || (!includeToday && isTrue(day["today"])) {
				continue
			}
			parsed, ok := censusEntries(day, monthly)
			if !ok {
				return nil, false
			}
			if previous, exists := days[date]; exists && !slices.Equal(previous.entries, parsed.entries) {
				return nil, false
			}
			days[date] = parsed
		}
	}
	var calendar []censusCalendarDay
	for current := start; current.Before(end); current = current.AddDate(0, 0, 1) {
		date := current.Format(time.DateOnly)
		parsed, ok := days[date]
		if !ok {
			return nil, false
		}
		calendar = append(calendar, censusCalendarDay{date: date, entries: parsed.entries, nodes: parsed.nodes})
	}
	return calendar, true
}

func censusEntries(day map[string]any, monthly bool) (censusCalendarDay, bool) {
	shifts, ok := day["attShiftInfoList"].([]any)
	if !ok {
		return censusCalendarDay{}, false
	}
	var parsed censusCalendarDay
	seen := make(map[string]censusEntry)
	for _, item := range shifts {
		shift, _ := item.(map[string]any)
		times, _ := shift["times"].([]any)
		if len(times) == 0 {
			return censusCalendarDay{}, false
		}
		for _, slot := range times {
			period, _ := slot.(map[string]any)
			nodes, _ := period["censusNodes"].([]any)
			if len(nodes) == 0 {
				return censusCalendarDay{}, false
			}
			for _, raw := range nodes {
				node, _ := raw.(map[string]any)
				required := censusCode(node["isNeedclock"])
				if required == 0 {
					continue
				}
				if required != 1 {
					return censusCalendarDay{}, false
				}
				state := censusCode(node["clockState"])
				switch state {
				case ClockSuccess, ClockLate, ClockLeaveEarly, ClockMissingCard, ClockCorrection,
					ClockAskForLeave, ClockGoOut, ClockBusinessTrip, ClockField:
				case ClockNotClockedIn, ClockToBeEffective, ClockInvalid:
					if !monthly {
						return censusCalendarDay{}, false
					}
				default:
					return censusCalendarDay{}, false
				}
				id, _ := node["id"].(string)
				entry := censusEntry{state: state}
				if monthly {
					entry = monthlyEntry(node, id, state)
				}
				if id != "" {
					if previous, exists := seen[id]; exists {
						if previous != entry {
							return censusCalendarDay{}, false
						}
						continue
					}
					seen[id] = entry
				}
				parsed.entries = append(parsed.entries, entry)
				parsed.nodes = append(parsed.nodes, node)
			}
		}
	}
	return parsed, true
}

func censusCode(value any) int {
	if number, ok := value.(float64); ok && number != float64(int(number)) {
		return -2
	}
	if code := optionalInt(value); code != nil {
		return *code
	}
	return -2
}

// optionalInt 缺字段返回 nil；数字认整型与浮点。
func optionalInt(value any) *int {
	switch typed := value.(type) {
	case float64:
		number := int(typed)
		return &number
	case int:
		return &typed
	case int64:
		number := int(typed)
		return &number
	default:
		return nil
	}
}
