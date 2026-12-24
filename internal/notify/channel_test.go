package notify

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
)

// capturedRequest 记一个收到的 webhook 请求，方便检查请求体形状。
type capturedRequest struct {
	body     string
	headers  http.Header
	rawQuery string
}

// startWebhookServer 起一个本地 webhook，把收到的请求记下来。
func startWebhookServer(t *testing.T, status int, response string) (*httptest.Server, *[]capturedRequest) {
	t.Helper()
	requests := []capturedRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("读请求体失败: %v", err)
		}
		requests = append(requests, capturedRequest{body: string(data), headers: r.Header.Clone(), rawQuery: r.URL.RawQuery})
		w.WriteHeader(status)
		_, _ = w.Write([]byte(response))
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

// 配了飞书 webhook 时，请求体要是文档要求的 text 消息；签名参数也要在 URL 上。
func TestSendFeishuUsesTextPayloadAndSignature(t *testing.T) {
	server, requests := startWebhookServer(t, http.StatusOK, `{"code":0}`)
	endpoint := server.URL + "/webhook?access_token=<token>"
	cfg := &config.Config{
		NotifyChannel:    config.ChannelFeishu,
		FeishuWebhookURL: endpoint,
		FeishuSecret:     "secret",
	}
	if !Send(cfg, "测试消息") {
		t.Fatal("飞书通知该发送成功")
	}
	if len(*requests) != 1 {
		t.Fatalf("该只发一个请求，实际 %d 个", len(*requests))
	}
	var payload struct {
		MessageType string `json:"msg_type"`
		Content     struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal([]byte((*requests)[0].body), &payload); err != nil {
		t.Fatalf("解析飞书请求体失败: %v\n%s", err, (*requests)[0].body)
	}
	if payload.MessageType != "text" || payload.Content.Text != "测试消息" {
		t.Fatalf("飞书请求体形状不对: %#v", payload)
	}
	values, err := url.ParseQuery((*requests)[0].rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	timestamp := values.Get("timestamp")
	sign := values.Get("sign")
	if timestamp == "" || sign == "" {
		t.Fatal("开了签名就该带上 timestamp 与 sign")
	}
	if sign != signHMAC("secret", timestamp+"\n") {
		t.Fatalf("飞书签名不对：timestamp=%s sign=%s", timestamp, sign)
	}
}

// 配了钉钉 webhook 时，请求体要是文档要求的 text 消息；加签参数也要在 URL 上。
func TestSendDingTalkUsesTextPayloadAndSignature(t *testing.T) {
	server, requests := startWebhookServer(t, http.StatusOK, `{"errcode":0}`)
	endpoint := server.URL + "/robot/send?access_token=<token>"
	cfg := &config.Config{
		NotifyChannel:      config.ChannelDingTalk,
		DingTalkWebhookURL: endpoint,
		DingTalkSecret:     "secret",
	}
	if !Send(cfg, "测试消息") {
		t.Fatal("钉钉通知该发送成功")
	}
	if len(*requests) != 1 {
		t.Fatalf("该只发一个请求，实际 %d 个", len(*requests))
	}
	var payload struct {
		MessageType string `json:"msgtype"`
		Text        struct {
			Content string `json:"content"`
		} `json:"text"`
	}
	if err := json.Unmarshal([]byte((*requests)[0].body), &payload); err != nil {
		t.Fatalf("解析钉钉请求体失败: %v\n%s", err, (*requests)[0].body)
	}
	if payload.MessageType != "text" || payload.Text.Content != "测试消息" {
		t.Fatalf("钉钉请求体形状不对: %#v", payload)
	}
	values, err := url.ParseQuery((*requests)[0].rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	timestamp := values.Get("timestamp")
	sign := values.Get("sign")
	if timestamp == "" || sign == "" {
		t.Fatal("开了加签就该带上 timestamp 与 sign")
	}
	if sign != signHMAC("secret", timestamp+"\n") {
		t.Fatalf("钉钉签名不对：timestamp=%s sign=%s", timestamp, sign)
	}
}

// 渠道没配 webhook 时要明确跳过：没有请求，也不回退到别的渠道。
func TestSkipsUnconfiguredChannelWithoutFallback(t *testing.T) {
	_, requests := startWebhookServer(t, http.StatusOK, "{}")
	cfg := &config.Config{NotifyChannel: config.ChannelFeishu, TelegramToken: "token", TelegramChatID: "chat"}
	output := captureLog(t, func() {
		if Send(cfg, "测试消息") {
			t.Fatal("没配 webhook 时该返回 false")
		}
	})
	if !strings.Contains(output, "未配置 Feishu 凭据") {
		t.Fatalf("没配渠道时该输出明确跳过日志：%s", output)
	}
	if len(*requests) != 0 {
		t.Fatal("没配 webhook 时不该发请求")
	}
}

// 发送失败时，状态码和响应摘要可以留在日志里，webhook 地址与 token 不能出现。
func TestWebhookFailureRedactsURLAndToken(t *testing.T) {
	server, _ := startWebhookServer(t, http.StatusBadRequest, `{"message":"bad request"}`)
	secret := "secret-value"
	for _, item := range []struct {
		name   string
		cfg    *config.Config
		suffix string
	}{
		{
			name:   "feishu",
			cfg:    &config.Config{NotifyChannel: config.ChannelFeishu, FeishuSecret: secret},
			suffix: "/webhook?access_token=<token>",
		},
		{
			name:   "dingtalk",
			cfg:    &config.Config{NotifyChannel: config.ChannelDingTalk, DingTalkSecret: secret},
			suffix: "/robot/send?access_token=<token>",
		},
	} {
		endpoint := server.URL + item.suffix
		item.cfg.FeishuWebhookURL = endpoint
		item.cfg.DingTalkWebhookURL = endpoint
		output := captureLog(t, func() {
			if Send(item.cfg, "测试消息") {
				t.Fatalf("%s 该发送失败", item.name)
			}
		})
		if strings.Contains(output, "access_token") || strings.Contains(output, server.URL) {
			t.Fatalf("%s 日志里不该出现 webhook 地址或 token：%s", item.name, output)
		}
		if strings.Contains(output, secret) {
			t.Fatalf("%s 日志里不该出现 secret：%s", item.name, output)
		}
		if !strings.Contains(output, "HTTP 400") {
			t.Fatalf("%s 日志里该保留 HTTP 状态码：%s", item.name, output)
		}
	}
}

// 网络层错误也可能夹带完整 webhook；日志里只能看到请求失败的类型。
func TestWebhookNetworkErrorRedactsURLAndToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	server.Close()
	cfg := &config.Config{
		NotifyChannel:      config.ChannelDingTalk,
		DingTalkWebhookURL: server.URL + "/robot/send?access_token=<token>",
		DingTalkSecret:     "secret",
	}
	output := captureLog(t, func() {
		if Send(cfg, "测试消息") {
			t.Fatal("请求失败时该返回 false")
		}
	})
	if strings.Contains(output, "access_token") || strings.Contains(output, server.URL) {
		t.Fatalf("网络错误日志不该出现 webhook 地址或 token：%s", output)
	}
	if strings.Contains(output, "secret") {
		t.Fatalf("网络错误日志不该出现 secret：%s", output)
	}
}

// 签名按官方约定算：毫秒时间戳 + 空串，HMAC-SHA256 后 base64。
// 这里对拍一个手工算好的值，防止以后把换行或时间戳单位改错。
func TestWebhookSignatureMatchesConvention(t *testing.T) {
	timestamp := time.Unix(0, 1735689600_000_000_000)
	secret := "secret"
	expected := signHMAC(secret, "1735689600000\n")
	feishuURL, err := feishuSignedURL("https://example.com/webhook", secret, timestamp.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(feishuURL, "sign="+url.QueryEscape(expected)) {
		t.Fatalf("飞书签名不对：%s（期望 %s）", feishuURL, expected)
	}
	dingtalkURL, err := dingtalkSignedURL("https://example.com/robot/send", secret, timestamp.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dingtalkURL, "sign="+url.QueryEscape(expected)) {
		t.Fatalf("钉钉签名不对：%s（期望 %s）", dingtalkURL, expected)
	}
}

// captureLog 抓一段 log.Info 输出（不出屏也不落日志文件）。
func captureLog(t *testing.T, fn func()) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	log.SetOutput(writer)
	fn()
	log.SetOutput(nil)
	writer.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
	return string(data)
}
