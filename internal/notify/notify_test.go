package notify

import (
	"encoding/base64"
	"qmc-attendance/internal/api"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestBuildResultMessageIncludesClockedRecord(t *testing.T) {
	state := map[string]any{
		"userInfo":       map[string]any{"groupName": "示例考勤组"},
		"attCensusNodes": []any{map[string]any{"shiftType": float64(2), "shiftTypeText": "下班", "clockTime": "19:27:07", "normalTime": "17:30:00", "clockStateText": "正常", "clockAddress": "示例园区"}},
	}
	message := BuildResultMessage(ResultOptions{Title: "成功", State: state, Slot: api.ShiftOffDuty, HasSlot: true})
	text := RenderPlain(message)
	for _, expected := range []string{"示例考勤组", "19:27:07", "正常"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("通知里缺少 %q:\n%s", expected, text)
		}
	}
}

func TestBuildResultMessageOmitsTokenLineWhenUnavailable(t *testing.T) {
	message := BuildResultMessage(ResultOptions{Title: "跳过", Reason: "非工作日"})
	text := RenderPlain(message)
	if strings.Contains(text, "🔑 token") {
		t.Fatalf("没有 token 时不该出现 token 行:\n%s", text)
	}
	if strings.Contains(text, "未知") {
		t.Fatalf("不该出现「未知」占位:\n%s", text)
	}

	withToken := BuildResultMessage(ResultOptions{Title: "成功", Token: "not-a-jwt"})
	withTokenText := RenderPlain(withToken)
	if strings.Contains(withTokenText, "🔑 token") {
		t.Fatalf("无法解析的 token 不该出现 token 行:\n%s", withTokenText)
	}
}

// 没有坐标时（预览通知的场景），地点与坐标两行都该省略，别显示 0,0。
func TestBuildResultMessageOmitsPlaceAndCoordsWhenUnknown(t *testing.T) {
	message := BuildResultMessage(ResultOptions{Title: "预览", Reason: "示例"})
	text := RenderPlain(message)
	for _, unwanted := range []string{"🏢 考勤点", "📐 提交坐标"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("没有坐标时不该出现 %q:\n%s", unwanted, text)
		}
	}

	place := map[string]any{"placeName": "示例园区", "placeRange": 100}
	coords := [2]float64{121.4, 30.9}
	offset := 12.5
	full := BuildResultMessage(ResultOptions{
		Title: "预览", Place: place, Coords: &coords, OffsetM: &offset,
	})
	fullText := RenderPlain(full)
	for _, expected := range []string{"示例园区", "121.400000", "偏移 12.5m"} {
		if !strings.Contains(fullText, expected) {
			t.Fatalf("有坐标时该出现 %q:\n%s", expected, fullText)
		}
	}
}

// 通知里的「允许半径」要显示真实值；考勤点 map 里放的是 int 也要认。
func TestBuildResultMessageShowsPlaceRange(t *testing.T) {
	place := map[string]any{"placeName": "示例园区", "placeRange": 100}
	message := BuildResultMessage(ResultOptions{Title: "打卡结果", Place: place})
	text := RenderPlain(message)
	if !strings.Contains(text, "允许半径 100m") {
		t.Fatalf("通知里该显示「允许半径 100m」:\n%s", text)
	}

	floatPlace := map[string]any{"placeName": "示例园区", "placeRange": float64(200)}
	message = BuildResultMessage(ResultOptions{Title: "打卡结果", Place: floatPlace})
	text = RenderPlain(message)
	if !strings.Contains(text, "允许半径 200m") {
		t.Fatalf("通知里该显示「允许半径 200m」:\n%s", text)
	}

	withoutRange := map[string]any{"placeName": "示例园区"}
	message = BuildResultMessage(ResultOptions{Title: "打卡结果", Place: withoutRange})
	text = RenderPlain(message)
	if !strings.Contains(text, "允许半径 -") {
		t.Fatalf("半径缺失时该显示「允许半径 -」:\n%s", text)
	}
}

func TestTokenExpiryTextForValidToken(t *testing.T) {
	// 构造一个 1 小时后过期的 JWT（只关心 payload 的 exp 字段）
	now := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":` + strconv.FormatInt(now.Add(time.Hour).Unix(), 10) + `}`))
	token := "eyJhbGciOiJIUzI1NiJ9." + payload + ".sig"
	text := tokenExpiryText(token, now)
	if !strings.Contains(text, "到期") {
		t.Fatalf("有效 token 应给出到期时间，实际 %q", text)
	}
	if tokenExpiryText("", now) != "" {
		t.Fatal("空 token 应返回空串")
	}
}

// 截断要按字符算：按字节截会把 emoji 劈成半个，输出就是一串乱码。
func TestTruncateRunesKeepsWholeCharacters(t *testing.T) {
	message := "🌴 量子密信签到跳过 🎉🎉🎉"
	truncated := truncateRunes(message, 10)
	if !utf8.ValidString(truncated) {
		t.Fatalf("截断后不该出现半个字符：%q", truncated)
	}
	for _, item := range truncated {
		if item == '\uFFFD' {
			t.Fatalf("截断后不该出现替换字符：%q", truncated)
		}
	}
	if !strings.HasSuffix(truncated, "…") {
		t.Fatalf("超长截断该带省略号：%q", truncated)
	}
}

// 没超长就原样返回，不加省略号。
func TestTruncateRunesKeepsShortText(t *testing.T) {
	if got := truncateRunes("短消息", 40); got != "短消息" {
		t.Fatalf("短消息不该被改：%q", got)
	}
}
