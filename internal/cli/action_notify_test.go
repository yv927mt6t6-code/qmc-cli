package cli

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
)

// countingTransport 数一数真的发出了几个请求，别的照常转发。
type countingTransport struct {
	base  http.RoundTripper
	calls int
}

func (t *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.calls++
	return t.base.RoundTrip(r)
}

// notifyTestEnv 装好测试要的东西：假的考勤查询（带调用计数）、计数的传输器。
func notifyTestEnv(t *testing.T) (*countingTransport, *int) {
	t.Helper()
	original := queryStatus
	t.Cleanup(func() { queryStatus = original })
	queries := 0
	queryStatus = func(*config.Config, string) (map[string]any, error) {
		queries++
		return map[string]any{}, nil
	}

	transport := &countingTransport{base: http.DefaultTransport}
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = transport.base })
	return transport, &queries
}

// 渠道配置不可用时（缺凭据、地址格式不对），notify-test 两种模式都要退出 1，
// 都要说清缺哪项或哪里不对，而且一个通知请求都不能发出去。
func TestNotifyTestExitsNonZeroWhenChannelUnusable(t *testing.T) {
	transport, queries := notifyTestEnv(t)
	log.SetOutput(os.Stderr)
	t.Cleanup(func() { log.SetOutput(nil) })

	cases := []struct {
		name       string
		cfg        *config.Config
		wantReason string
	}{
		{"telegram 缺凭据", &config.Config{NotifyChannel: config.ChannelTelegram}, "缺 TELEGRAM_BOT_TOKEN / TELEGRAM_CHAT_ID"},
		{"feishu 缺凭据", &config.Config{NotifyChannel: config.ChannelFeishu}, "缺 FEISHU_WEBHOOK_URL"},
		{"dingtalk 缺凭据", &config.Config{NotifyChannel: config.ChannelDingTalk}, "缺 DINGTALK_WEBHOOK_URL"},
		{"feishu 地址无效", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.invalid/%zzhook"}, "FEISHU_WEBHOOK_URL 地址无效"},
		{"dingtalk 地址无效", &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.invalid/%zzhook"}, "DINGTALK_WEBHOOK_URL 地址无效"},
		{"feishu 查询串转义非法", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://example.invalid/hook?access_token=%zztoken"}, "FEISHU_WEBHOOK_URL 地址无效"},
		{"dingtalk 查询串转义非法", &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.invalid/robot?access_token=%zztoken"}, "DINGTALK_WEBHOOK_URL 地址无效"},
		{"feishu 协议不对", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "ftp://example.invalid/hook"}, "FEISHU_WEBHOOK_URL 地址无效"},
		{"dingtalk 端口越界", &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkWebhookURL: "https://example.invalid:99999/robot"}, "DINGTALK_WEBHOOK_URL 地址无效"},
		{"feishu 没有主机名", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: "https://:8443/hook"}, "FEISHU_WEBHOOK_URL 地址无效"},
		{"telegram token 格式无效", &config.Config{NotifyChannel: config.ChannelTelegram, TelegramToken: "bad%zztoken", TelegramChatID: "chat"}, "TELEGRAM_BOT_TOKEN 格式无效"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			code := 0
			output := captureStdout(t, func() { code = runNotifyTest(item.cfg, Options{}, "") })
			if code != 1 {
				t.Fatalf("文本模式应退出 1，实际 %d（%q）", code, output)
			}
			if !strings.Contains(output, item.wantReason) {
				t.Fatalf("文本模式该说明原因 %q：%q", item.wantReason, output)
			}
			if strings.Contains(output, "发送失败") {
				t.Fatalf("没发出去不该说发送失败：%q", output)
			}

			code = 0
			jsonOutput := captureStdout(t, func() { code = runNotifyTest(item.cfg, Options{JSONOut: true}, "") })
			if code != 1 {
				t.Fatalf("JSON 模式应退出 1，实际 %d（%q）", code, jsonOutput)
			}
			var payload struct {
				Sent    bool   `json:"sent"`
				Result  string `json:"result"`
				Reason  string `json:"reason"`
				Channel string `json:"channel"`
			}
			if err := json.Unmarshal([]byte(jsonOutput), &payload); err != nil {
				t.Fatalf("JSON 不合法: %v：%s", err, jsonOutput)
			}
			if payload.Sent {
				t.Fatalf("没发出去不该报已发送：%s", jsonOutput)
			}
			if payload.Result != "未发送（配置不可用）" {
				t.Fatalf("JSON 的结果不对：%s", jsonOutput)
			}
			if payload.Reason != item.wantReason {
				t.Fatalf("JSON 的原因不对：%q（期望 %q）", payload.Reason, item.wantReason)
			}
			if payload.Channel == "" {
				t.Fatalf("JSON 该说明用的是哪个渠道：%s", jsonOutput)
			}
		})
	}
	if transport.calls != 0 {
		t.Fatalf("配置不可用时不该发通知请求，实际 %d 次", transport.calls)
	}
	if *queries != 0 {
		t.Fatalf("配置不可用时不该查考勤，实际 %d 次", *queries)
	}
}

