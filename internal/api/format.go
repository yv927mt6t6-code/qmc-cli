package api

import (
	"fmt"
	"qmc-attendance/internal/clock"
	"strings"
)

// OrUnknown 空值时给出占位说明。
func OrUnknown(value string) string {
	if strings.TrimSpace(value) == "" {
		return "未提供"
	}
	return value
}

// OrDash 空值时给出占位符。
func OrDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}

func offsetFromNormalText(record CheckinRecord) string {
	actual := clock.MinutesOf(record.ClockTime)
	normal := clock.MinutesOf(record.NormalTime)
	if actual < 0 || normal < 0 {
		return ""
	}
	diff := actual - normal
	if diff == 0 {
		return "与正常时间一致"
	}
	if diff < 0 {
		return fmt.Sprintf("比正常时间早 %d 分钟", -diff)
	}
	return fmt.Sprintf("比正常时间晚 %d 分钟", diff)
}
