package mcp

import (
	"errors"
	"strings"
	"testing"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

func TestLoginKeepsTokenWhenContactSyncFails(t *testing.T) {
	server := newTestServer(t, "")
	server.loginForToken = func(*config.Config) (string, error) {
		return "test-token", contacts.LoginError{Err: errors.New("示例同步失败")}
	}
	text, isError := server.callTool("qmc_login", map[string]any{
		"phone":    "13800000000",
		"password": "占位密码",
	})
	saved, err := config.LoadFrom(server.cfg.EnvFile)
	if err != nil || saved.Token != "test-token" || server.cfg.Token != saved.Token || strings.Contains(text, "示例同步失败") || strings.Contains(text, "test-token") {
		t.Fatal("应保存新 token，不回显底层错误或 token")
	}
	if isError {
		t.Fatalf("同步失败时登录已成功，不该标 isError：%s", text)
	}
	if !strings.Contains(text, "已登录") || !strings.Contains(text, "联系人同步失败") {
		t.Errorf("该说明登录成功但同步失败：%s", text)
	}
}

func TestReadOnlyRequiresExistingToken(test *testing.T) {
	server := newTestServer(test, "QMC_PHONE=13800000000\nQMC_PASSWORD=示例\n")
	server.readOnly = true
	server.stateFor = func(string) (map[string]any, error) { test.Fatal("无凭据不应查询"); return nil, nil }
	if _, _, err := server.todayState(); err == nil || !strings.Contains(err.Error(), "只读") {
		test.Fatal("只读模式应提示在外部登录")
	}
}
func TestInvalidCheckinArguments(test *testing.T) {
	server := newTestServer(test, "")
	for _, args := range []map[string]any{{"dry_run": "true"}, {"dryRun": true}, {"place": false}} {
		if message, failed := server.callTool("qmc_att_checkin", args); !failed || (!strings.Contains(message, "dry_run") && !strings.Contains(message, "place")) {
			test.Fatal("应在查询前拒绝错误参数")
		}
	}
}
