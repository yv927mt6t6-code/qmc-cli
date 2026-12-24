package notify

import (
	"strings"
	"testing"

	"qmc-attendance/internal/config"
)

// 同一份结构化内容要得到两种渲染：Telegram 是旧版逐字一致的 HTML，
// 飞书与钉钉是纯文本，不能把 <b> 这类标签原样带过去。
func TestMessageRenderingMatchesChannels(t *testing.T) {
	message := Message{
		Title: "<预览>",
		Lines: []MessageLine{
			{Label: "💬 说明", Value: "文本 & <标签>"},
		},
		Notes: []string{"📊 今日记录", "     下班卡  19:27:07"},
	}
	html := RenderTelegram(message)
	plain := RenderPlain(message)
	expectedHTML := "<b>&lt;预览&gt;</b>\n💬 说明 文本 &amp; &lt;标签&gt;\n📊 今日记录\n     下班卡  19:27:07"
	if html != expectedHTML {
		t.Fatalf("Telegram HTML 该与旧版本逐字一致：\n%s\n期望:\n%s", html, expectedHTML)
	}
	expectedPlain := "<预览>\n💬 说明 文本 & <标签>\n📊 今日记录\n     下班卡  19:27:07"
	if plain != expectedPlain {
		t.Fatalf("纯文本渲染不对：\n%s\n期望:\n%s", plain, expectedPlain)
	}
	for _, forbidden := range []string{"<b>", "</b>", "&amp;", "&lt;", "&gt;"} {
		if strings.Contains(plain, forbidden) {
			t.Fatalf("纯文本里不该有 HTML 标签或转义：%q", forbidden)
		}
	}
}

// 渠道选渲染这一步要落在 SendResult：Telegram 用 HTML，其他渠道用纯文本。
func TestSendResultRendersPerChannel(t *testing.T) {
	message := Message{Title: "预览", Lines: []MessageLine{{Label: "💬 说明", Value: "文本"}}}
	for _, item := range []struct {
		channel  string
		expected string
	}{
		{channel: config.ChannelTelegram, expected: "<b>预览</b>\n💬 说明 文本"},
		{channel: config.ChannelFeishu, expected: "预览\n💬 说明 文本"},
		{channel: config.ChannelDingTalk, expected: "预览\n💬 说明 文本"},
	} {
		cfg := &config.Config{NotifyChannel: item.channel}
		text := renderResultText(cfg, message)
		if text != item.expected {
			t.Fatalf("%s 的渲染不对：\n%s\n期望:\n%s", item.channel, text, item.expected)
		}
	}
}
