package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"qmc-attendance/internal/netguard"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain 把日志目录指到临时目录。
// 登录链里有 log 输出，不隔离的话跑一次测试就会往用户真实的日志目录里写东西。
// 顺带禁掉外网：单元测试不许访问真实服务器，
// 指向外网的请求会立刻失败（本地 httptest 服务器是回环地址，不受影响）。
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "qmc-auth-test")
	if err != nil {
		panic(err)
	}
	os.Setenv("QMC_LOG_DIR", dir)
	http.DefaultTransport = netguard.Deny(http.DefaultTransport)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// 一条凭据都没有时，登录链必须报「未登录」，
// 上层据此提示用户去跑 qmc login，而不是甩一串技术细节。
func TestLoginForTokenWithoutCredentialReportsNotLoggedIn(t *testing.T) {
	cfg := &config.Config{}
	_, err := LoginForToken(cfg)
	if err == nil {
		t.Fatal("没有任何凭据时登录应当失败")
	}
	if !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("应当报 ErrNotLoggedIn，实际 %v", err)
	}
}

// 只有手机号没有密码时，同样按「未登录」处理：
// 账号密码是唯一的登录路径，缺一环都不行。
func TestLoginForTokenWithoutPasswordReportsNotLoggedIn(t *testing.T) {
	cfg := &config.Config{Phone: "13800000000"}
	_, err := LoginForToken(cfg)
	if err == nil {
		t.Fatal("只有手机号没有密码时应当失败")
	}
	if !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("应当报 ErrNotLoggedIn，实际 %v", err)
	}
}

func TestHasTokenAndCredential(t *testing.T) {
	empty := &config.Config{}
	if HasToken(empty) {
		t.Error("空配置不该有 token")
	}
	if HasCredential(empty) {
		t.Error("空配置不该有登录凭据")
	}
	withToken := &config.Config{Token: "abc"}
	if !HasToken(withToken) {
		t.Error("配了 token 就该报告有 token")
	}
	if HasCredential(withToken) {
		t.Error("只有 token 不算可续期的登录凭据")
	}
	withPassword := &config.Config{Phone: "13800000000", Password: "secret"}
	if !HasCredential(withPassword) {
		t.Error("配了密码就该算有登录凭据")
	}
	if HasCredential(&config.Config{Password: "secret"}) {
		t.Error("只有密码没有手机号不算可续期的登录凭据")
	}
}

// 造一个只带 exp 的 JWT，够 TokenIsValid 判断有效期用。
func makeJWT(t *testing.T, exp int64) string {
	t.Helper()
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":` + strconv.FormatInt(exp, 10) + `}`))
	return "eyJhbGciOiJIUzI1NiJ9." + payload + ".c2ln"
}

// token 的四种状态：没有、不是 JWT、已过期、还有效。
func TestTokenIsValidStates(t *testing.T) {
	cfg := &config.Config{}

	if ok, reason := TokenIsValid(cfg, "", false); ok {
		t.Errorf("空 token 不该有效：%q", reason)
	} else if !strings.Contains(reason, "没有配置") {
		t.Errorf("空 token 的原因该说清楚：%q", reason)
	}

	if ok, reason := TokenIsValid(cfg, "not-a-jwt", false); ok {
		t.Errorf("不是 JWT 的 token 不该有效：%q", reason)
	} else if !strings.Contains(reason, "JWT") {
		t.Errorf("非 JWT 的原因该说清楚：%q", reason)
	}

	expired := makeJWT(t, time.Now().Add(-time.Hour).Unix())
	if ok, reason := TokenIsValid(cfg, expired, false); ok {
		t.Errorf("过期 token 不该有效：%q", reason)
	} else if !strings.Contains(reason, "已过期") {
		t.Errorf("过期的原因该说清楚：%q", reason)
	}

	valid := makeJWT(t, time.Now().Add(time.Hour).Unix())
	if ok, reason := TokenIsValid(cfg, valid, false); !ok {
		t.Errorf("没过期且没探测时该算有效：%q", reason)
	} else if !strings.Contains(reason, "未过期") {
		t.Errorf("有效的原因该说清楚：%q", reason)
	}
}

// 探测要真的打一次接口：通了才算有效，不通就说探测失败。
func TestTokenIsValidProbeUsesInterface(t *testing.T) {
	cfg := &config.Config{}
	token := makeJWT(t, time.Now().Add(time.Hour).Unix())

	original := probeToken
	defer func() { probeToken = original }()
	called := false
	probeToken = func(cfg *config.Config, token string) error {
		called = true
		return nil
	}
	ok, reason := TokenIsValid(cfg, token, true)
	if !ok {
		t.Fatalf("探测通过时该算有效：%q", reason)
	}
	if !called {
		t.Error("该真的探测一次")
	}
	if !strings.Contains(reason, "探测通过") {
		t.Errorf("该说明探测通过：%q", reason)
	}

	probeToken = func(cfg *config.Config, token string) error {
		return errors.New("HTTP 401")
	}
	ok, reason = TokenIsValid(cfg, token, true)
	if ok {
		t.Fatal("探测失败时不该算有效")
	}
	if !strings.Contains(reason, "接口探测失败") {
		t.Errorf("该说明探测失败：%q", reason)
	}
}

