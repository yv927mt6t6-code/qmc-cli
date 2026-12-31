package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

func boundJWT(phone, org string) string {
	payload := fmt.Sprintf(`{"exp":4102444800,"client_id":%q,"userName":%q,"companyId":%q}`, api.OAuthClientID, phone, org)
	return "header." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".signature"
}

// loadSelfLoginEnv 建一份带账号的临时 .env。
func loadSelfLoginEnv(t *testing.T) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	content := "QMC_PHONE=13800000000\nQMC_PASSWORD=example\nQMC_ORG_ID=org-1\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写测试 .env：%v", err)
	}
	cfg, err := config.LoadFrom(path)
	if err != nil {
		t.Fatalf("读测试 .env：%v", err)
	}
	return cfg
}

// 登录链端到端：假登录 → 假识别 → .env 落盘。
// 包内测试直接指临时 .env；真二进制隔离验证走隔离 HOME 脚本。
func TestLoginAndSyncContactsWritesOwnContactID(t *testing.T) {
	cfg := loadSelfLoginEnv(t)
	originalLogin := loginWithPassword
	loginWithPassword = func(context.Context, *config.Config, string, string) (string, string, error) {
		return "ticket", boundJWT("13800000000", "org-1"), nil
	}
	t.Cleanup(func() { loginWithPassword = originalLogin })
	originalOrg := fetchOrg
	fetchOrg = func(context.Context, *config.Config, string) (api.OrgInfo, error) {
		return api.OrgInfo{OrgID: "org-1", OrgName: "示例公司"}, nil
	}
	t.Cleanup(func() { fetchOrg = originalOrg })
	originalSync := contactsSync
	contactsSync = func(context.Context, *config.Config, string) (contacts.SyncResult, error) {
		return contacts.SyncResult{ContactCount: 2}, nil
	}
	t.Cleanup(func() { contactsSync = originalSync })
	originalSelf := selfRecognizer
	selfRecognizer = func(context.Context, *config.Config, string, *api.SealClient) (contacts.OrgSelfUser, error) {
		return contacts.OrgSelfUser{UserID: "9009", UserName: "张三"}, nil
	}
	t.Cleanup(func() { selfRecognizer = originalSelf })

	if _, _, _, err := loginAndSyncContacts(t.Context(), cfg, false); err != nil {
		t.Fatalf("登录链：%v", err)
	}
	if _, present := cfg.FileValue("QMC_OWN_CONTACT_ID"); present {
		t.Fatal("提前写盘")
	}
	if err := cfg.SaveLogin(boundJWT(cfg.Phone, cfg.OrgID), true); err != nil {
		t.Fatal(err)
	}
	value, _ := cfg.FileValue("QMC_OWN_CONTACT_ID")
	if value != "9009" {
		t.Fatalf("登录链该写回本人 id，实际 %q", value)
	}
	content, _ := os.ReadFile(cfg.EnvFile)
	if !strings.Contains(string(content), "QMC_OWN_CONTACT_ID=9009") {
		t.Fatalf(".env 里该有 QMC_OWN_CONTACT_ID=9009：%s", content)
	}
	info, statErr := os.Stat(cfg.EnvFile)
	if statErr != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf(".env 权限应为 600，实际 %v", statErr)
	}
}

// 已有不同值时登录链默认不覆盖：这是任务要求的默认保守行为。
func TestLoginAndSyncContactsKeepsDifferentOwnContactID(t *testing.T) {
	cfg := writeSelfEnv(t, "QMC_PHONE=13800000000\nQMC_PASSWORD=example\nQMC_ORG_ID=org-1\nQMC_OWN_CONTACT_ID=kept\n")
	originalLogin := loginWithPassword
	loginWithPassword = func(context.Context, *config.Config, string, string) (string, string, error) {
		return "ticket", boundJWT("13800000000", "org-1"), nil
	}
	t.Cleanup(func() { loginWithPassword = originalLogin })
	originalOrg := fetchOrg
	fetchOrg = func(context.Context, *config.Config, string) (api.OrgInfo, error) {
		return api.OrgInfo{OrgID: "org-1"}, nil
	}
	t.Cleanup(func() { fetchOrg = originalOrg })
	originalSync := contactsSync
	contactsSync = func(context.Context, *config.Config, string) (contacts.SyncResult, error) {
		return contacts.SyncResult{ContactCount: 1}, nil
	}
	t.Cleanup(func() { contactsSync = originalSync })
	originalSelf := selfRecognizer
	selfRecognizer = func(context.Context, *config.Config, string, *api.SealClient) (contacts.OrgSelfUser, error) {
		return contacts.OrgSelfUser{UserID: "9009"}, nil
	}
	t.Cleanup(func() { selfRecognizer = originalSelf })

	if _, _, _, err := loginAndSyncContacts(t.Context(), cfg, false); err != nil {
		t.Fatalf("登录链：%v", err)
	}
	if value, _ := cfg.FileValue("QMC_OWN_CONTACT_ID"); value != "kept" {
		t.Fatalf("已有不同值时默认不覆盖，实际 %q", value)
	}
}

// 识别失败不写不猜：登录仍成功，旧值保留。
func TestLoginAndSyncContactsKeepsSilentWhenSelfUnknown(t *testing.T) {
	cfg := writeSelfEnv(t, "QMC_PHONE=13800000000\nQMC_PASSWORD=example\nQMC_ORG_ID=org-1\nQMC_OWN_CONTACT_ID=kept\n")
	originalLogin := loginWithPassword
	loginWithPassword = func(context.Context, *config.Config, string, string) (string, string, error) {
		return "ticket", boundJWT("13800000000", "org-1"), nil
	}
	t.Cleanup(func() { loginWithPassword = originalLogin })
	originalOrg := fetchOrg
	fetchOrg = func(context.Context, *config.Config, string) (api.OrgInfo, error) {
		return api.OrgInfo{OrgID: "org-1"}, nil
	}
	t.Cleanup(func() { fetchOrg = originalOrg })
	originalSync := contactsSync
	contactsSync = func(context.Context, *config.Config, string) (contacts.SyncResult, error) {
		return contacts.SyncResult{ContactCount: 1}, nil
	}
	t.Cleanup(func() { contactsSync = originalSync })
	originalSelf := selfRecognizer
	selfRecognizer = func(context.Context, *config.Config, string, *api.SealClient) (contacts.OrgSelfUser, error) {
		return contacts.OrgSelfUser{}, ErrSelfUnknown
	}
	t.Cleanup(func() { selfRecognizer = originalSelf })

	ticket, token, _, err := loginAndSyncContacts(t.Context(), cfg, false)
	if err != nil || ticket == "" || token == "" {
		t.Fatalf("识别失败不该影响登录：%v", err)
	}
	if value, _ := cfg.FileValue("QMC_OWN_CONTACT_ID"); value != "kept" {
		t.Fatalf("识别失败该保持原值，实际 %q", value)
	}
	if _, err := os.Stat(cfg.EnvFile); err != nil {
		t.Fatalf("不该删配置：%v", err)
	}
	if !errors.Is(ErrSelfUnknown, ErrSelfUnknown) {
		t.Fatal("sentinel should be errors.Is-able")
	}
}