// 整条命令在通知配置不可用时一个请求都不发：
// 不探测考勤凭据、不查考勤、不查节假日、不发通知。
func TestRunActionNotifyTestMakesNoRequestWhenChannelUnusable(t *testing.T) {
	transport, queries := notifyTestEnv(t)
	log.SetOutput(os.Stderr)
	t.Cleanup(func() { log.SetOutput(nil) })
	originalLogin := loginForToken
	t.Cleanup(func() { loginForToken = originalLogin })
	loginForToken = func(*config.Config) (string, string, error) {
		t.Error("通知配置不可用时不该去登录")
		return "", "", errors.New("不该登录")
	}

	cfg := &config.Config{NotifyChannel: config.ChannelTelegram}
	code := 0
	output := captureStdout(t, func() { code = RunAction(cfg, "notify-test", Options{NoProbe: true}) })
	if code != 1 {
		t.Fatalf("应退出 1，实际 %d（%q）", code, output)
	}
	if !strings.Contains(output, "缺 TELEGRAM_BOT_TOKEN / TELEGRAM_CHAT_ID") {
		t.Fatalf("该说明缺哪项：%q", output)
	}
	if transport.calls != 0 {
		t.Fatalf("通知配置不可用时不该发任何请求，实际 %d 次", transport.calls)
	}
	if *queries != 0 {
		t.Fatalf("通知配置不可用时不该查考勤，实际 %d 次", *queries)
	}
}

// 真的发出去才退出 0；平台拒收则两种模式都退出 1。
func TestNotifyTestExitCodesFollowDelivery(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer ok.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bad.Close()

	cases := []struct {
		name     string
		cfg      *config.Config
		wantCode int
		wantSent bool
	}{
		{"渠道确认", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: ok.URL + "/webhook?access_token=<token>"}, 0, true},
		{"平台拒收", &config.Config{NotifyChannel: config.ChannelFeishu, FeishuWebhookURL: bad.URL + "/webhook?access_token=<token>"}, 1, false},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			transport, _ := notifyTestEnv(t)
			log.SetOutput(os.Stderr)
			t.Cleanup(func() { log.SetOutput(nil) })

			code := 0
			before := transport.calls
			output := captureStdout(t, func() { code = runNotifyTest(item.cfg, Options{}, "") })
			if code != item.wantCode {
				t.Fatalf("文本模式退出码不对：%d（期望 %d，%q）", code, item.wantCode, output)
			}
			if transport.calls-before != 1 {
				t.Fatalf("文本模式该发一次通知请求，实际 %d 次", transport.calls-before)
			}
			code = 0
			before = transport.calls
			jsonOutput := captureStdout(t, func() { code = runNotifyTest(item.cfg, Options{JSONOut: true}, "") })
			if code != item.wantCode {
				t.Fatalf("JSON 模式退出码不对：%d（期望 %d，%q）", code, item.wantCode, jsonOutput)
			}
			if transport.calls-before != 1 {
				t.Fatalf("JSON 模式该发一次通知请求，实际 %d 次", transport.calls-before)
			}
			var payload struct {
				Sent bool `json:"sent"`
			}
			if err := json.Unmarshal([]byte(jsonOutput), &payload); err != nil {
				t.Fatalf("JSON 不合法: %v：%s", err, jsonOutput)
			}
			if payload.Sent != item.wantSent {
				t.Fatalf("JSON 的 sent 不对：%s", jsonOutput)
			}
		})
	}
}
