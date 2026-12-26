package config

import (
	"os"
	"path/filepath"
	"qmc-attendance/internal/taskid"
	"strings"
	"testing"
)

// 默认日志目录由 taskid 统一定义。
func TestDefaultLogDirFollowsTaskID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := defaultLogDir()
	if filepath.Base(dir) != taskid.LogDirName {
		t.Errorf("默认日志目录 %q 该叫 %q", dir, taskid.LogDirName)
	}
	if filepath.Dir(dir) != home {
		t.Errorf("默认日志目录该在用户主目录下：%q", dir)
	}
}

func TestSaveEnvKeepsCommentsAndDoesNotLeakProcessEnv(t *testing.T) {
	directory := t.TempDir()
	envFile := filepath.Join(directory, ".env")
	original := "# 顶部注释\n" +
		"QMC_PHONE=13800000000\n" +
		"\n" +
		"# 考勤点说明\n" +
		"QMC_PLACE_NAME=示例园区\n" +
		"MORNING_WINDOW_END=08:20\n"
	if err := os.WriteFile(envFile, []byte(original), 0o600); err != nil {
		t.Fatalf("写入测试 .env 失败: %v", err)
	}

	t.Setenv("PATH", "/usr/bin")
	t.Setenv("SOME_RANDOM_PROCESS_VAR", "should-not-be-written")

	cfg := &Config{
		EnvFile:    envFile,
		values:     map[string]string{},
		fileValues: map[string]string{},
	}
	loaded, err := LoadFrom(envFile)
	if err != nil {
		t.Fatalf("loadConfigFrom: %v", err)
	}
	cfg = loaded

	if err := SaveValue(cfg, "QMC_PLACE_NAME", "另一个园区"); err != nil {
		t.Fatalf("saveEnvValue: %v", err)
	}

	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("读取 .env 失败: %v", err)
	}
	content := string(data)
	for _, expected := range []string{
		"# 顶部注释",
		"# 考勤点说明",
		"QMC_PHONE=13800000000",
		"QMC_PLACE_NAME=另一个园区",
		"MORNING_WINDOW_END=08:20",
	} {
		if !strings.Contains(content, expected) {
			t.Fatalf("写回后缺少 %q:\n%s", expected, content)
		}
	}
	if strings.Contains(content, "SOME_RANDOM_PROCESS_VAR") || strings.Contains(content, "PATH=") {
		t.Fatalf("进程环境变量泄漏进了 .env:\n%s", content)
	}
	if strings.Contains(content, "QMC_PLACE_NAME=示例园区") {
		t.Fatalf("旧值没有被就地替换:\n%s", content)
	}

	info, err := os.Stat(envFile)
	if err != nil {
		t.Fatalf("stat 失败: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf(".env 权限应为 600，实际 %v", info.Mode().Perm())
	}
}

func TestConfigApplyRoundTrip(test *testing.T) {
	cfg, err := LoadFrom(filepath.Join(test.TempDir(), ".env"))
	if err != nil {
		test.Fatal(err)
	}
	if err := UpdateFile(cfg, map[string]string{"QMC_PASSWORD": "example$TOKEN", "QMC_PLACE_NAME": "示例园区"}); err != nil {
		test.Fatal(err)
	}
	saved, err := LoadFrom(cfg.EnvFile)
	if err != nil || saved.Password != "example$TOKEN" || cfg.PlaceName != "示例园区" {
		test.Fatal("写入后的文件与运行时配置应一致")
	}
	cfg.EnvFile = test.TempDir()
	if err := SaveValue(cfg, "QMC_PLACE_NAME", "其他园区"); err == nil || cfg.Get("QMC_PLACE_NAME") != "示例园区" {
		test.Fatal("写入失败时配置应回滚")
	}
}