// exp 写成字符串也要认，接口有时候就这么发。
func TestJWTExpiryAcceptsStringExp(t *testing.T) {
	exp := time.Now().Add(time.Hour).Unix()
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":"` + strconv.FormatInt(exp, 10) + `"}`))
	token := "eyJhbGciOiJIUzI1NiJ9." + payload + ".c2ln"
	got, ok := JWTExpiry(token)
	if !ok {
		t.Fatal("字符串形式的 exp 也该解出来")
	}
	if got != exp {
		t.Errorf("exp 解出来是 %d，应为 %d", got, exp)
	}

	if _, ok := JWTExpiry("a.b"); ok {
		t.Error("payload 解不开时不该算出过期时间")
	}
}

// 服务端/网络临时故障的特征串才当「服务不可用」，
// token 无效这种业务错误不能算进去，否则会白等一轮。
func TestIsServiceOutage(t *testing.T) {
	for _, reason := range []string{
		"HTTP 503 Service Temporarily Unavailable",
		"connection refused",
		"connection reset by peer",
		"unexpected EOF",
		"Client.Timeout exceeded",
		"proxyconnect tcp: dial tcp: i/o timeout",
		"no such host",
		"network is unreachable",
		"Mismatched hr",
	} {
		if !isServiceOutage(reason) {
			t.Errorf("%q 该算服务不可用", reason)
		}
	}

	for _, reason := range []string{
		"token 已过期",
		"接口探测失败: 403 Forbidden",
		"换取考勤 token 失败: 用户名或密码错误",
		"",
	} {
		if isServiceOutage(reason) {
			t.Errorf("%q 不该算服务不可用", reason)
		}
	}
}

func TestLoginCancellationStopsBeforeSync(t *testing.T) {
	originalLogin, originalOrg, originalSync := loginWithPassword, fetchOrg, contactsSync
	t.Cleanup(func() { loginWithPassword, fetchOrg, contactsSync = originalLogin, originalOrg, originalSync })
	for _, stage := range []string{"before", "password", "organization", "contacts"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reached := ""
			visit := func(got context.Context, name string) {
				if got != ctx || got.Err() != nil {
					t.Fatalf("取消后继续执行或上下文丢失，阶段 %s", name)
				}
				reached = name
				if name == stage {
					cancel()
				}
			}
			loginWithPassword = func(got context.Context, cfg *config.Config, phone, password string) (string, string, error) {
				visit(got, "password")
				return "ticket", "example", nil
			}
			fetchOrg = func(got context.Context, cfg *config.Config, ticket string) (api.OrgInfo, error) {
				visit(got, "organization")
				return api.OrgInfo{OrgID: "example-org"}, nil
			}
			contactsSync = func(got context.Context, cfg *config.Config, ticket string) (contacts.SyncResult, error) {
				visit(got, "contacts")
				return contacts.SyncResult{}, got.Err()
			}
			visit(ctx, "before")
			token, err := LoginForTokenContext(ctx, &config.Config{Phone: "example", Password: "example"})
			if !errors.Is(err, context.Canceled) || token != "" || reached != stage {
				t.Fatalf("取消未生效，最后阶段 %s，错误 %v", reached, err)
			}
		})
	}
}

func TestRenewalPasswordFailurePreservesExistingToken(t *testing.T) {
	original := loginWithPassword
	t.Cleanup(func() { loginWithPassword = original })
	loginWithPassword = func(context.Context, *config.Config, string, string) (string, string, error) {
		return "", "", fmt.Errorf("示例失败: %w", ErrWrongPassword)
	}
	cfg := &config.Config{Phone: "example", Password: "example"}
	if token, err := EnsureToken(cfg, false); token != "" || !errors.Is(err, ErrWrongPassword) {
		t.Fatal("缺少旧凭据时应透传密码错误")
	}
	cfg.Token = "example-expired"
	if token, err := EnsureToken(cfg, false); token != cfg.Token || err != nil {
		t.Fatal("续期失败时旧凭据应保留")
	}
}

func TestTokenOnlyCannotRenewOrChangeAccount(t *testing.T) {
	old := loginWithPassword
	t.Cleanup(func() { loginWithPassword = old })
	loginWithPassword = func(context.Context, *config.Config, string, string) (string, string, error) {
		t.Fatal("没有手机号时不能续期")
		return "", "", nil
	}
	cfg := &config.Config{Token: "example-invalid-token"}
	before := cfg.AccountKey()
	if token, err := EnsureToken(cfg, false); err != nil || token != "example-invalid-token" || cfg.AccountKey() != before {
		t.Fatalf("纯 token 回退造成身份变化 %v", err)
	}
}
