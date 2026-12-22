package clock

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
)

// MinutesOf 把 "HH:MM" 换算成当天第几分钟；解析不了返回 -1。
func MinutesOf(value string) int {
	parsed, ok := ParseClock(value)
	if !ok {
		return -1
	}
	return parsed.minutes()
}

// Clock 表示「时:分」时刻。
type Clock struct {
	Hour   int
	Minute int
}

func (c Clock) minutes() int { return c.Hour*60 + c.Minute }

func (c Clock) String() string { return fmt.Sprintf("%02d:%02d", c.Hour, c.Minute) }

// ParseClock 解析 "HH:MM" 或 "HH:MM:SS"。
func ParseClock(text string) (Clock, bool) {
	parts := strings.Split(strings.TrimSpace(text), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return Clock{}, false
	}
	hour, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return Clock{}, false
	}
	minute, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return Clock{}, false
	}
	return Clock{Hour: hour, Minute: minute}, true
}

// CompareClock 按「时:分」比较两个时刻。
func CompareClock(left, right Clock) int {
	return cmp.Compare(left.minutes(), right.minutes())
}
