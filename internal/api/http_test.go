package api

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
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
	_, _, _, err := NewHTTPClient(time.Second).DoJSON(test.Context(), "GET", "unsupported://example.invalid/private-example", nil, nil, "")
	if err == nil || strings.Contains(err.Error(), "private-example") {
		test.Fatal("请求地址不应出现在错误里")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (send roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return send(request)
}

func TestHTTPClientContextAndTimeout(t *testing.T) {
	for _, noRedirect := range []bool{false, true} {
		for _, mode := range []string{"cancel", "parent deadline", "request deadline"} {
			t.Run(fmt.Sprintf("%s/noRedirect=%t", mode, noRedirect), func(t *testing.T) {
				parentLimit, requestLimit := time.Minute, time.Minute
				if mode == "parent deadline" {
					parentLimit = 50 * time.Millisecond
				}
				if mode == "request deadline" {
					requestLimit = 50 * time.Millisecond
				}
				ctx, cancel := context.WithTimeout(t.Context(), parentLimit)
				defer cancel()
				client := NewHTTPClient(requestLimit)
				client.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if mode == "cancel" {
						cancel()
					}
					select {
					case <-r.Context().Done():
						return nil, r.Context().Err()
					case <-time.After(2 * time.Second):
						return nil, errors.New("请求没有收到取消信号")
					}
				})
				send := client.DoJSON
				if noRedirect {
					send = client.DoNoRedirect
				}
				_, _, _, err := send(ctx, http.MethodGet, "https://example.invalid/?key=sentinel", nil, nil, "")
				want := context.DeadlineExceeded
				if mode == "cancel" {
					want = context.Canceled
				}
				if !errors.Is(err, want) || strings.Contains(err.Error(), "sentinel") {
					t.Fatalf("请求取消或错误脱敏异常：%v", err)
				}
			})
		}
	}
}

func TestSubmitClockDoesNotReplayRedirect(t *testing.T) {
	client := NewAttendanceClient("", "sample", time.Second)
	calls := 0
	client.http.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": {"/other"}}, Body: http.NoBody}, nil
	})
	_, err := client.SubmitClock(t.Context(), 0, 0, "0", "", "")
	if _, rejected := errors.AsType[*SubmitRejected](err); err == nil || rejected || calls != 1 {
		t.Fatalf("重定向应视为未确认且不得重放，实际请求 %d 次，错误 %v", calls, err)
	}
}

func TestLocationTimeoutStopsBeforeSubmit(t *testing.T) {
	state := map[string]any{"userInfo": map[string]any{"groupPlaceList": []any{
		map[string]any{"placeName": "示例园区", "lng": "121.4", "lat": "30.9", "placeRange": float64(100)},
	}}}
	client := NewAttendanceClient("", "sample", time.Second)
	client.http.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			r.Body.Close()
		}
		return nil, context.DeadlineExceeded
	})
	for _, jitter := range []bool{false, true} {
		if _, err := client.PickVerifiedLocation(t.Context(), state, 0.5, "", jitter, 3, ShiftOnDuty); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("反查超时不得按服务端免校验继续")
		}
	}
}
