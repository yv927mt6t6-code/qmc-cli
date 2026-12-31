package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"qmc-attendance/internal/flow"
)

func TestLoginKeepsTokenWhenContactSyncFails(t *testing.T) {
	server := NewServer(testConfig(t, testEnv), "test")
	syncErr := errors.New("示例同步失败")
	server.loginForToken = func(context.Context, *config.Config) (string, string, error) {
		return "", "test-token", contacts.LoginError{Err: syncErr}
	}
	response := httptest.NewRecorder()
	body := strings.NewReader(`{"user":"13800000000","password":"占位密码"}`)
	request, err := http.NewRequest(http.MethodPost, "/api/login", body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("同步失败时登录该返回 200，实际 %d：%s", response.Code, response.Body.String())
	}
	var payload struct {
		LoggedIn         bool   `json:"loggedIn"`
		ContactSynced    bool   `json:"contactSynced"`
		ContactSyncError string `json:"contactSyncError"`
	}
	if err := json.Unmarshal([]byte(response.Body.String()), &payload); err != nil {
		t.Fatal(err)
	}
	saved, err := config.LoadFrom(server.cfg.Load().EnvFile)
	if err != nil || saved.Token != "test-token" || server.cfg.Load().Token != saved.Token || strings.Contains(response.Body.String(), "示例同步失败") || strings.Contains(response.Body.String(), "test-token") {
		t.Fatal("应保存新 token，不回显底层错误或 token")
	}
	if !payload.LoggedIn {
		t.Error("登录已成功，该报 loggedIn=true")
	}
	if payload.ContactSynced {
		t.Error("同步失败了，该报 contactSynced=false")
	}
	if payload.ContactSyncError == "" {
		t.Error("该带 contactSyncError")
	}
}

func TestLoginReportsWrongPassword(t *testing.T) {
	server := NewServer(testConfig(t, testEnv), "test")
	server.loginForToken = func(context.Context, *config.Config) (string, string, error) {
		return "", "", errors.New("密码不对")
	}
	response := httptest.NewRecorder()
	body := strings.NewReader(`{"user":"13800000000","password":"错误密码"}`)
	request, err := http.NewRequest(http.MethodPost, "/api/login", body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("密码错该返回 401，实际 %d：%s", response.Code, response.Body.String())
	}
}

func TestLoginFailurePreservesCredentials(test *testing.T) {
	server := NewServer(testConfig(test, testEnv), "test")
	old := server.cfg.Load().Password
	server.loginForToken = func(context.Context, *config.Config) (string, string, error) { return "", "", errors.New("示例") }
	postJSONToMux(test, server.Handler(), "/api/login", `{"user":"13800000000","password":"错误密码"}`)
	if server.cfg.Load().Password != old {
		test.Fatal("登录失败不应更改运行中凭据")
	}
}

func TestConcurrentConfigAccess(test *testing.T) {
	server := NewServer(testConfig(test, ""), "test")
	handler := server.Handler()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 10 {
			request, _ := http.NewRequest(http.MethodGet, "/api/configs", nil)
			handler.ServeHTTP(httptest.NewRecorder(), request)
		}
	}()
	for range 10 {
		code, _ := postJSONToMux(test, handler, "/api/configs", `{"items":[{"key":"QMC_PLACE_NAME","value":"示例园区"}]}`)
		if code != http.StatusOK {
			test.Error("保存失败")
		}
	}
	<-done
	if server.cfg.Load().PlaceName != "示例园区" {
		test.Error("应立即使用新考勤点")
	}
}

// 阻塞一次查询，等配置读写都完成后再放行，避免依赖机器的运行速度。
func TestConcurrentRequestsDoNotBlockEachOther(t *testing.T) {
	server := NewServer(testConfig(t, testEnv+"QMC_PLACE_NAME=示例旧园区\n"), "test")
	entered := make(chan struct{})
	release := make(chan struct{})
	server.stateFor = func(context.Context, *config.Config) (map[string]any, error) {
		close(entered)
		select {
		case <-release:
		case <-time.After(5 * time.Second):
			t.Error("查询期间配置读写被阻塞")
		}
		return map[string]any{}, nil
	}
	handler := server.Handler()
	list := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/list", nil))
	}()
	select {
	case <-entered:
	case <-done:
		t.Fatalf("查询提前结束，状态码 %d", list.Code)
	}

	code, _ := postJSONToMux(t, handler, "/api/configs", `{"items":[{"key":"QMC_PLACE_NAME","value":"示例新园区"}]}`)
	configs := httptest.NewRecorder()
	handler.ServeHTTP(configs, httptest.NewRequest(http.MethodGet, "/api/configs", nil))
	close(release)
	<-done
	if code != http.StatusOK || configs.Code != http.StatusOK || !strings.Contains(configs.Body.String(), "示例新园区") {
		t.Fatal("并发读写应立即读到新配置")
	}
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "示例旧园区") {
		t.Fatal("已开始的查询应使用同一份配置快照")
	}
}

func TestCheckinRefreshesConfigAndRejectsOverlap(t *testing.T) {
	cfg := testConfig(t, testEnv)
	server := NewServer(cfg, "test")
	if err := config.SaveValue(cfg, "QMC_PLACE_NAME", "示例新园区"); err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	server.stateFor = func(_ context.Context, snapshot *config.Config) (map[string]any, error) {
		if snapshot.PlaceName != "示例新园区" {
			t.Fatal("签到前应重新读取其他进程写入的配置")
		}
		// 竞争请求应在解析请求体前即被拒绝。
		if code, _ := postJSONToMux(t, handler, "/api/checkin", ""); code != http.StatusConflict {
			t.Fatalf("并发签到应返回 409，实际 %d", code)
		}
		return map[string]any{}, nil
	}
	server.client = func(*config.Config) flow.CheckinClient { return &fakeCheckinClient{} }
	code, _ := postJSONToMux(t, handler, "/api/checkin", `{"confirm":false}`)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("无考勤点的预检应返回 422，实际 %d", code)
	}
}

func TestRenewalReusesTokenForPendingRequests(t *testing.T) {
	server := NewServer(testConfig(t, strings.Replace(testEnv, testToken, expiredToken, 1)), "test")
	calls := 0
	server.loginForToken = func(context.Context, *config.Config) (string, string, error) {
		calls++
		return "", testToken, nil
	}
	previous := server.cfg.Load()
	for range 2 {
		got, valid, _ := server.ensureToken(t.Context(), previous)
		if !valid || got.Token != testToken || previous.Token != expiredToken || calls != 1 {
			t.Fatal("持有同一过期快照的请求应共享一次续期结果")
		}
	}
}

func TestFailedRenewalKeepsSnapshot(t *testing.T) {
	initial := strings.Replace(testEnv, testToken, expiredToken, 1) + "QMC_ORG_ID=example-org\n"
	server := NewServer(testConfig(t, initial), "test")
	server.loginForToken = func(_ context.Context, candidate *config.Config) (string, string, error) {
		candidate.OrgID = "other-org"
		candidate.Set("QMC_ORG_ID", candidate.OrgID)
		return "", "", errors.New("示例续期失败")
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/list", nil))
	got := server.cfg.Load()
	if response.Code != http.StatusBadGateway || got.OrgID != "example-org" || got.Get("QMC_ORG_ID") != "example-org" {
		t.Fatal("续期失败后，当前快照和原始键值应保持一致")
	}
}
