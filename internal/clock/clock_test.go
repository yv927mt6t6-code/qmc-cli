package clock

import "testing"

// 「时:分」和「时:分:秒」都能解析；解析不了就返回 false。
func TestParseClock(t *testing.T) {
	cases := []struct {
		text  string
		hour  int
		min   int
		valid bool
	}{
		{text: "08:15", hour: 8, min: 15, valid: true},
		{text: "8:15", hour: 8, min: 15, valid: true},
		{text: "08:15:30", hour: 8, min: 15, valid: true},
		{text: " 08 : 15 ", hour: 8, min: 15, valid: true},
		{text: "23:59", hour: 23, min: 59, valid: true},
		{text: "", valid: false},
		{text: "8", valid: false},
		{text: "08", valid: false},
		{text: "08:15:30:40", valid: false},
		{text: "ab:cd", valid: false},
	}
	for _, item := range cases {
		got, ok := ParseClock(item.text)
		if ok != item.valid {
			t.Errorf("ParseClock(%q) 的 ok = %v，应为 %v", item.text, ok, item.valid)
			continue
		}
		if ok && (got.Hour != item.hour || got.Minute != item.min) {
			t.Errorf("ParseClock(%q) = %+v，应为 %02d:%02d", item.text, got, item.hour, item.min)
		}
	}
}

// 时刻要能排大小，也要能转成当天第几分钟。
func TestCompareClockAndMinutesOf(t *testing.T) {
	early := Clock{Hour: 8, Minute: 15}
	late := Clock{Hour: 19, Minute: 20}
	if CompareClock(early, late) >= 0 {
		t.Error("早的时刻该排在前")
	}
	if CompareClock(late, early) <= 0 {
		t.Error("晚的时刻该排在后")
	}
	if CompareClock(early, early) != 0 {
		t.Error("同一个时刻该相等")
	}
	if got := MinutesOf("08:15"); got != 8*60+15 {
		t.Errorf("MinutesOf(\"08:15\") = %d，应为 %d", got, 8*60+15)
	}
	if got := MinutesOf("不是时刻"); got != -1 {
		t.Errorf("解析不了时该返回 -1，实际 %d", got)
	}
}

// 时刻打印成「时:分」，不足两位补零。
func TestClockString(t *testing.T) {
	if got := (Clock{Hour: 8, Minute: 5}).String(); got != "08:05" {
		t.Errorf("String() = %q，应为 08:05", got)
	}
}

func TestRejectOutOfRange(test *testing.T) {
	for _, value := range []string{"24:01", "08:60", "08:00:60", "08:00:xx", "-1:00"} {
		if _, ok := ParseClock(value); ok {
			test.Errorf("ParseClock 接受非法时刻 %q", value)
		}
		if _, err := ParseClockTime(value); err == nil {
			test.Errorf("ParseClockTime 接受非法时刻 %q", value)
		}
	}
}
