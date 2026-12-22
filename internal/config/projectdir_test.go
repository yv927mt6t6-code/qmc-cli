package config

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeHome 把用户主目录指到临时目录，这样测固定位置不会碰到真实的 ~/.config/qmc。
// HOME 与 USERPROFILE 都得设：macOS / Linux 看 HOME，Windows 看 USERPROFILE。
func fakeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

// .env 的位置是固定的：用户主目录下的 .config/qmc/.env。
func TestDefaultEnvFileIsFixedUnderHome(t *testing.T) {
	home := fakeHome(t)

	want := filepath.Join(home, ".config", "qmc", ".env")
	if got := defaultEnvFile(); got != want {
		t.Fatalf("配置文件应固定在 %s，实际得到 %s", want, got)
	}
}

// 固定位置意味着在哪个目录敲 qmc 都一样：当前目录里有 .env 也不该被优先。
func TestResolvePathsIgnoresCurrentDirectory(t *testing.T) {
	home := fakeHome(t)
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, ".env"), []byte("QMC_PHONE=13800000000\n"), 0o600); err != nil {
		t.Fatalf("写入 .env 失败: %v", err)
	}
	previous, err := os.Getwd()
	if err != nil {
		t.Fatalf("取当前目录失败: %v", err)
	}
	if err := os.Chdir(cwd); err != nil {
		t.Fatalf("切换目录失败: %v", err)
	}
	t.Cleanup(func() { os.Chdir(previous) })

	_, envFile := resolvePaths()
	want := filepath.Join(home, ".config", "qmc", ".env")
	if envFile != want {
		t.Fatalf("当前目录有 .env 时也该用固定位置 %s，实际得到 %s", want, envFile)
	}
}

// 运行目录是程序所在目录：定时任务从那儿执行，得是真正在跑的那份二进制。
func TestResolvePathsKeepsExecutableDirAsProjectDir(t *testing.T) {
	fakeHome(t)

	projectDir, _ := resolvePaths()
	if projectDir != resolveProjectDir() {
		t.Fatalf("运行目录应是程序所在目录 %s，实际得到 %s", resolveProjectDir(), projectDir)
	}
}

// 显式指定 QMC_PROJECT_DIR 时，运行目录与 .env 都听它的。
func TestProjectDirOverrideWins(t *testing.T) {
	fakeHome(t)
	override := t.TempDir()
	t.Setenv("QMC_PROJECT_DIR", override)

	projectDir, envFile := resolvePaths()
	if projectDir != override {
		t.Fatalf("运行目录应是 %s，实际得到 %s", override, projectDir)
	}
	want := filepath.Join(override, ".env")
	if envFile != want {
		t.Fatalf("配置文件应是 %s，实际得到 %s", want, envFile)
	}
}

// QMC_ENV_FILE 直接点名文件时，运行目录不受影响。
func TestEnvFileOverrideWins(t *testing.T) {
	fakeHome(t)
	dir := t.TempDir()
	envFile := filepath.Join(dir, "custom.env")
	if err := os.WriteFile(envFile, []byte("QMC_PHONE=13800000000\n"), 0o600); err != nil {
		t.Fatalf("写入 .env 失败: %v", err)
	}
	t.Setenv("QMC_ENV_FILE", envFile)

	projectDir, got := resolvePaths()
	if got != envFile {
		t.Fatalf("配置文件应是 %s，实际得到 %s", envFile, got)
	}
	if projectDir != resolveProjectDir() {
		t.Fatalf("运行目录不该被配置文件带偏，实际得到 %s", projectDir)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("读取配置失败: %v", err)
	}
	if cfg.Phone != "13800000000" {
		t.Fatalf("应读到指定的文件内容，实际手机号 %q", cfg.Phone)
	}
}
