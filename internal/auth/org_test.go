package auth

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"strings"
	"testing"
)

// 登录之后要把组织 id 与组织名写进 .env：之后要用就从 .env 读，不用再连一次密信接口。
func TestRefreshOrgInfoWritesEnv(t *testing.T) {
	for _, key := range []string{"QMC_ORG_ID", "QMC_ORG_NAME"} {
		if value, ok := os.LookupEnv(key); ok && value != "" {
			t.Skipf("环境变量 %s 会盖住 .env 里的值，跳过", key)
		}
	}
	directory := t.TempDir()
	envFile := filepath.Join(directory, ".env")
	if err := os.WriteFile(envFile, []byte("QMC_PHONE=13800000000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatal(err)
	}

	original := fetchOrg
	defer func() { fetchOrg = original }()
	fetchOrg = func(ctx context.Context, cfg *config.Config, ticket string) (api.OrgInfo, error) {
		if ticket != "ticket" {
			t.Errorf("该用登录拿到的票据，实际 %q", ticket)
		}
		return api.OrgInfo{OrgID: "1001", OrgName: "示例科技", MainOrg: true}, nil
	}

	org, err := RefreshOrgInfo(cfg, "ticket")
	if err != nil {
		t.Fatalf("刷新组织信息失败: %v", err)
	}
	if org.OrgID != "1001" || org.OrgName != "示例科技" {
		t.Errorf("组织信息不对，实际 %+v", org)
	}
	if cfg.OrgID != "1001" {
		t.Errorf("配置里的组织 id 该同步成 1001，实际 %q", cfg.OrgID)
	}
	if cfg.OrgName != "示例科技" {
		t.Errorf("配置里的组织名该同步成 示例科技，实际 %q", cfg.OrgName)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "QMC_ORG_ID=1001") {
		t.Errorf(".env 里该写上组织 id：\n%s", data)
	}
	if !strings.Contains(string(data), "QMC_ORG_NAME=示例科技") {
		t.Errorf(".env 里该写上组织名：\n%s", data)
	}
	// 重新读一遍，确认下次启动能从 .env 里读到。
	reloaded, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.OrgID != "1001" {
		t.Errorf("重新加载后该读到组织 id 1001，实际 %q", reloaded.OrgID)
	}
	if reloaded.OrgName != "示例科技" {
		t.Errorf("重新加载后该读到组织名 示例科技，实际 %q", reloaded.OrgName)
	}
}

// 取不到组织信息时不写 .env：组织信息只影响展示，取不到不该动文件。
func TestRefreshOrgInfoKeepsEnvWhenFetchFails(t *testing.T) {
	directory := t.TempDir()
	envFile := filepath.Join(directory, ".env")
	if err := os.WriteFile(envFile, []byte("QMC_PHONE=13800000000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatal(err)
	}

	restore := fetchOrg
	defer func() { fetchOrg = restore }()
	fetchOrg = func(ctx context.Context, cfg *config.Config, ticket string) (api.OrgInfo, error) {
		return api.OrgInfo{}, errors.New("取组织信息失败")
	}

	if _, err := RefreshOrgInfo(cfg, "ticket"); err == nil {
		t.Fatal("取不到组织信息时该报错")
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "QMC_ORG_ID") {
		t.Errorf("取不到组织 id 时不该往 .env 里写：\n%s", data)
	}
	if strings.Contains(string(data), "QMC_ORG_NAME") {
		t.Errorf("取不到组织名时不该往 .env 里写：\n%s", data)
	}
	if cfg.OrgID != "" {
		t.Errorf("取不到时配置里的组织 id 该保持为空，实际 %q", cfg.OrgID)
	}
	if cfg.OrgName != "" {
		t.Errorf("取不到时配置里的组织名该保持为空，实际 %q", cfg.OrgName)
	}
}
