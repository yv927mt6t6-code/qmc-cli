package api

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// 空值给占位符，有值原样返回。
func TestOrUnknownAndOrDash(t *testing.T) {
	if got := OrUnknown(""); got != "未提供" {
		t.Errorf("空值的占位符不对：%q", got)
	}
	if got := OrUnknown("   "); got != "未提供" {
		t.Errorf("只有空格的也算空：%q", got)
	}
	if got := OrUnknown("张三"); got != "张三" {
		t.Errorf("有值该原样返回：%q", got)
	}
	if got := OrDash(""); got != "-" {
		t.Errorf("空值的占位符不对：%q", got)
	}
	if got := OrDash("北京市"); got != "北京市" {
		t.Errorf("有值该原样返回：%q", got)
	}
}

// 签到时间与正常时间的差值要说得让人看得懂。
func TestOffsetFromNormalText(t *testing.T) {
	cases := []struct {
		clock  string
		normal string
		want   string
	}{
		{clock: "08:20:00", normal: "08:20:00", want: "与正常时间一致"},
		{clock: "08:15:00", normal: "08:20:00", want: "比正常时间早 5 分钟"},
		{clock: "08:25:00", normal: "08:20:00", want: "比正常时间晚 5 分钟"},
	}
	for _, item := range cases {
		got := offsetFromNormalText(CheckinRecord{ClockTime: item.clock, NormalTime: item.normal})
		if got != item.want {
			t.Errorf("offsetFromNormalText(%q, %q) = %q，应为 %q", item.clock, item.normal, got, item.want)
		}
	}
	if got := offsetFromNormalText(CheckinRecord{ClockTime: "", NormalTime: "08:20:00"}); got != "" {
		t.Errorf("没有签到时间时该返回空串，实际 %q", got)
	}
	if got := offsetFromNormalText(CheckinRecord{ClockTime: "08:20:00", NormalTime: "不是时间"}); got != "" {
		t.Errorf("正常时间坏了该返回空串，实际 %q", got)
	}
}

// 预览文本要截断，但别把长度算错。
func TestPreviewTextTruncates(t *testing.T) {
	long := strings.Repeat("甲", 300)
	got := PreviewText(long, 10)
	if len([]rune(got)) != 10 {
		t.Errorf("该截到 10 个字符，实际 %d 个", len([]rune(got)))
	}
	if !utf8.ValidString(got) {
		t.Errorf("截断后不该出现半个字：%q", got)
	}
	if PreviewText("  短  ", 10) != "短" {
		t.Errorf("该去掉首尾空白：%q", PreviewText("  短  ", 10))
	}
}
