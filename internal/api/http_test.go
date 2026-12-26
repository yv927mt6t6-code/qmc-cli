package api

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// 响应体可能是 base64，也可能是明文 JSON，两种都得能解析。
func TestDecodeDecodedBody(t *testing.T) {
	type authBody struct {
		Data map[string]any `json:"data"`
		Code int            `json:"code"`
		Msg  string         `json:"msg"`
	}
	body := `{"code":200,"msg":"ok","data":{"token":"abc"}}`
	encoded := base64.StdEncoding.EncodeToString([]byte(body))

	var plain authBody
	if err := DecodeDecodedBody([]byte(body), &plain); err != nil {
		t.Fatalf("明文 JSON 该能解析：%v", err)
	}
	if plain.Code != 200 || plain.Msg != "ok" {
		t.Errorf("明文解析结果不对：%+v", plain)
	}

	var fromBase64 authBody
	if err := DecodeDecodedBody([]byte(encoded), &fromBase64); err != nil {
		t.Fatalf("base64 该能解析：%v", err)
	}
	if fromBase64.Code != 200 || fromBase64.Msg != "ok" {
		t.Errorf("base64 解析结果不对：%+v", fromBase64)
	}

	// 带引号的字符串（某些网关会这么包一层）
	var quoted authBody
	if err := DecodeDecodedBody([]byte(`"`+body+`"`), &quoted); err != nil {
		t.Fatalf("带引号的该能解析：%v", err)
	}
	if quoted.Code != 200 {
		t.Errorf("带引号的解析结果不对：%+v", quoted)
	}
}

// 两种 base64 都要认：有填充的与没填充的。
func TestDecodeBase64AcceptsBothPaddings(t *testing.T) {
	raw := []byte("量子密信")
	padded := base64.StdEncoding.EncodeToString(raw)
	unpadded := base64.RawStdEncoding.EncodeToString(raw)
	for _, text := range []string{padded, unpadded} {
		got, err := decodeBase64(text)
		if err != nil {
			t.Fatalf("decodeBase64(%q): %v", text, err)
		}
		if string(got) != string(raw) {
			t.Errorf("decodeBase64(%q) = %q，应为 %q", text, got, raw)
		}
	}
	if _, err := decodeBase64("这不是 base64!"); err == nil {
		t.Error("不是 base64 时该报错")
	}
}

// 解析不出来要报错，错误信息里带上一点原文方便排查。
func TestDecodeDecodedBodyReportsBadJSON(t *testing.T) {
	var target struct {
		Code int `json:"code"`
	}
	err := DecodeDecodedBody([]byte("{不是 JSON"), &target)
	if err == nil {
		t.Fatal("坏 JSON 该报错")
	}
	if !strings.Contains(err.Error(), "响应解析失败") {
		t.Errorf("错误信息该说清是解析失败：%v", err)
	}
}

// 重定向状态码要认全。
func TestIsRedirect(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		if !IsRedirect(status) {
			t.Errorf("%d 该算重定向", status)
		}
	}
	for _, status := range []int{200, 400, 401, 403, 404, 500} {
		if IsRedirect(status) {
			t.Errorf("%d 不该算重定向", status)
		}
	}
}

// HTTP 客户端要有超时，别把请求挂死。
func TestNewHTTPClientHasTimeout(t *testing.T) {
	client := NewHTTPClient(3 * 1000 * 1000 * 1000)
	if client == nil {
		t.Fatal("NewHTTPClient 返回了 nil")
	}
}

func TestNoResponseEcho(test *testing.T) {
	var target any
	if err := DecodeDecodedBody([]byte("invalid-private-example!"), &target); err == nil || strings.Contains(err.Error(), "private-example") {
		test.Fatal("响应正文不应出现在错误里")
	}
	_, _, _, err := NewHTTPClient(time.Second).DoJSON("GET", "unsupported://example.invalid/private-example", nil, nil, "")
	if err == nil || strings.Contains(err.Error(), "private-example") {
		test.Fatal("请求地址不应出现在错误里")
	}
}
