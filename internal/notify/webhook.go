package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"strconv"
)

// parseWebhookURL 解析并校验 webhook 地址：必须带 scheme 与 host。
// 出错只说「地址无效」，不回显地址本身（里面通常带 token）。
func parseWebhookURL(webhookURL string) (*url.URL, error) {
	endpoint, err := url.Parse(webhookURL)
	if err != nil || endpoint.Scheme == "" || endpoint.Host == "" {
		return nil, fmt.Errorf("webhook 地址无效")
	}
	return endpoint, nil
}

// feishuSignature 按飞书自定义机器人的约定算签名：
// 时间戳是 Unix 秒；待签串（时间戳 + 换行 + secret）当 HMAC-SHA256 的密钥，
// 消息为空；结果是标准 base64。飞书的签名放在请求体里，不放 URL。
func feishuSignature(secret string, timestampSeconds int64) string {
	stringToSign := fmt.Sprintf("%d\n%s", timestampSeconds, secret)
	mac := hmac.New(sha256.New, []byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// feishuPayload 组飞书 text 消息体；填了 secret 时把 timestamp 与 sign 一起放进 body。
func feishuPayload(message, secret string, timestampSeconds int64) map[string]any {
	payload := map[string]any{
		"msg_type": "text",
		"content":  map[string]any{"text": message},
	}
	if secret == "" {
		return payload
	}
	payload["timestamp"] = timestampSeconds
	payload["sign"] = feishuSignature(secret, timestampSeconds)
	return payload
}

// dingtalkSignature 按钉钉加签约定算签名：
// 时间戳是 Unix 毫秒；secret 当 HMAC-SHA256 的密钥，
// 待签串（时间戳 + 换行 + secret）当消息；结果是标准 base64。
func dingtalkSignature(secret string, timestampMillis int64) string {
	stringToSign := fmt.Sprintf("%d\n%s", timestampMillis, secret)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// dingtalkSignedURL 给钉钉 webhook 地址加上 timestamp 与 sign 两个查询参数。
// base64 里的 + / = 由 query.Encode() 做 URL 编码。
func dingtalkSignedURL(webhookURL, secret string, timestampMillis int64) (string, error) {
	endpoint, err := parseWebhookURL(webhookURL)
	if err != nil {
		return "", err
	}
	if secret == "" {
		return endpoint.String(), nil
	}
	query := endpoint.Query()
	query.Set("timestamp", strconv.FormatInt(timestampMillis, 10))
	query.Set("sign", dingtalkSignature(secret, timestampMillis))
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}
