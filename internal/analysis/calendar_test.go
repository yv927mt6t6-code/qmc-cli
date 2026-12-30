package analysis

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
)

// NL 是换行；ESC 开头 ANSI 序列，测试里拼颜色串。
var NL, ESC = "\n", "\x1b"

// 月历铺满整月（含闰日），晚于今天的日期只占位；图例齐全，无色模式不含转义序列。
func TestCalendarCoversLeapMonthAndLegends(t *testing.T) {
	now := time.Date(2024, 2, 10, 12, 0, 0, 0, time.UTC)
	days := []api.HistoryDay{
		{Date: "2024-02-09", Records: []api.HistoryRecord{
			{ShiftType: api.ShiftOnDuty, ClockState: api.ClockSuccess, ActualTime: "08:20"},
			{ShiftType: api.ShiftOffDuty, ClockState: api.ClockMissingCard, NormalTime: "18:00"},
		}},
		{Date: "2024-02-10", Records: []api.HistoryRecord{
			{ShiftType: api.ShiftOnDuty, ClockState: api.ClockSuccess, ActualTime: "08:20"},
			{ShiftType: api.ShiftOffDuty, ClockState: api.ClockNotClockedIn, NormalTime: "18:00"},
		}},
	}
	calendar := BuildCalendar(days, "2024-02", now)
	if len(calendar.Items) != 29 || calendar.Items[28].Date != "2024-02-29" {
		t.Fatalf("闰年二月应有 29 天：%d", len(calendar.Items))
	}
	if calendar.Items[8].Status != StatusMissing || calendar.Items[9].Status != StatusNormal {
		t.Fatalf("当天状态错误：%+v", calendar.Items)
	}
	future := calendar.Items[10]
	if future.Status != StatusFuture || future.Shifts != nil {
		t.Fatalf("未来的日期只占位：%+v", future)
	}
	plain := RenderCalendar(calendar, false)
	for _, status := range legendOrder {
		if !strings.Contains(plain, "="+string(status)) {
			t.Errorf("图例缺少 %q：%s", status, plain)
		}
	}
	if strings.Contains(plain, "\x1b") || !strings.Contains(plain, "09缺") || !strings.Contains(plain, "10正") {
		t.Fatalf("无色月历渲染错误：%s", plain)
	}
	t.Logf("月历示例：\n%s", plain)
	if colored := RenderCalendar(calendar, true); !strings.Contains(colored, "\x1b[1;31m缺\x1b[0m") {
		t.Fatalf("着色月历应给缺卡上色：%q", colored)
	}
}

// 文档里的月历示例来自这里：固定时钟、虚构数据，无色输出不含转义序列。
func TestCalendarRenderSample(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	days := []api.HistoryDay{
		pair("2026-12-01", "08:21", "18:05"),
		{Date: "2026-12-02", Records: []api.HistoryRecord{
			{ShiftType: api.ShiftOnDuty, ClockState: api.ClockLate, ActualTime: "08:47", NormalTime: "08:30", State: "迟到"},
			{ShiftType: api.ShiftOffDuty, ClockState: api.ClockMissingCard, NormalTime: "18:00", State: "缺卡"},
		}},
		{Date: "2026-12-03", Records: []api.HistoryRecord{
			{ShiftType: api.ShiftOnDuty, ClockState: api.ClockSuccess, ActualTime: "08:22", NormalTime: "08:30"},
			{ShiftType: api.ShiftOffDuty, ClockState: api.ClockNotClockedIn, NormalTime: "18:00"},
		}},
	}
	calendar := BuildCalendar(days, "2026-12", now)
	text := RenderCalendar(calendar, false)
	if strings.Contains(text, "\x1b") || !strings.Contains(text, "02缺") || !strings.Contains(text, "03正") {
		t.Fatalf("月历示例渲染错误：%s", text)
	}
	t.Logf("月历示例：\n%s", text)
	period, _ := MonthPeriod("2026-12", now)
	t.Logf("报表示例：\n%s", FormatStats(Summarize(days, period, 60, nil, now)))
}

// 每一格宽度必须一致：日期两位 + 标记显示宽度 + 补位，中英文与 ASCII 标记混排不错位。
func TestCalendarColumnWidthMixedMarkers(t *testing.T) {
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC) // 周日开头
	days := []api.HistoryDay{}
	statuses := []Status{StatusNormal, StatusLate, StatusEarly, StatusMissing, StatusUnverified, StatusNone, StatusFuture}
	for day := 1; day <= 7; day++ {
		date := fmt.Sprintf("2026-03-0%d", day)
		cell := CalendarCell{Date: date, Status: statuses[day-1]}
		if cell.Status != StatusFuture {
			cell.Shifts = []ShiftCell{}
		}
		days = append(days, api.HistoryDay{Date: date})
		_ = cell
	}
	// 直接构造逐状态格子，避免依赖当日记录。
	calendar := Calendar{Month: "2026-03", AsOf: now.Format(time.DateOnly)}
	for day := 1; day <= 7; day++ {
		calendar.Items = append(calendar.Items, CalendarCell{Date: fmt.Sprintf("2026-03-0%d", day), Status: statuses[day-1]})
	}
	for _, colored := range []bool{false, true} {
		text := RenderCalendar(calendar, colored)
		var rows []string
		for _, line := range strings.Split(text, NL) {
			if strings.Contains(line, "01正") || strings.Contains(line, "01未") || strings.Contains(line, "01早") || strings.Contains(line, "01迟") || strings.Contains(line, "01缺") || strings.Contains(line, "01?") || strings.Contains(line, "01废") || strings.Contains(line, " 01 ") || strings.Contains(line, " 01未") {
				rows = append(rows, line)
			}
		}
		if len(rows) != 1 {
			t.Fatalf("月历行数错误 %q", rows)
		}
		line := rows[0]
		for _, sequence := range []string{ESC + "[1;31m", ESC + "[33m", ESC + "[35m", ESC + "[0m"} {
			line = strings.ReplaceAll(line, sequence, "")
		}
		cells := []rune(line)
		for index := 0; index+cellWidth <= len(cells); index += cellWidth {
			cell := string(cells[index : index+cellWidth])
			if strings.TrimSpace(cell) == "" {
				continue
			}
			if displayWidthOf(cell) > cellWidth {
				t.Fatalf("格子超宽 %q", cell)
			}
		}
	}
}

func displayWidthOf(text string) int {
	width := 0
	for _, char := range text {
		width++
		if char > 0x7F {
			width++
		}
	}
	return width
}
