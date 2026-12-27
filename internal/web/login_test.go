package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

func TestLoginKeepsTokenWhenContactSyncFails(t *testing.T) {
	server := NewServer(testConfig(t, testEnv), "test")
	syncErr := errors.New("示例同步失败")
	server.loginForToken = func(*config.Config) (string, error) {
		return "test-token", contacts.LoginError{Err: syncErr}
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
	saved, err := config.LoadFrom(server.cfg.EnvFile)
	if err != nil || saved.Token != "test-token" || server.cfg.Token != saved.Token || strings.Contains(response.Body.String(), "示例同步失败") || strings.Contains(response.Body.String(), "test-token") {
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
	server.loginForToken = func(*config.Config) (string, error) {
		return "", errors.New("密码不对")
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
	old := server.cfg.Password
	server.loginForToken = func(*config.Config) (string, error) { return "", errors.New("示例") }
	postJSONToMux(test, server.Handler(), "/api/login", `{"user":"13800000000","password":"错误密码"}`)
	if server.cfg.Password != old {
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
	if server.cfg.PlaceName != "示例园区" {
		test.Error("应立即使用新考勤点")
	}
}
