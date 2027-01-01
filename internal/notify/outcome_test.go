package notify

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"qmc-attendance/internal/config"
)

// 三个渠道的「配置不可用」（缺凭据或地址格式不对）是同一种结果：
// 一个请求都没发，不能记成发送失败。
func TestOutcomeNotConfiguredForAllChannels(t *testing.T) {
	cases := []struct {
		name    string
		cfg     *config.Config
		wantLog string
	}{
		{"Telegram 缺凭据", &config.Config{NotifyChannel: config.ChannelTelegram}, "Telegram 缺 TELEGRAM_BOT_TOKEN / TELEGRAM_CHAT_ID"},
		{"Feishu 缺凭据", &config.Config{NotifyChannel: config.ChannelFeishu}, "Feishu 缺 FEISHU_WEBHOOK_URL"},
		{"DingTalk 缺凭据", &config.Config{NotifyChannel: config.ChannelDingTalk}, "DingTalk 缺 DINGTALK_WEBHOOK_URL"},
		{"Telegram 地址无效", &config.Config{NotifyChannel: config.ChannelTelegram, TelegramToken: "bad%zztoken", TelegramChatID: "chat"}, "Telegram TELEGRAM_BOT_TOKEN 格式无效"},
		{"Feishu 地址无效", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.com/%zzhook"}, "Feishu FEISHU_WEBHOOK_URL 地址无效"},
		{"DingTalk 地址无效", &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.com/%zzhook"}, "DingTalk DINGTALK_WEBHOOK_URL 地址无效"},
		{"Feishu 查询串转义非法", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.com/hook?access_token=%zztoken"}, "Feishu FEISHU_WEBHOOK_URL 地址无效"},
		{"DingTalk 查询串转义非法", &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.com/robot?access_token=%zztoken"}, "DingTalk DINGTALK_WEBHOOK_URL 地址无效"},
		{"Feishu 查询串裸空格", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.com/hook?tag=a b"}, "Feishu FEISHU_WEBHOOK_URL 地址无效"},
		{"DingTalk 查询串裸空格", &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.com/robot?tag=a b"}, "DingTalk DINGTALK_WEBHOOK_URL 地址无效"},
		{"Feishu 协议不对", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "ftp://example.com/hook"}, "Feishu FEISHU_WEBHOOK_URL 地址无效"},
		{"DingTalk 端口越界", &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.com:99999/robot"}, "DingTalk DINGTALK_WEBHOOK_URL 地址无效"},
		{"Feishu 没有主机名", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://:8443/hook"}, "Feishu FEISHU_WEBHOOK_URL 地址无效"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			outcome := OutcomeFailed
			output := captureLog(t, func() {
				outcome = Send(item.cfg, "测试消息")
			})
			if outcome != OutcomeNotConfigured {
				t.Fatalf("%s 配置不可用时该记未配置，实际 %q", item.name, outcome)
			}
			if outcome.String() != "未发送（配置不可用）" {
				t.Fatalf("提示文案不对：%q", outcome.String())
			}
			if !strings.Contains(output, item.wantLog) {
				t.Fatalf("%s 日志该说明缺配置：%s", item.name, output)
			}
			if strings.Contains(output, "发送失败") {
				t.Fatalf("%s 缺配置不该说发送失败：%s", item.name, output)
			}
		})
	}
}

// 配了凭据但请求失败：记「发送失败」，与「没配凭据」区分开。
func TestOutcomeFailedWhenRequestRejected(t *testing.T) {
	server, requests := startWebhookServer(t, http.StatusInternalServerError, "{}")
	cfg := &config.Config{
		NotifyChannel:    config.ChannelFeishu,
		FeishuWebhookURL: server.URL + "/webhook?access_token=<token>",
	}
	outcome := OutcomeSent
	captureLog(t, func() {
		outcome = Send(cfg, "测试消息")
	})
	if outcome != OutcomeFailed {
		t.Fatalf("发送失败时该记发送失败，实际 %q", outcome)
	}
	if outcome.String() != "发送失败" {
		t.Fatalf("提示文案不对：%q", outcome.String())
	}
	if len(*requests) != 1 {
		t.Fatalf("该尝试过一次请求，实际 %d 次", len(*requests))
	}
}

// 三种结果的文案互不相同，执行记录里一眼能看出发生了什么。
func TestOutcomeStrings(t *testing.T) {
	if OutcomeSent.String() != "已发送" {
		t.Fatalf("已发送文案不对：%q", OutcomeSent.String())
	}
	if OutcomeNotConfigured.String() != "未发送（配置不可用）" {
		t.Fatalf("未配置文案不对：%q", OutcomeNotConfigured.String())
	}
	if OutcomeFailed.String() != "发送失败" {
		t.Fatalf("发送失败文案不对：%q", OutcomeFailed.String())
	}
}

// 配置不可用要说清是哪一项：没填与填了但格式不对是两种原因。
func TestCheckConfiguredReasons(t *testing.T) {
	cases := []struct {
		name       string
		cfg        *config.Config
		wantOK     bool
		wantReason string
	}{
		{"Telegram 齐全", &config.Config{NotifyChannel: config.ChannelTelegram, TelegramToken: "token", TelegramChatID: "chat"}, true, ""},
		{"Telegram 缺会话 id", &config.Config{NotifyChannel: config.ChannelTelegram, TelegramToken: "token"}, false, "缺 TELEGRAM_CHAT_ID"},
		{"Telegram token 格式无效", &config.Config{NotifyChannel: config.ChannelTelegram, TelegramToken: "bad%zztoken", TelegramChatID: "chat"}, false, "TELEGRAM_BOT_TOKEN 格式无效"},
		{"Feishu 齐全", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.com/hook"}, true, ""},
		{"Feishu 缺地址", &config.Config{NotifyChannel: config.ChannelFeishu}, false, "缺 FEISHU_WEBHOOK_URL"},
		{"Feishu 地址无效", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.com/%zzhook"}, false, "FEISHU_WEBHOOK_URL 地址无效"},
		{"Feishu 查询串转义非法", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.com/hook?access_token=%zztoken"}, false, "FEISHU_WEBHOOK_URL 地址无效"},
		{"Feishu 查询串裸空格", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.com/hook?tag=a b"}, false, "FEISHU_WEBHOOK_URL 地址无效"},
		{"Feishu 查询串已转义空格", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.com/hook?tag=a%20b"}, true, ""},
		{"Feishu 协议不对", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "ftp://example.com/hook"}, false, "FEISHU_WEBHOOK_URL 地址无效"},
		{"Feishu 端口越界", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.com:99999/hook"}, false, "FEISHU_WEBHOOK_URL 地址无效"},
		{"Feishu 没有主机名", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://:8443/hook"}, false, "FEISHU_WEBHOOK_URL 地址无效"},
		{"DingTalk 齐全", &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.com/hook"}, true, ""},
		{"DingTalk 缺地址", &config.Config{NotifyChannel: config.ChannelDingTalk}, false, "缺 DINGTALK_WEBHOOK_URL"},
		{"DingTalk 地址无效", &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.com/%zzhook"}, false, "DINGTALK_WEBHOOK_URL 地址无效"},
		{"DingTalk 查询串转义非法", &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.com/robot?access_token=%zztoken"}, false, "DINGTALK_WEBHOOK_URL 地址无效"},
		{"DingTalk 协议不对", &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "ftp://example.com/robot"}, false, "DINGTALK_WEBHOOK_URL 地址无效"},
		{"DingTalk 端口越界", &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.com:99999/robot"}, false, "DINGTALK_WEBHOOK_URL 地址无效"},
		{"DingTalk 没有主机名", &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://:8443/robot"}, false, "DINGTALK_WEBHOOK_URL 地址无效"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			ok, reason := CheckConfigured(item.cfg)
			if ok != item.wantOK {
				t.Fatalf("可用性判断不对：%v / %q", ok, reason)
			}
			if reason != item.wantReason {
				t.Fatalf("原因不对：%q（期望 %q）", reason, item.wantReason)
			}
		})
	}
}

// 配置不可用时一个请求都不能发出去：这里用计数传输器兜住。
func TestNotConfiguredSendsNoRequest(t *testing.T) {
	transport := &countingTransport{}
	original := http.DefaultTransport
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, cfg := range []*config.Config{
		{NotifyChannel: config.ChannelTelegram},
		{NotifyChannel: config.ChannelTelegram, TelegramToken: "bad%zztoken", TelegramChatID: "chat"},
		{NotifyChannel: config.ChannelFeishu},
		{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.com/%zzhook"},
		{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.com/hook?access_token=%zztoken"},
		{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "ftp://example.com/hook"},
		{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.com:99999/hook"},
		{NotifyChannel: config.ChannelDingTalk},
		{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.com/%zzhook"},
		{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.com/robot?access_token=%zztoken"},
		{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "ftp://example.com/robot"},
		{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.com:99999/robot"},
	} {
		captureLog(t, func() {
			if outcome := Send(cfg, "测试消息"); outcome != OutcomeNotConfigured {
				t.Fatalf("配置不可用时该记未配置，实际 %q", outcome)
			}
		})
	}
	if transport.calls != 0 {
		t.Fatalf("配置不可用时不该发请求，实际 %d 次", transport.calls)
	}
}

// Telegram 令牌里嵌着 Unicode 空白或控制字符也该在本地拦下，一个请求都不发。
func TestTelegramTokenRejectsUnicodeWhitespaceAndControl(t *testing.T) {
	transport := &countingTransport{}
	original := http.DefaultTransport
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, token := range []string{
		"bad\u3000token",
		"bad\u00a0token",
		"bad\u0081token",
		"bad\ttoken",
		"bad token",
	} {
		cfg := &config.Config{NotifyChannel: config.ChannelTelegram, TelegramToken: token, TelegramChatID: "chat"}
		ok, _ := CheckConfigured(cfg)
		if ok {
			t.Fatalf("含空白或控制字符的令牌该判无效：%q", token)
		}
		captureLog(t, func() {
			if outcome := Send(cfg, "测试消息"); outcome != OutcomeNotConfigured {
				t.Fatalf("令牌含空白时该记未配置，实际 %q", outcome)
			}
		})
	}
	if transport.calls != 0 {
		t.Fatalf("配置不可用时不该发请求，实际 %d 次", transport.calls)
	}
}

// 钉钉加签时只追加两个签名参数：原有的 access_token 一个都不能丢。
func TestDingTalkSigningKeepsOriginalQuery(t *testing.T) {
	signed, err := dingtalkSignedURL("https://example.com/robot/send?access_token=abc123", "secret", 1700000000000)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(signed)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	if query.Get("access_token") != "abc123" {
		t.Fatalf("加签后不该丢掉 access_token：%s", signed)
	}
	if query.Get("timestamp") != "1700000000000" {
		t.Fatalf("加签后该有 timestamp：%s", signed)
	}
	if query.Get("sign") == "" {
		t.Fatalf("加签后该有 sign：%s", signed)
	}
}

// 钉钉加签时旧 timestamp / sign 要被替换掉，最终查询串里每个键只出现一次。
func TestDingTalkSigningReplacesOldSignature(t *testing.T) {
	const timestamp = int64(1700000000000)
	secret := "secret"
	sign := dingtalkSignature(secret, timestamp)
	webhook := "https://example.com/robot/send?access_token=abc123&timestamp=111&sign=old"

	signed, err := dingtalkSignedURL(webhook, secret, timestamp)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(signed)
	if err != nil {
		t.Fatal(err)
	}
	values := parsed.Query()
	if len(values["timestamp"]) != 1 || values.Get("timestamp") != strconv.FormatInt(timestamp, 10) {
		t.Fatalf("timestamp 只该有一个且是本次的值：%s", signed)
	}
	if len(values["sign"]) != 1 || values.Get("sign") != sign {
		t.Fatalf("sign 只该有一个且是本次算出来的：%s", signed)
	}
	if values.Get("access_token") != "abc123" {
		t.Fatalf("access_token 不该丢：%s", signed)
	}
	// 编码过的键名（%73ign = sign）也得被认出来、被替换掉。
	webhook = "https://example.com/robot/send?access_token=abc123&%73ign=old"
	signed, err = dingtalkSignedURL(webhook, secret, timestamp)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ = url.Parse(signed)
	if len(parsed.Query()["sign"]) != 1 {
		t.Fatalf("编码键名的旧 sign 也该被替换：%s", signed)
	}
}

// 非法地址本地就该判为不可用：一个请求都不该发。
func TestInvalidWebhookNeverReachesTransport(t *testing.T) {
	transport := &countingTransport{}
	original := http.DefaultTransport
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, webhook := range []string{
		"https://example.com/hook?access_token=%zztoken",
		"https://example.com/hook?tag=a b",
		"ftp://example.com/hook",
		"https://example.com:99999/hook",
		"https://:8443/hook",
		"https://example.com/%zzhook",
	} {
		for _, cfg := range []*config.Config{
			{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: webhook},
			{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: webhook, DingTalkSecret: "secret"},
		} {
			captureLog(t, func() {
				if outcome := Send(cfg, "测试消息"); outcome != OutcomeNotConfigured {
					t.Fatalf("%s 该在本地判为不可用，实际 %q", webhook, outcome)
				}
			})
		}
	}
	if transport.calls != 0 {
		t.Fatalf("非法地址不该发请求，实际 %d 次", transport.calls)
	}
}

// countingTransport 数一数真的发出了几个请求。
type countingTransport struct {
	calls int
}

func (t *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.calls++
	return nil, errors.New("测试里不该真的发请求")
}
