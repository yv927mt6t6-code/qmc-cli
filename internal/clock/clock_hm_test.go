package clock

import "testing"

// 「时:分」能解析就返回；解析不了用兜底值（兜底值也是配置里的默认值）。
func TestParseHM(t *testing.T) {
	parsed := ParseHM("08:18", "09:30")
	if parsed.Hour != 8 || parsed.Minute != 18 {
		t.Errorf("ParseHM(\"08:18\") = %s，应为 8:18", parsed)
	}
	parsed = ParseHM("不是时刻", "09:30")
	if parsed.Hour != 9 || parsed.Minute != 30 {
		t.Errorf("解析不了时该用兜底值，实际 %s", parsed)
	}
	parsed = ParseHM("08:xx", "09:30")
	if parsed.Hour != 9 || parsed.Minute != 30 {
		t.Errorf("分钟坏了该用兜底值，实际 %s", parsed)
	}
}
