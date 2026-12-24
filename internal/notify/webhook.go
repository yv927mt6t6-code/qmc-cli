package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"strconv"
)

// feishuSignedURL 给飞书机器人 webhook 加签。
// 规则固定：先把毫秒时间戳和空串拼成字符串，
// 用 HMAC-SHA256（密钥是 secret）签一遍，再 base64 一次。
func feishuSignedURL(webhookURL, secret string, timestampMillis int64) (string, error) {
	endpoint, err := url.Parse(webhookURL)
	if err != nil || endpoint.Scheme == "" || endpoint.Host == "" {
		return "", fmt.Errorf("webhook 地址无效")
	}
	if secret == "" {
		return endpoint.String(), nil
	}
	query := endpoint.Query()
	timestamp := strconv.FormatInt(timestampMillis, 10)
	query.Set("timestamp", timestamp)
	query.Set("sign", signHMAC(secret, timestamp+"\n"))
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}

// dingtalkSignedURL 给钉钉机器人 webhook 加签。
// 规则固定：先把毫秒时间戳和空串拼成字符串，
// 用 HMAC-SHA256（密钥是 secret）签一遍，再 base64 一次。
func dingtalkSignedURL(webhookURL, secret string, timestampMillis int64) (string, error) {
	endpoint, err := url.Parse(webhookURL)
	if err != nil || endpoint.Scheme == "" || endpoint.Host == "" {
		return "", fmt.Errorf("webhook 地址无效")
	}
	if secret == "" {
		return endpoint.String(), nil
	}
	query := endpoint.Query()
	timestamp := strconv.FormatInt(timestampMillis, 10)
	query.Set("timestamp", timestamp)
	query.Set("sign", signHMAC(secret, timestamp+"\n"))
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}

// signHMAC 按飞书与钉钉文档约定做签名：HMAC-SHA256 后 base64。
func signHMAC(secret, payload string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
