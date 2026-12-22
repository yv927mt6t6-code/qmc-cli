package config

import (
	"os"
	"path/filepath"
	"testing"
)

// writeEnv 在目录下放一个 .env。
func writeEnv(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("QMC_PHONE=13800000000\n"), 0o600); err != nil {
		t.Fatalf("写入 %s/.env 失败: %v", dir, err)
	}
}

func TestResolveProjectDirPrefersCurrentDirectory(t *testing.T) {
	cwd := t.TempDir()
	exeDir := t.TempDir()
	writeEnv(t, cwd)
	writeEnv(t, exeDir)

	if got := resolveProjectDirIn(cwd, exeDir); got != cwd {
		t.Fatalf("当前目录有 .env 时应优先用当前目录，实际得到 %s", got)
	}
}

func TestResolveProjectDirFallsBackToExecutableDirectory(t *testing.T) {
	cwd := t.TempDir()
	exeDir := t.TempDir()
	writeEnv(t, exeDir)

	if got := resolveProjectDirIn(cwd, exeDir); got != exeDir {
		t.Fatalf("当前目录没有 .env 时应退回程序所在目录，实际得到 %s", got)
	}
}

func TestResolveProjectDirKeepsCurrentDirectoryWithoutEnvFile(t *testing.T) {
	cwd := t.TempDir()
	exeDir := t.TempDir()

	if got := resolveProjectDirIn(cwd, exeDir); got != cwd {
		t.Fatalf("两边都没有 .env 时应保留当前目录，实际得到 %s", got)
	}
}

func TestResolveProjectDirIgnoresDirectoryNamedEnv(t *testing.T) {
	cwd := t.TempDir()
	exeDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, ".env"), 0o700); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	writeEnv(t, exeDir)

	if got := resolveProjectDirIn(cwd, exeDir); got != exeDir {
		t.Fatalf(".env 是目录时不算配置文件，实际得到 %s", got)
	}
}

func TestResolveProjectDirIgnoresEmptyExecutableDir(t *testing.T) {
	cwd := t.TempDir()
	writeEnv(t, cwd)

	if got := resolveProjectDirIn(cwd, ""); got != cwd {
		t.Fatalf("拿不到程序路径时应保留当前目录，实际得到 %s", got)
	}
}
