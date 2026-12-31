package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"strings"
	"testing"
	"testing/synctest"
)

func oaJWT(client, phone string, expiry int64) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d,"client_id":%q,"userName":%q}`, expiry, client, phone)))
	return header + "." + payload + ".signature"
}

func tokenAtFixedTime(test *testing.T, cfg *config.Config) (string, error) {
	test.Helper()
	var token string
	var err error
	synctest.Test(test, func(inner *testing.T) {
		token, err = EnsureOAToken(inner.Context(), cfg)
	})
	return token, err
}

const validOAExpiry = 1000000000

// 配置里有还没过期的 OA token 时直接用它，不重新登录。
func TestEnsureOATokenUsesConfiguredToken(t *testing.T) {
	token := oaJWT(api.OAClientID, "13000000000", validOAExpiry)
	called := false
	previous := oaLoginWithPassword
	oaLoginWithPassword = func(context.Context, *config.Config, string, string) (string, error) {
		called = true
		return "登录换来的", nil
	}
	t.Cleanup(func() { oaLoginWithPassword = previous })

	cfg := &config.Config{OAToken: "Bearer " + token, Phone: "13000000000"}
	got, err := tokenAtFixedTime(t, cfg)
	if err != nil {
		t.Fatalf("EnsureOAToken: %v", err)
	}
	if got != token {
		t.Error("应使用当前账号配置里的 OA 凭据")
	}
	if called {
		t.Error("没过期就不该重新登录")
	}
}

// 过期的 token 要换新的。
func TestEnsureOATokenRenewsExpiredToken(t *testing.T) {
	previous := oaLoginWithPassword
	fresh := oaJWT(api.OAClientID, "13000000000", validOAExpiry)
	oaLoginWithPassword = func(context.Context, *config.Config, string, string) (string, error) {
		return fresh, nil
	}
	t.Cleanup(func() { oaLoginWithPassword = previous })

	cfg := &config.Config{OAToken: oaJWT(api.OAClientID, "13000000000", 1), Phone: "13000000000", Password: "example"}
	got, err := tokenAtFixedTime(t, cfg)
	if err != nil {
		t.Fatalf("EnsureOAToken: %v", err)
	}
	if got != fresh {
		t.Error("没有返回新凭据")
	}
}

// 一条凭据都没有时按「未登录」处理。
func TestEnsureOATokenWithoutCredentials(t *testing.T) {
	cfg := &config.Config{}
	_, err := EnsureOAToken(context.Background(), cfg)
	if !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("该报未登录，实际 %v", err)
	}
}

// 授权隔离：OA 查询不改考勤登录态，也不把 OA 凭据写进 .env。
func TestEnsureOATokenDoesNotTouchAttendanceStateOrEnvFile(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	original := "QMC_PHONE=13000000000\nQMC_PASSWORD=example-pass\nQMC_ATTENDANCE_TOKEN=" + boundJWT("13000000000", "") + "\n"
	if err := os.WriteFile(envFile, []byte(original), 0o600); err != nil {
		t.Fatalf("写 .env 失败: %v", err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	previous := oaLoginWithPassword
	fresh := oaJWT(api.OAClientID, "13000000000", validOAExpiry)
	oaLoginWithPassword = func(context.Context, *config.Config, string, string) (string, error) {
		return fresh, nil
	}
	t.Cleanup(func() { oaLoginWithPassword = previous })

	token, err := tokenAtFixedTime(t, cfg)
	if err != nil {
		t.Fatalf("EnsureOAToken: %v", err)
	}
	if token != fresh {
		t.Error("未使用独立的 OA 凭据")
	}
	if cfg.Token != boundJWT("13000000000", "") {
		t.Errorf("考勤 token 被改了：%q", cfg.Token)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("读 .env 失败: %v", err)
	}
	if string(data) != original {
		t.Errorf(".env 被改写了：%q", string(data))
	}
	if strings.Contains(string(data), fresh) {
		t.Error("OA 凭据不该被写进 .env")
	}
}

func TestOARejectsMismatchedIdentity(test *testing.T) {
	previous := oaLoginWithPassword
	test.Cleanup(func() { oaLoginWithPassword = previous })
	for _, wrong := range []string{
		oaJWT(api.OAuthClientID, "13000000000", validOAExpiry),
		oaJWT(api.OAClientID, "13000000001", validOAExpiry),
		oaJWT(api.OAClientID, "", validOAExpiry),
		oaJWT("", "13000000000", validOAExpiry),
		"private-test-secret",
	} {
		calls := 0
		oaLoginWithPassword = func(context.Context, *config.Config, string, string) (string, error) {
			calls++
			return wrong, nil
		}
		cfg := &config.Config{Phone: "13000000000", Password: "example", Token: boundJWT("13000000000", ""), OAToken: wrong}
		for _, expected := range []int{0, 1} {
			token, err := tokenAtFixedTime(test, cfg)
			if token != "" || err == nil || calls != expected || strings.Contains(err.Error(), wrong) || cfg.Token != boundJWT("13000000000", "") {
				test.Error("不得复用、重试或暴露错误账号或子应用的票据")
			}
			cfg.OAToken = ""
		}
	}
}

func TestOAOrganizationIdentity(test *testing.T) {
	cfg := &config.Config{Phone: "13000000000", OrgID: "1234567890123456789"}
	for _, scenario := range []struct {
		company string
		valid   bool
	}{
		{`"1234567890123456789"`, true}, {`1234567890123456789`, true},
		{`"1234567890123456788"`, false}, {`1234567890123456788`, false}, {`true`, false},
	} {
		payload := fmt.Sprintf(`{"exp":%d,"client_id":%q,"userName":%q,"companyId":%s}`, validOAExpiry, api.OAClientID, cfg.Phone, scenario.company)
		cfg.OAToken = "sample." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".signature"
		token, err := tokenAtFixedTime(test, cfg)
		if (err == nil) != scenario.valid || (token != "") != scenario.valid {
			test.Error("组织标识校验必须区分相邻的 19 位 ID 并拒绝非法类型")
		}
	}
}

func TestOACanceledBeforeLogin(test *testing.T) {
	before := http.DefaultTransport
	test.Cleanup(func() { http.DefaultTransport = before })
	http.DefaultTransport = ssoTransport(func(*http.Request) (*http.Response, error) {
		test.Error("已取消的命令不应发请求")
		return nil, errors.New("unexpected")
	})
	ctx, cancel := context.WithCancel(test.Context())
	cancel()
	if _, err := EnsureOAToken(ctx, &config.Config{Phone: "13000000000", Password: "example"}); !errors.Is(err, context.Canceled) {
		test.Error("应保留取消原因")
	}
}

func TestOASealRedirectPolicy(test *testing.T) {
	original := http.DefaultTransport
	test.Cleanup(func() { http.DefaultTransport = original })
	authorize := api.SealBase + api.SealAuthorizePath + "?" + url.Values{
		"client_id": {api.OASealClientID}, "redirect_uri": {api.OARedirectURI}, "state": {api.AttendanceState},
	}.Encode()
	for _, scene := range []struct {
		mode  string
		calls int
	}{
		{"nativeRedirect", 1}, {"unexpectedLogin", 2}, {"exchangeRedirect", 4}, {"unexpectedNext", 5},
		{"ambiguousNext", 5}, {"invalidCallback", 6}, {"ambiguousCallback", 6}, {"direct", 2}, {"ok", 6},
	} {
		calls := 0
		http.DefaultTransport = ssoTransport(func(request *http.Request) (*http.Response, error) {
			calls++
			if request.Body != nil {
				defer request.Body.Close()
			}
			status, body, location := 200, "", ""
			switch request.Method + " " + request.URL.Path {
			case "POST " + api.SealNativeAuthorizePath:
				status = http.StatusNotFound
				if scene.mode == "nativeRedirect" {
					status, location = 307, "/unexpected"
				}
			case "GET " + api.SealAuthorizePath:
				if request.URL.Query().Get("client_id") != api.OASealClientID || request.URL.Query().Get("redirect_uri") != api.OARedirectURI {
					test.Error("授权时使用了错误的子应用")
				}
				status, location = 302, api.SealBase+api.SealLoginPath
				if scene.mode == "unexpectedLogin" {
					location = "https://example.invalid/login"
				}
				if scene.mode == "direct" {
					location = api.OARedirectURI + "?code=example&state=" + api.AttendanceState
				}
				if calls == 6 {
					location = api.OARedirectURI + "?code=example&state=" + api.AttendanceState
					if scene.mode == "invalidCallback" {
						location = api.AttendanceRedirectURI + "?code=private-test-secret"
					} else if scene.mode == "ambiguousCallback" {
						location += "&code=second"
					}
				}
			case "GET " + api.SealLoginPath:
				body = `<input id="appCsrfToken" value="sample"><input name="_csrf" value="second">`
			case "POST " + api.SealExchangeCodePath:
				body = `{"code":200,"data":{"exchangeCode":"example"}}`
				if scene.mode == "exchangeRedirect" {
					status, location = 308, "/unexpected"
				}
			case "POST " + api.SealLoginPath:
				status, location = 302, authorize
				if scene.mode == "unexpectedNext" {
					location = api.SealBase + "/unexpected"
				} else if scene.mode == "ambiguousNext" {
					location += "&client_id=wrong"
				}
			default:
				test.Error("授权访问了非预期地址")
				return nil, errors.New("unexpected")
			}
			headers := http.Header{}
			if location != "" {
				headers.Set("Location", location)
			}
			return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		code, _, err := oaAuthorizeCode(test.Context(), &config.Config{}, "example-ticket")
		success := scene.mode == "ok" || scene.mode == "direct"
		if calls != scene.calls || (err == nil) != success || (code == "example") != success {
			test.Errorf("%s：授权跳转不符合预期，调用 %d 次", scene.mode, calls)
		}
	}
}
