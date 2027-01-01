package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// parseWebhookURL 解析并校验 webhook 地址。
// 判定要严：地址得能解析、scheme 得是 http(s)、主机名不能空、端口要在合法范围，
// 查询串的转义也得合法 —— url.Values 会静默丢掉解析不出来的键值对，
// 那种地址发出去会把 access_token 之类的参数弄丢。
// 出错只说「地址无效」，不回显地址本身（里面通常带 token）。
func parseWebhookURL(webhookURL string) (*url.URL, error) {
	endpoint, err := url.Parse(webhookURL)
	if err != nil {
		return nil, fmt.Errorf("webhook 地址无效")
	}
	// 只认 http(s)：别的协议发不出 webhook 请求。
	if endpoint.Scheme != "http" && endpoint.Scheme != "https" {
		return nil, fmt.Errorf("webhook 地址无效")
	}
	// 主机名不能空（只有端口没有主机也不行）。
	if endpoint.Hostname() == "" {
		return nil, fmt.Errorf("webhook 地址无效")
	}
	// 端口要在 1–65535 之间。
	if port := endpoint.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return nil, fmt.Errorf("webhook 地址无效")
		}
	}
	// 查询串的百分号转义必须合法。
	if _, err := url.ParseQuery(endpoint.RawQuery); err != nil {
		return nil, fmt.Errorf("webhook 地址无效")
	}
	// 查询串逐段再查一遍：url.ParseQuery 会收下裸空格、控制字符这类原样不转义的内容，
	// 而它们进不了 HTTP 请求行 —— 服务端只会回一个 400。
	// 已经转义好的（%20、+）原样保留。
	if !queryEscaped(endpoint.RawQuery) {
		return nil, fmt.Errorf("webhook 地址无效")
	}
	return endpoint, nil
}

// queryEscaped 判断查询串里有没有原样不转义的空格或控制字符。
// 逐段看：键和值都按「=」分开检查，段内出现裸空格、控制字符就算不合格；
// 百分号转义由 url.ParseQuery 负责，这里不管。
func queryEscaped(rawQuery string) bool {
	for _, segment := range strings.Split(rawQuery, "&") {
		key, value, _ := strings.Cut(segment, "=")
		if !segmentEscaped(key) || !segmentEscaped(value) {
			return false
		}
	}
	return true
}

// segmentEscaped 判断一段查询参数里有没有裸空格或控制字符。
func segmentEscaped(segment string) bool {
	for _, r := range segment {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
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
// 原地址的查询串原样保留（里面通常有 access_token）：
// 重新编码整个查询串会改写用户自己的参数，base64 里的 + / = 也要转义。
func dingtalkSignedURL(webhookURL, secret string, timestampMillis int64) (string, error) {
	endpoint, err := parseWebhookURL(webhookURL)
	if err != nil {
		return "", err
	}
	if secret == "" {
		return endpoint.String(), nil
	}
	// 先去掉地址里已有的 timestamp / sign：留着会出现两套同名参数，
	// 服务端按首值验签就会失败。
	kept := dropSignatureKeys(endpoint.RawQuery)
	signed := "timestamp=" + strconv.FormatInt(timestampMillis, 10) +
		"&sign=" + url.QueryEscape(dingtalkSignature(secret, timestampMillis))
	if kept == "" {
		endpoint.RawQuery = signed
	} else {
		endpoint.RawQuery = kept + "&" + signed
	}
	return endpoint.String(), nil
}

// dropSignatureKeys 从查询串里去掉 timestamp 与 sign 这两个键，
// 其余段原样保留（顺序、编码、重复的业务键都不动）。
// 键名按解码后的名字比，所以 %73ign 这种编码键名也认得出来。
func dropSignatureKeys(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	segments := strings.Split(rawQuery, "&")
	kept := make([]string, 0, len(segments))
	for _, segment := range segments {
		key, _, _ := strings.Cut(segment, "=")
		name, err := url.QueryUnescape(key)
		if err != nil {
			// 解析不了的键名原样留着：本地校验已经拦过非法转义，这里只是兜底。
			kept = append(kept, segment)
			continue
		}
		if name == "timestamp" || name == "sign" {
			continue
		}
		kept = append(kept, segment)
	}
	return strings.Join(kept, "&")
}
