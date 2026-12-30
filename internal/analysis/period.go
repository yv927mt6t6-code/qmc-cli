package analysis

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"qmc-attendance/internal/config"
)

// ErrFutureMonth 表示月份格式正确，但该月尚未开始。
var ErrFutureMonth = errors.New("不能查询未来月份")

// Period 是一个统计区间，Start 与 End 都是含端点的日期。
type Period struct {
	Kind   string   `json:"kind"`  // month / week / year / days
	Label  string   `json:"label"` // 2026-12 / 2026-W01 / 2026 / 最近 7 天
	Start  string   `json:"start"`
	End    string   `json:"end"`
	Months []string `json:"-"` // 需要请求月历的月份
}

// ParseMonth 校验并规范月份参数；空串取当月，晚于当月报错。
func ParseMonth(value string, now time.Time) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return now.Format("2006-01"), nil
	}
	parsed, err := time.ParseInLocation("2006-01", value, now.Location())
	if err != nil || len(value) != len("2006-01") {
		return "", fmt.Errorf("月份格式应为 YYYY-MM（例如 2026-12），实际 %q", value)
	}
	if value > now.Format("2006-01") {
		return "", fmt.Errorf("月份 %s 还没开始，%w", value, ErrFutureMonth)
	}
	return parsed.Format("2006-01"), nil
}

// MonthPeriod 返回整月的统计区间。
func MonthPeriod(month string, now time.Time) (Period, error) {
	month, err := ParseMonth(month, now)
	if err != nil {
		return Period{}, err
	}
	start, _ := time.ParseInLocation("2006-01", month, now.Location())
	return Period{Kind: "month", Label: month, Start: start.Format(time.DateOnly),
		End: start.AddDate(0, 1, -1).Format(time.DateOnly), Months: []string{month}}, nil
}

// WeekPeriod 返回给定日期所在自然周（周一到周日）的统计区间。
func WeekPeriod(date string, now time.Time) (Period, error) {
	date = strings.TrimSpace(date)
	parsed, err := time.ParseInLocation(time.DateOnly, date, now.Location())
	if err != nil || len(date) != len(time.DateOnly) {
		return Period{}, fmt.Errorf("--week 的日期格式应为 YYYY-MM-DD（例如 2026-12-28），实际 %q", date)
	}
	start := parsed.AddDate(0, 0, -(int(parsed.Weekday())+6)%7)
	if start.Format(time.DateOnly) > now.Format(time.DateOnly) {
		return Period{}, fmt.Errorf("--week 所在的周（%s 起）还没开始，不能查询未来日期", start.Format(time.DateOnly))
	}
	end := start.AddDate(0, 0, 6)
	year, week := start.ISOWeek()
	return Period{Kind: "week", Label: fmt.Sprintf("%d-W%02d", year, week), Start: start.Format(time.DateOnly),
		End: end.Format(time.DateOnly), Months: monthsBetween(start, end)}, nil
}

// YearPeriod 返回整年的统计区间。
func YearPeriod(year string, now time.Time) (Period, error) {
	year = strings.TrimSpace(year)
	parsed, err := time.ParseInLocation("2006", year, now.Location())
	if err != nil || len(year) != len("2006") {
		return Period{}, fmt.Errorf("--year 应为四位年份（例如 %d），实际 %q", now.Year(), year)
	}
	if parsed.Year() > now.Year() {
		return Period{}, fmt.Errorf("年份 %d 还没开始，不能查询未来年份", parsed.Year())
	}
	start := time.Date(parsed.Year(), time.January, 1, 0, 0, 0, 0, now.Location())
	end := start.AddDate(1, 0, -1)
	return Period{Kind: "year", Label: year, Start: start.Format(time.DateOnly), End: end.Format(time.DateOnly),
		Months: monthsBetween(start, end)}, nil
}

// DaysPeriod 返回截至今天的最近 N 天（含今天）。
func DaysPeriod(days int, now time.Time) (Period, error) {
	if days < 1 || days > config.MaxAnalysisDays {
		return Period{}, fmt.Errorf("--days 应为 1-%d", config.MaxAnalysisDays)
	}
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	start := end.AddDate(0, 0, -(days - 1))
	return Period{Kind: "days", Label: fmt.Sprintf("最近 %d 天", days), Start: start.Format(time.DateOnly),
		End: end.Format(time.DateOnly), Months: monthsBetween(start, end)}, nil
}

// Clip 把还没结束的区间截止到今天，并按截止日重算需要的月份；已经过去的区间原样返回。
func (p Period) Clip(now time.Time) Period {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if p.End <= today.Format(time.DateOnly) {
		return p
	}
	start, _ := time.ParseInLocation(time.DateOnly, p.Start, now.Location())
	p.End = today.Format(time.DateOnly)
	p.Months = monthsBetween(start, today)
	return p
}

// Previous 返回紧挨着的上一个同类区间：上月、上周、去年或此前 N 天。
func (p Period) Previous(now time.Time) Period {
	start, _ := time.ParseInLocation(time.DateOnly, p.Start, now.Location())
	end, _ := time.ParseInLocation(time.DateOnly, p.End, now.Location())
	build := func(kind, label string, start, end time.Time) Period {
		return Period{Kind: kind, Label: label, Start: start.Format(time.DateOnly),
			End: end.Format(time.DateOnly), Months: monthsBetween(start, end)}
	}
	switch p.Kind {
	case "week":
		start = start.AddDate(0, 0, -7)
		year, week := start.ISOWeek()
		return build("week", fmt.Sprintf("%d-W%02d", year, week), start, start.AddDate(0, 0, 6))
	case "year":
		start = start.AddDate(-1, 0, 0)
		return build("year", start.Format("2006"), start, start.AddDate(1, 0, -1))
	case "days":
		count := int(end.Sub(start).Hours()/24) + 1
		end = start.AddDate(0, 0, -1)
		start = end.AddDate(0, 0, -(count - 1))
		return build("days", fmt.Sprintf("此前 %d 天", count), start, end)
	}
	start = start.AddDate(0, -1, 0)
	return build("month", start.Format("2006-01"), start, start.AddDate(0, 1, -1))
}

// Contains 报告日期是否落在区间内。
func (p Period) Contains(date string) bool {
	return date >= p.Start && date <= p.End
}

// monthsBetween 列出区间覆盖的月份。
func monthsBetween(start, end time.Time) []string {
	var months []string
	for current := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, start.Location()); !current.After(end); current = current.AddDate(0, 1, 0) {
		months = append(months, current.Format("2006-01"))
	}
	return months
}
