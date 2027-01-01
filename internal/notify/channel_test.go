package notify

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
)

// 签名向量写死在这里：期望值用 Go 标准库与 openssl 两套实现交叉算过，
// 测试不拿实现自己算期望值，算法被改动就会红。
const (
	feishuVectorTimestamp   = int64(1700000000) // 飞书用秒
	feishuVectorSecret      = "test-secret"
	feishuVectorSign        = "mbm4Y4oluIPQ00qlBIhX8vAZ0EKv3nw0LuTb91jPL84="
	dingtalkVectorTimestamp = int64(1700000000000) // 钉钉用毫秒
	dingtalkVectorSecret    = "test-secret"
	dingtalkVectorSign      = "BYMqUCZnSqbfPf1GCfZftO7Rg2g6P+Rp3/4+bLNtSGA="
	// sha256Size 是 HMAC-SHA256 输出的字节数。
	sha256Size = 32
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

// 飞书签名向量：秒级时间戳，待签串当 HMAC 的密钥、消息为空。
func TestFeishuSignatureMatchesVector(t *testing.T) {
	if got := feishuSignature(feishuVectorSecret, feishuVectorTimestamp); got != feishuVectorSign {
		t.Fatalf("飞书签名不对：%s（期望 %s）", got, feishuVectorSign)
	}
}

// 钉钉签名向量：毫秒级时间戳，secret 当 HMAC 的密钥、待签串当消息。
func TestDingTalkSignatureMatchesVector(t *testing.T) {
	if got := dingtalkSignature(dingtalkVectorSecret, dingtalkVectorTimestamp); got != dingtalkVectorSign {
		t.Fatalf("钉钉签名不对：%s（期望 %s）", got, dingtalkVectorSign)
	}
}

// 飞书的签名放请求体：timestamp 是秒级，sign 是写死的向量值。
func TestFeishuPayloadCarriesSignatureInBody(t *testing.T) {
	body, err := json.Marshal(feishuPayload("测试消息", feishuVectorSecret, feishuVectorTimestamp))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		MessageType string `json:"msg_type"`
		Content     struct {
			Text string `json:"text"`
		} `json:"content"`
		Timestamp int64  `json:"timestamp"`
		Sign      string `json:"sign"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("解析飞书请求体失败: %v\n%s", err, body)
	}
	if payload.MessageType != "text" || payload.Content.Text != "测试消息" {
		t.Fatalf("飞书请求体形状不对: %#v", payload)
	}
	if payload.Timestamp != feishuVectorTimestamp {
		t.Fatalf("飞书 timestamp 该是秒级 %d，实际 %d", feishuVectorTimestamp, payload.Timestamp)
	}
	if payload.Sign != feishuVectorSign {
		t.Fatalf("飞书请求体里的签名不对：%s（期望 %s）", payload.Sign, feishuVectorSign)
	}

	// 没填 secret 就不签名：body 里不该出现 timestamp 与 sign。
	plain, err := json.Marshal(feishuPayload("测试消息", "", feishuVectorTimestamp))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "sign") || strings.Contains(string(plain), "timestamp") {
		t.Fatalf("没填 secret 时不该带签名：%s", plain)
	}
}

// 钉钉的签名放 URL 查询参数：timestamp 是毫秒级，sign 是写死的向量值。
func TestDingTalkSignedURLCarriesSignatureInQuery(t *testing.T) {
	signed, err := dingtalkSignedURL("https://oapi.dingtalk.com/robot/send?access_token=<token>", dingtalkVectorSecret, dingtalkVectorTimestamp)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(signed)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	if query.Get("access_token") != "<token>" {
		t.Fatalf("原有的 access_token 该保留：%s", signed)
	}
	if query.Get("timestamp") != "1700000000000" {
		t.Fatalf("钉钉 timestamp 该是毫秒级 1700000000000，实际 %s", query.Get("timestamp"))
	}
	if query.Get("sign") != dingtalkVectorSign {
		t.Fatalf("钉钉 URL 里的签名不对：%s（期望 %s）", query.Get("sign"), dingtalkVectorSign)
	}
	// base64 里的 + 与 / 必须 URL 编码，否则平台收到的是被截断的签名。
	if strings.Contains(parsed.RawQuery, "+") || strings.Contains(parsed.RawQuery, "/") {
		t.Fatalf("签名里的 + 与 / 该做 URL 编码：%s", parsed.RawQuery)
	}

	// 没填 secret 就不加参数。
	plain, err := dingtalkSignedURL("https://oapi.dingtalk.com/robot/send?access_token=<token>", "", dingtalkVectorTimestamp)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain, "sign=") || strings.Contains(plain, "timestamp=") {
		t.Fatalf("没填 secret 时不该加签名参数：%s", plain)
	}
}

// 配了飞书 webhook 时，请求体要是 text 消息，签名在 body 里、timestamp 是秒级。
func TestSendFeishuUsesTextPayloadAndSignature(t *testing.T) {
	server, requests := startWebhookServer(t, http.StatusOK, `{"code":0}`)
	endpoint := server.URL + "/webhook?access_token=<token>"
	cfg := &config.Config{
		NotifyChannel:    config.ChannelFeishu,
		FeishuWebhookURL: endpoint,
		FeishuSecret:     "secret",
	}
	before := time.Now().Unix()
	if Send(cfg, "测试消息") != OutcomeSent {
		t.Fatal("飞书通知该发送成功")
	}
	after := time.Now().Unix()
	if len(*requests) != 1 {
		t.Fatalf("该只发一个请求，实际 %d 个", len(*requests))
	}
	var payload struct {
		MessageType string `json:"msg_type"`
		Content     struct {
			Text string `json:"text"`
		} `json:"content"`
		Timestamp int64  `json:"timestamp"`
		Sign      string `json:"sign"`
	}
	if err := json.Unmarshal([]byte((*requests)[0].body), &payload); err != nil {
		t.Fatalf("解析飞书请求体失败: %v\n%s", err, (*requests)[0].body)
	}
	if payload.MessageType != "text" || payload.Content.Text != "测试消息" {
		t.Fatalf("飞书请求体形状不对: %#v", payload)
	}
	if payload.Timestamp < before || payload.Timestamp > after {
		t.Fatalf("飞书 timestamp 该是当前秒级时间戳（%d~%d），实际 %d", before, after, payload.Timestamp)
	}
	raw, err := base64.StdEncoding.DecodeString(payload.Sign)
	if err != nil || len(raw) != sha256Size {
		t.Fatalf("飞书 sign 该是 base64 的 HMAC-SHA256 结果：%q（%v）", payload.Sign, err)
	}
	if strings.Contains((*requests)[0].rawQuery, "sign=") {
		t.Fatalf("飞书的签名该放 body，不该放 URL：%s", (*requests)[0].rawQuery)
	}
}

// 配了钉钉 webhook 时，请求体要是 text 消息，签名在 URL 查询参数里、timestamp 是毫秒级。
func TestSendDingTalkUsesTextPayloadAndSignature(t *testing.T) {
	server, requests := startWebhookServer(t, http.StatusOK, `{"errcode":0}`)
	endpoint := server.URL + "/robot/send?access_token=<token>"
	cfg := &config.Config{
		NotifyChannel:      config.ChannelDingTalk,
		DingTalkWebhookURL: endpoint,
		DingTalkSecret:     "secret",
	}
	before := time.Now().UnixMilli()
	if Send(cfg, "测试消息") != OutcomeSent {
		t.Fatal("钉钉通知该发送成功")
	}
	after := time.Now().UnixMilli()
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
	if strings.Contains((*requests)[0].body, "sign") {
		t.Fatalf("钉钉的签名该放 URL，不该放 body：%s", (*requests)[0].body)
	}
	values, err := url.ParseQuery((*requests)[0].rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	timestamp, err := strconv.ParseInt(values.Get("timestamp"), 10, 64)
	if err != nil {
		t.Fatalf("钉钉 URL 该带毫秒级 timestamp：%s", (*requests)[0].rawQuery)
	}
	if timestamp < before || timestamp > after {
		t.Fatalf("钉钉 timestamp 该是当前毫秒级时间戳（%d~%d），实际 %d", before, after, timestamp)
	}
	raw, err := base64.StdEncoding.DecodeString(values.Get("sign"))
	if err != nil || len(raw) != sha256Size {
		t.Fatalf("钉钉 sign 该是 base64 的 HMAC-SHA256 结果：%q（%v）", values.Get("sign"), err)
	}
}

// 渠道没配 webhook 时要明确跳过：没有请求，也不回退到别的渠道。
func TestSkipsUnconfiguredChannelWithoutFallback(t *testing.T) {
	_, requests := startWebhookServer(t, http.StatusOK, "{}")
	cfg := &config.Config{NotifyChannel: config.ChannelFeishu, TelegramToken: "token", TelegramChatID: "chat"}
	output := captureLog(t, func() {
		if Send(cfg, "测试消息") != OutcomeNotConfigured {
			t.Fatal("没配 webhook 时该记未配置，而不是发送失败")
		}
	})
	if !strings.Contains(output, "Feishu 缺 FEISHU_WEBHOOK_URL") {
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
			if Send(item.cfg, "测试消息") != OutcomeFailed {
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
		if Send(cfg, "测试消息") != OutcomeFailed {
			t.Fatal("请求失败时该记发送失败")
		}
	})
	if strings.Contains(output, "access_token") || strings.Contains(output, server.URL) {
		t.Fatalf("网络错误日志不该出现 webhook 地址或 token：%s", output)
	}
	if strings.Contains(output, "secret") {
		t.Fatalf("网络错误日志不该出现 secret：%s", output)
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

func TestWebhookBusinessFailure(test *testing.T) {
	for _, response := range []string{`{"errcode":123,"errmsg":"demo-sensitive"}`, `{"code":123}`, `<html>error</html>`} {
		server, _ := startWebhookServer(test, http.StatusOK, response)
		output := captureLog(test, func() {
			if postWebhook(test.Context(), "Feishu", server.URL, map[string]string{}) != OutcomeFailed {
				test.Error("业务失败不应报告通知成功")
			}
		})
		if strings.Contains(output, "demo-sensitive") {
			test.Error("不应记录响应内容")
		}
	}
}
