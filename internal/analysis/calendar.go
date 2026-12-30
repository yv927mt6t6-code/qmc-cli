package analysis

import (
	"fmt"
	"strings"
	"time"

	"qmc-attendance/internal/api"
)

// CalendarCell 是月历里的一天；晚于今天的日期状态为「未开始」，没有场次明细。
type CalendarCell struct {
	Date   string      `json:"date"`
	Status Status      `json:"status"`
	Shifts []ShiftCell `json:"shifts,omitempty"`
}

// ShiftCell 是月历里一个需打卡场次的摘要，不含地点或人员标识。
type ShiftCell struct {
	Shift  string `json:"shift"`
	Status Status `json:"status"`
	Actual string `json:"actual,omitempty"`
}

// Calendar 是一个月的月历。
type Calendar struct {
	Month string         `json:"month"`
	AsOf  string         `json:"as_of"`
	Items []CalendarCell `json:"items"`
}

// cellWidth 是月历里一格的显示宽度：两位日期 + 一个状态标记 + 一个空格。
const cellWidth = 6

// markerWidth 估计一个标记的终端显示宽度：汉字等宽字符算 2 列，半角算 1 列。
func markerWidth(marker string) int {
	width := 0
	for _, char := range marker {
		width++
		if char > 0x7F {
			width++
		}
	}
	return width
}

// markers 把状态写成一个字，月历图例负责解释。
var markers = map[Status]string{
	StatusNormal: "正", StatusLate: "迟", StatusEarly: "早", StatusMissing: "缺",
	StatusLeave: "假", StatusGoOut: "外", StatusTrip: "差", StatusField: "勤", StatusPending: "待",
	StatusInvalid: "废", StatusNotYet: "未", StatusNotClocked: "空", StatusUnverified: "?",
	StatusNone: "·", StatusFuture: " ",
}

// legendOrder 是图例的展示顺序。
var legendOrder = []Status{
	StatusNormal, StatusLate, StatusEarly, StatusMissing, StatusLeave, StatusGoOut, StatusTrip, StatusField, StatusPending,
	StatusInvalid, StatusNotYet, StatusNotClocked, StatusUnverified, StatusNone, StatusFuture,
}

// BuildCalendar 把按日记录铺成整月月历；晚于今天的日期只占位。
func BuildCalendar(days []api.HistoryDay, month string, now time.Time) Calendar {
	byDate := make(map[string]api.HistoryDay, len(days))
	for _, day := range days {
		byDate[day.Date] = day
	}
	start, _ := time.ParseInLocation("2006-01", month, now.Location())
	today := now.Format(time.DateOnly)
	calendar := Calendar{Month: month, AsOf: today, Items: []CalendarCell{}}
	for current := start; current.Month() == start.Month(); current = current.AddDate(0, 0, 1) {
		date := current.Format(time.DateOnly)
		if date > today {
			calendar.Items = append(calendar.Items, CalendarCell{Date: date, Status: StatusFuture})
			continue
		}
		day := byDate[date]
		cell := CalendarCell{Date: date, Status: DayStatus(day, now)}
		for _, record := range day.Records {
			cell.Shifts = append(cell.Shifts, ShiftCell{Shift: ShiftName(record),
				Status: Classify(record, date, now), Actual: ActualTimeOf(record)})
		}
		calendar.Items = append(calendar.Items, cell)
	}
	return calendar
}

// RenderCalendar 渲染带图例的月历文本；color 为真时按状态着色。
func RenderCalendar(calendar Calendar, color bool) string {
	lines := []string{fmt.Sprintf("考勤月历（%s，截至 %s）", calendar.Month, calendar.AsOf)}
	header := ""
	for index, weekday := range []string{"一", "二", "三", "四", "五", "六", "日"} {
		if index > 0 {
			header += " "
		}
		header += weekday + strings.Repeat(" ", cellWidth-1-markerWidth(weekday))
	}
	lines = append(lines, " "+strings.TrimRight(header, " "))
	row, width := "", 0
	for _, cell := range calendar.Items {
		if width == 0 {
			weekday, _ := time.ParseInLocation(time.DateOnly, cell.Date, time.UTC)
			for index := 0; index < (int(weekday.Weekday())+6)%7; index++ {
				row += strings.Repeat(" ", cellWidth)
				width++
			}
		}
		row += renderCell(cell, color)
		width++
		if width == 7 {
			lines = append(lines, " "+strings.TrimRight(row, " "))
			row, width = "", 0
		}
	}
	if width > 0 {
		lines = append(lines, " "+strings.TrimRight(row, " "))
	}
	lines = append(lines, "图例："+calendarLegend(color))
	return joinLines(lines)
}

func renderCell(cell CalendarCell, color bool) string {
	day := cell.Date[len(cell.Date)-2:]
	marker := markers[cell.Status]
	visible := markerWidth(marker)
	padding := cellWidth - 2 - visible
	if padding < 1 {
		padding = 1
	}
	if color {
		if paint := statusColor(cell.Status); paint != "" {
			return day + "\x1b[" + paint + "m" + marker + "\x1b[0m" + strings.Repeat(" ", padding)
		}
	}
	return day + marker + strings.Repeat(" ", padding)
}

// statusColor 返回状态的 ANSI 颜色参数；不需要着色的状态返回空串。
func statusColor(status Status) string {
	switch status {
	case StatusMissing, StatusInvalid:
		return "1;31"
	case StatusLate, StatusEarly:
		return "33"
	case StatusNotClocked, StatusUnverified:
		return "35"
	case StatusLeave, StatusGoOut, StatusTrip, StatusField, StatusPending:
		return "36"
	}
	return ""
}

func calendarLegend(color bool) string {
	parts := make([]string, 0, len(legendOrder))
	for _, status := range legendOrder {
		marker := markers[status]
		if marker == " " {
			marker = "（空）"
		}
		if color {
			if paint := statusColor(status); paint != "" {
				marker = "\x1b[" + paint + "m" + marker + "\x1b[0m"
			}
		}
		parts = append(parts, marker+"="+string(status))
	}
	return strings.Join(parts, "  ")
}
