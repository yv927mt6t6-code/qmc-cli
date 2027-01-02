package cli

import (
	"os"
	"path/filepath"
	"qmc-attendance/internal/config"
	"strings"
	"testing"
)

// 清单里有、.env 里没有的键，值要留空。
func TestShowConfigsLeavesMissingValuesBlank(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(envFile, []byte("QMC_PLACE_NAME=示例园区\n"), 0o600); err != nil {
		t.Fatalf("写入测试 .env 失败: %v", err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("loadConfigFrom: %v", err)
	}
	output := captureStdout(t, func() { showConfigs(cfg, Options{}) })
	if !strings.Contains(output, "示例园区") {
		t.Errorf("该显示 .env 里的值：%q", output)
	}
	// 默认值要显示出来，.env 里没写的项也一样。
	if !strings.Contains(output, "默认 08:05") {
		t.Errorf("该显示程序内置的默认值：%q", output)
	}
	// 没写的项要出现，但值留空（不能拿默认值糊上去）。
	for _, key := range []string{"QMC_PASSWORD", "MORNING_WINDOW_START"} {
		if !strings.Contains(output, key) {
			t.Errorf("清单里的 %s 该出现在列表里：%q", key, output)
		}
	}
	// 值那一列得是空的，默认值另列一栏。
	for _, line := range strings.Split(output, "\n") {
		if !strings.Contains(line, "MORNING_WINDOW_START") {
			continue
		}
		tail := strings.TrimPrefix(strings.TrimLeft(line, " "), "MORNING_WINDOW_START（上班卡随机窗口起点）")
		value := strings.TrimSuffix(tail, "默认 08:05")
		if strings.TrimSpace(value) != "" {
			t.Errorf("没写的项值该留空：%q", line)
		}
	}
}

// 敏感项默认打码，开 --show-secrets 才给看明文。
func TestShowConfigsMasksSecrets(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(envFile, []byte("QMC_PASSWORD=secret-value\n"), 0o600); err != nil {
		t.Fatalf("写入测试 .env 失败: %v", err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("loadConfigFrom: %v", err)
	}
	output := captureStdout(t, func() { showConfigs(cfg, Options{}) })
	if strings.Contains(output, "secret-value") {
		t.Errorf("密码不该明文出现：%q", output)
	}
	plain := captureStdout(t, func() { showConfigs(cfg, Options{ShowSecrets: true}) })
	if !strings.Contains(plain, "secret-value") {
		t.Errorf("--show-secrets 该显示明文：%q", plain)
	}
}

// --set 要把值写回 .env，并且保留原有注释与顺序。
func TestSetConfigsWritesEnv(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	original := "# 顶部注释\nQMC_PHONE=13800000000\nQMC_PLACE_NAME=示例园区\n"
	if err := os.WriteFile(envFile, []byte(original), 0o600); err != nil {
		t.Fatalf("写入测试 .env 失败: %v", err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("loadConfigFrom: %v", err)
	}
	captureStdout(t, func() {
		if code := setConfigs(cfg, []string{"QMC_PLACE_NAME=另一处园区"}); code != 0 {
			t.Errorf("setConfigs 该成功，实际 %d", code)
		}
	})
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("读取 .env 失败: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "QMC_PLACE_NAME=另一处园区") {
		t.Errorf("新值该写进 .env：%q", content)
	}
	if !strings.Contains(content, "# 顶部注释") {
		t.Errorf("注释该保留：%q", content)
	}
}

// 未登记的键不让写，文件也不能被动过。
func TestSetConfigsRejectsUnknownKey(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	original := "QMC_PHONE=13800000000\n"
	if err := os.WriteFile(envFile, []byte(original), 0o600); err != nil {
		t.Fatalf("写入测试 .env 失败: %v", err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("loadConfigFrom: %v", err)
	}
	captureStdout(t, func() {
		if code := setConfigs(cfg, []string{"QMC_NOT_A_KEY=1"}); code != 2 {
			t.Errorf("未知配置项该返回 2，实际 %d", code)
		}
	})
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("读取 .env 失败: %v", err)
	}
	if string(data) != original {
		t.Errorf("被拒的写入不该改文件：%q", string(data))
	}
}

// 值不合法时整批都不写。
func TestSetConfigsRejectsBadValue(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	original := "QMC_PLACE_NAME=示例园区\n"
	if err := os.WriteFile(envFile, []byte(original), 0o600); err != nil {
		t.Fatalf("写入测试 .env 失败: %v", err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("loadConfigFrom: %v", err)
	}
	captureStdout(t, func() {
		if code := setConfigs(cfg, []string{"QMC_PLACE_NAME=新园区", "MORNING_WINDOW_END=99:99"}); code != 2 {
			t.Errorf("值不合法该返回 2，实际 %d", code)
		}
	})
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("读取 .env 失败: %v", err)
	}
	if string(data) != original {
		t.Errorf("有一项不合法时不该写任何东西：%q", string(data))
	}
}

func TestSetConfigsRejectsMalformedItem(t *testing.T) {
	tmpDir := t.TempDir()
	envFile := filepath.Join(tmpDir, ".env")
	const original = "QMC_PHONE=13800000000\n"
	if err := os.WriteFile(envFile, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatal(err)
	}

	captureStdout(t, func() {
		if code := setConfigs(cfg, []string{"QMC_PHONE"}); code != 2 {
			t.Errorf("缺少等号该返回 2，实际 %d", code)
		}
	})
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatalf("setConfigs() changed .env from %q to %q", original, string(data))
	}
}

// .env 里写了但不在清单里的键，要单独列出来（多半是历史残留）。
func TestExtraKeysFindsUnregisteredKeys(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(envFile, []byte("QMC_PHONE=13800000000\nQMC_TICKET=old\n"), 0o600); err != nil {
		t.Fatalf("写入测试 .env 失败: %v", err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("loadConfigFrom: %v", err)
	}
	extra := extraKeys(cfg)
	if len(extra) != 1 || extra[0] != "QMC_TICKET" {
		t.Errorf("该只挑出 QMC_TICKET，实际 %v", extra)
	}
}
