package cli

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"testing"
	"time"
)

func TestRunActionKeepsTokenWhenContactSyncFails(test *testing.T) {
	useStatusClock(test, time.Date(2026, 12, 21, 8, 20, 0, 0, time.UTC), true, "工作日")
	cfg, err := config.LoadFrom(filepath.Join(test.TempDir(), ".env"))
	if err != nil {
		test.Fatal(err)
	}
	originalLogin, originalQuery := loginForToken, queryStatus
	defer func() { loginForToken, queryStatus = originalLogin, originalQuery }()
	loginForToken = func(*config.Config) (string, string, error) {
		return "ticket", "new-token", contacts.LoginError{Err: errors.New("示例同步失败")}
	}
	queryStatus = func(_ *config.Config, token string) (map[string]any, error) {
		if token != "new-token" {
			test.Error("查询应使用新凭据")
		}
		return map[string]any{}, nil
	}
	code := 1
	output := captureStdout(test, func() { code = RunAction(cfg, "status", Options{JSONOut: true}) })
	saved, err := config.LoadFrom(cfg.EnvFile)
	if code != 0 || err != nil || saved.Token != "new-token" || !json.Valid([]byte(output)) {
		test.Error("续期后应保存凭据并只输出 JSON")
	}
}

func TestNotifyDryRunJSON(test *testing.T) {
	original := queryStatus
	defer func() { queryStatus = original }()
	queryStatus = func(*config.Config, string) (map[string]any, error) { return map[string]any{}, nil }
	output := captureStdout(test, func() {
		if runNotifyTest(&config.Config{}, Options{JSONOut: true, DryRun: true}, "") != 0 {
			test.Error("演练不应尝试发送")
		}
	})
	var result struct {
		Sent   bool
		DryRun bool `json:"dry_run"`
	}
	if json.Unmarshal([]byte(output), &result) != nil || !result.DryRun || result.Sent {
		test.Fatal("未返回演练状态")
	}
}
