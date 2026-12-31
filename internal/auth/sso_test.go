package auth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

type ssoTransport func(*http.Request) (*http.Response, error)

func (send ssoTransport) RoundTrip(r *http.Request) (*http.Response, error) { return send(r) }

func TestAuthorizationFlow(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		calls   int
		code    string
		expired bool
	}{
		{"native", 1, "example", false},
		{"expired", 1, "", true},
		{"cancel", 1, "", false},
		{"direct", 2, "example+", false},
		{"missing csrf", 3, "", false},
		{"failed exchange", 4, "", true},
		{"missing code", 6, "", false},
		{"form", 6, "example+", false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			original := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = original })
			calls := 0
			// 所有响应在内存构造，任何意外路径都直接报错。
			http.DefaultTransport = ssoTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Body != nil {
					defer r.Body.Close()
				}
				status, body, location := 200, "", ""
				switch r.Method + " " + r.URL.Path {
				case "POST " + api.SealNativeAuthorizePath:
					switch tc.mode {
					case "cancel":
						cancel()
						return nil, r.Context().Err()
					case "native":
						body = `{"code":200,"data":{"code":"example"}}`
					case "expired":
						body = `{"code":403,"msg":"sentinel"}`
					default:
						status = 404
					}
				case "GET " + api.SealAuthorizePath:
					status, location = 302, api.SealBase+api.SealLoginPath
					if calls == 6 && tc.mode != "missing code" || tc.mode == "direct" {
						location = api.AttendanceRedirectURI + "?other=?code=wrong&code=example%2B&state=" + api.AttendanceState
					}
				case "GET " + api.SealLoginPath:
					if tc.mode != "missing csrf" {
						body = `<input id="appCsrfToken" value="sample"><input name="_csrf" value="second">`
					}
				case "POST " + api.SealExchangeCodePath:
					body = `{"code":200,"data":{"exchangeCode":"example"}}`
					if tc.mode == "failed exchange" {
						body = `{"code":401,"msg":"sentinel"}`
					}
				case "POST " + api.SealLoginPath:
					status, location = 302, api.SealBase+api.SealAuthorizePath+"?client_id="+api.AttendanceClientID+"&redirect_uri="+url.QueryEscape(api.AttendanceRedirectURI)
				default:
					return nil, errors.New("意外请求")
				}
				headers := http.Header{}
				if location != "" {
					headers.Set("Location", location)
				}
				return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			code, state, err := newSealLogin(&config.Config{ClientID: api.AttendanceClientID}, "example-ticket").obtainOAuthCode(ctx)
			if calls != tc.calls || code != tc.code || (err == nil) != (tc.code != "") || isTicketExpired(err) != tc.expired {
				t.Fatalf("请求次数 %d，授权结果或错误分类异常 %v", calls, err)
			}
			if tc.mode == "direct" && state != api.AttendanceState {
				t.Fatal("应使用跳转返回的 state")
			}
			if tc.mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("应保留取消原因")
			}
			if err != nil && strings.Contains(err.Error(), "sentinel") {
				t.Fatal("授权错误回显了服务端数据")
			}
		})
	}
}
