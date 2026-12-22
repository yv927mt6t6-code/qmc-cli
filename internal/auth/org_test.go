package auth

import (
	"errors"
	"os"
	"path/filepath"
	"qmc-attendance/internal/config"
	"strings"
	"testing"
)

// 登录之后要把组织 id 写进 .env：之后要用就从 .env 读，不用再连一次密信接口。
func TestRefreshOrgIDWritesEnv(t *testing.T) {
	if value, ok := os.LookupEnv("QMC_ORG_ID"); ok && value != "" {
		t.Skip("环境变量 QMC_ORG_ID 会盖住 .env 里的值，跳过")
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

	original := fetchOrgID
	defer func() { fetchOrgID = original }()
	fetchOrgID = func(cfg *config.Config, ticket string) (string, error) {
		if ticket != "ticket" {
			t.Errorf("该用登录拿到的票据，实际 %q", ticket)
		}
		return "1001", nil
	}

	orgID, err := RefreshOrgID(cfg, "ticket")
	if err != nil {
		t.Fatalf("刷新组织 id 失败: %v", err)
	}
	if orgID != "1001" {
		t.Errorf("组织 id 该是 1001，实际 %q", orgID)
	}
	if cfg.OrgID != "1001" {
		t.Errorf("配置里的组织 id 该同步成 1001，实际 %q", cfg.OrgID)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "QMC_ORG_ID=1001") {
		t.Errorf(".env 里该写上组织 id：\n%s", data)
	}
	// 重新读一遍，确认下次启动能从 .env 里读到。
	reloaded, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.OrgID != "1001" {
		t.Errorf("重新加载后该读到组织 id 1001，实际 %q", reloaded.OrgID)
	}
}

// 取不到组织 id 时不写 .env：组织 id 只影响展示，取不到不该动文件。
func TestRefreshOrgIDKeepsEnvWhenFetchFails(t *testing.T) {
	directory := t.TempDir()
	envFile := filepath.Join(directory, ".env")
	if err := os.WriteFile(envFile, []byte("QMC_PHONE=13800000000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatal(err)
	}

	restore := fetchOrgID
	defer func() { fetchOrgID = restore }()
	fetchOrgID = func(cfg *config.Config, ticket string) (string, error) {
		return "", errors.New("取组织信息失败")
	}

	if _, err := RefreshOrgID(cfg, "ticket"); err == nil {
		t.Fatal("取不到组织 id 时该报错")
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "QMC_ORG_ID") {
		t.Errorf("取不到组织 id 时不该往 .env 里写：\n%s", data)
	}
	if cfg.OrgID != "" {
		t.Errorf("取不到时配置里的组织 id 该保持为空，实际 %q", cfg.OrgID)
	}
}
