package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"time"
)

// 单个响应预算包含密文的 base64 开销。全量通讯录也共用这个上限。
const maxResponseBytes = 32 << 20

var ErrResponseTooLarge = errors.New("响应超过 32 MiB 上限")

type requestFailure struct{ cause error }

func (failure requestFailure) Error() string {
	if errors.Is(failure.cause, context.Canceled) {
		return "请求已取消"
	}
	if errors.Is(failure.cause, context.DeadlineExceeded) {
		return "请求超时"
	}
	return "网络请求失败"
}

func (failure requestFailure) Unwrap() error { return failure.cause }

// apiError 表示服务端返回的业务错误。
type apiError struct {
	message string
}

func (e *apiError) Error() string { return e.message }

func newAPIError(message string) error {
	return &apiError{message: message}
}

// HTTPClient 带超时与 cookie jar 的 HTTP 客户端。
type HTTPClient struct {
	client  *http.Client
	timeout time.Duration
}

func NewHTTPClient(timeout time.Duration) *HTTPClient {
	jar, err := cookiejar.New(nil)
	if err != nil {
		jar = nil
	}
	return &HTTPClient{
		client:  &http.Client{Jar: jar, Timeout: timeout},
		timeout: timeout,
	}
}

func NewNoRedirectHTTPClient(timeout time.Duration) *HTTPClient {
	client := NewHTTPClient(timeout)
	client.client.CheckRedirect = stopRedirect
	return client
}

func stopRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// DoJSON 发起一次请求，body 与 payload 二选一，body 优先。
func (h *HTTPClient) DoJSON(ctx context.Context, method, endpoint string, headers map[string]string, payload any, body string) (int, http.Header, []byte, error) {
	return h.do(ctx, h.client, method, endpoint, headers, payload, body)
}

// DoNoRedirect 发起一次不跟随重定向的请求，用于读取 Location 里的授权码。
func (h *HTTPClient) DoNoRedirect(ctx context.Context, method, endpoint string, headers map[string]string, payload any, body string) (int, http.Header, []byte, error) {
	// 复制一份 client 再改 CheckRedirect，避免动到共享实例上的字段。
	client := *h.client
	client.CheckRedirect = stopRedirect
	return h.do(ctx, &client, method, endpoint, headers, payload, body)
}

func (h *HTTPClient) do(ctx context.Context, client *http.Client, method, endpoint string, headers map[string]string, payload any, body string) (int, http.Header, []byte, error) {
	if err := ctx.Err(); err != nil {
		return 0, nil, nil, err
	}
	var reader io.Reader
	switch {
	case body != "":
		reader = strings.NewReader(body)
	case payload != nil:
		encoded, err := CompactJSON(payload)
		if err != nil {
			return 0, nil, nil, fmt.Errorf("序列化请求体失败: %w", err)
		}
		reader = strings.NewReader(encoded)
	}

	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("构造请求失败")
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	if request.Header.Get("Content-Type") == "" && payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := client.Do(request)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("请求失败: %w", requestFailure{err})
	}
	defer response.Body.Close()

	if response.ContentLength > maxResponseBytes {
		return response.StatusCode, response.Header, nil, ErrResponseTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if len(data) > maxResponseBytes {
		return response.StatusCode, response.Header, nil, ErrResponseTooLarge
	}
	if err != nil {
		return response.StatusCode, response.Header, nil, fmt.Errorf("读取响应失败: %w", requestFailure{err})
	}
	return response.StatusCode, response.Header, data, nil
}

// DecodeDecodedBody 解析「可能是 base64，也可能是明文 JSON」的响应体。
func DecodeDecodedBody(data []byte, target any) error {
	text := strings.Trim(strings.TrimSpace(string(data)), `"`)
	if raw, err := decodeBase64(text); err == nil {
		if err := json.Unmarshal(raw, target); err == nil {
			return nil
		}
	}
	if err := json.Unmarshal([]byte(text), target); err != nil {
		return fmt.Errorf("响应解析失败")
	}
	return nil
}

// decodeBase64 兼容有填充与无填充两种 base64。
func decodeBase64(text string) ([]byte, error) {
	trimmed := strings.TrimSpace(text)
	// 有填充时长度是 4 的倍数，没有填充时不是。按长度选解码器，
	// 免得两种编码都能解出东西、解出来的还不一样。
	if len(trimmed)%4 == 0 {
		return base64.StdEncoding.DecodeString(trimmed)
	}
	return base64.RawStdEncoding.DecodeString(trimmed)
}

// PreviewText 把文本截断成适合放进错误信息的短片段。
// 按字符截，不按字节：按字节截会把中文劈成半个，错误信息里就是一串乱码。
func PreviewText(text string, limit int) string {
	trimmed := strings.TrimSpace(text)
	runes := []rune(trimmed)
	if len(runes) > limit {
		return string(runes[:limit])
	}
	return trimmed
}

// IsRedirect 判断状态码是不是重定向。
func IsRedirect(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	default:
		return false
	}
}
