package clock

import (
	"testing"
	"time"
)

// 时刻能换算成时长，供窗口计算用。
func TestParseClockTime(t *testing.T) {
	duration, err := ParseClockTime("08:15")
	if err != nil {
		t.Fatalf("ParseClockTime: %v", err)
	}
	if duration != 8*time.Hour+15*time.Minute {
		t.Errorf("08:15 应换算成 %v，实际 %v", 8*time.Hour+15*time.Minute, duration)
	}

	duration, err = ParseClockTime("08:15:30")
	if err != nil {
		t.Fatalf("ParseClockTime: %v", err)
	}
	if duration != 8*time.Hour+15*time.Minute+30*time.Second {
		t.Errorf("带秒的时刻换算不对：%v", duration)
	}
}

// 格式不对要报错，不能悄悄按 0 处理。
func TestParseClockTimeRejectsBadInput(t *testing.T) {
	for _, text := range []string{"", "8", "08:15:30:40", "ab:cd"} {
		if _, err := ParseClockTime(text); err == nil {
			t.Errorf("ParseClockTime(%q) 该报错", text)
		}
	}
}
