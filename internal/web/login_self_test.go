package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

// 网页登录链的票据约定：loginForToken 返回 (CAS 票据, 考勤 token, 错误)，
// LoginSelfWriter 只认 CAS 票据。曾把 token 当票据传导致写回静默失败，
// 这里固定两种值，断言收到的第一个参数是票据本身。
func TestLoginSelfWriterReceivesCASTicket(t *testing.T) {
	server := NewServer(testConfig(t, testEnv), "test")
	const casTicket = "ST-123-example"
	var received string
	server.loginSelfWrite = func(_ context.Context, _ *config.Config, ticket string, _ bool) error {
		received = ticket
		return nil
	}
	server.loginForToken = func(context.Context, *config.Config) (string, string, error) {
		return casTicket, testToken, nil
	}
	postJSONToMux(t, server.Handler(), "/api/login", `{"user":"13800000000","password":"占位密码"}`)
	if received != casTicket {
		t.Fatalf("LoginSelfWriter 该收到 CAS 票据 %q，实际 %q", casTicket, received)
	}
}

// 同步失败不写回：网页路径与 CLI 同规，错误里带票据也无济于事。
func TestLoginSkipsSelfWriteWhenContactSyncFailed(t *testing.T) {
	server := NewServer(testConfig(t, testEnv), "test")
	var called bool
	server.loginSelfWrite = func(context.Context, *config.Config, string, bool) error {
		called = true
		return nil
	}
	server.loginForToken = func(context.Context, *config.Config) (string, string, error) {
		return "ST-123-example", testToken, contacts.LoginError{Err: errors.New("示例同步失败")}
	}
	_, body := postJSONToMux(t, server.Handler(), "/api/login", `{"user":"13800000000","password":"占位密码"}`)
	if called {
		t.Fatalf("同步失败不该写回：%s", body)
	}
	if !strings.Contains(body, "contactSynced\":false") {
		t.Fatalf("该报 contactSynced=false：%s", body)
	}
}

// 纯 token 不经登录链（识别本就需要登录手机号），多账号各写各的 .env。
func TestLoginSelfWriteScenarios(t *testing.T) {
	t.Run("write-failure-does-not-break-login", func(t *testing.T) {
		server := NewServer(testConfig(t, testEnv), "test")
		server.loginSelfWrite = func(context.Context, *config.Config, string, bool) error {
			return auth.ErrSelfUnknown
		}
		server.loginForToken = func(context.Context, *config.Config) (string, string, error) {
			return "ST-123-example", testToken, nil
		}
		code, body := postJSONToMux(t, server.Handler(), "/api/login", `{"user":"13800000000","password":"占位密码"}`)
		if code != http.StatusOK || !strings.Contains(body, "loggedIn\":true") {
			t.Fatalf("写回失败不该影响登录：%d %s", code, body)
		}
	})
}

// 纯 token 账号没有手机号：登录链在凭据校验处就拒绝，写回路径不该被触到。
func TestTokenOnlyLoginNeverWritesSelfID(t *testing.T) {
	server := NewServer(testConfig(t, "QMC_ATTENDANCE_TOKEN="+testToken+"\n"), "test")
	var called bool
	server.loginSelfWrite = func(context.Context, *config.Config, string, bool) error {
		called = true
		return nil
	}
	code, body := postJSONToMux(t, server.Handler(), "/api/login", `{"user":"13800000000","password":"占位密码"}`)
	if code != http.StatusUnauthorized {
		t.Fatalf("纯 token 账号仍需账号密码登录，应 401：%d %s", code, body)
	}
	if called {
		t.Fatal("纯 token 场景不该触发写回")
	}
}

// 多账号：A 账号登录写 A 的 .env，B 账号文件不受影响。
func TestLoginSelfWriteIsolatesAccounts(t *testing.T) {
	home := t.TempDir()
	dirA := filepath.Join(home, "a")
	dirB := filepath.Join(home, "b")
	for _, dir := range []string{dirA, dirB} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	envA := filepath.Join(dirA, ".env")
	envB := filepath.Join(dirB, ".env")
	content := "QMC_PHONE=%s\nQMC_PASSWORD=占位密码\n"
	if err := os.WriteFile(envA, []byte(fmt.Sprintf(content, "13800000000")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envB, []byte(fmt.Sprintf(content, "13900000000")), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgA, err := config.LoadFrom(envA)
	if err != nil {
		t.Fatal(err)
	}
	cfgB, err := config.LoadFrom(envB)
	if err != nil {
		t.Fatal(err)
	}
	serverA := NewServer(cfgA, "test")
	serverB := NewServer(cfgB, "test")
	for server, id := range map[*Server]string{serverA: "9001", serverB: "9002"} {
		server.loginSelfWrite = func(_ context.Context, candidate *config.Config, _ string, _ bool) error {
			return config.UpdateFile(candidate, map[string]string{"QMC_OWN_CONTACT_ID": id})
		}
		server.loginForToken = func(context.Context, *config.Config) (string, string, error) {
			return "ST-123-example", testToken, nil
		}
	}
	postJSONToMux(t, serverA.Handler(), "/api/login", `{"user":"13800000000","password":"占位密码"}`)
	postJSONToMux(t, serverB.Handler(), "/api/login", `{"user":"13900000000","password":"占位密码"}`)
	savedA, err := config.LoadFrom(envA)
	if err != nil {
		t.Fatal(err)
	}
	savedB, err := config.LoadFrom(envB)
	if err != nil {
		t.Fatal(err)
	}
	if value, _ := savedA.FileValue("QMC_OWN_CONTACT_ID"); value != "9001" {
		t.Fatalf("A 账号应写 9001，实际 %q", value)
	}
	if value, _ := savedB.FileValue("QMC_OWN_CONTACT_ID"); value != "9002" {
		t.Fatalf("B 账号应写 9002，实际 %q", value)
	}
}
