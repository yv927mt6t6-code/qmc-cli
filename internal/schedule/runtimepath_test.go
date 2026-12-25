package schedule

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeCellar 造一个 Homebrew 版本目录布局：
//
//	<root>/Cellar/<formula>/<version>/bin/qmc
//	<root>/bin/qmc → 指向上面那个文件
//
// 返回版本目录里的 bin 路径与稳定链接路径。
func fakeCellar(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	versionBin := filepath.Join(root, "Cellar", "qmc", "1.5.1", "bin")
	if err := os.MkdirAll(versionBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versionBin, "qmc"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stableDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(stableDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stable := filepath.Join(stableDir, "qmc")
	if err := os.Symlink(filepath.Join(versionBin, "qmc"), stable); err != nil {
		t.Fatal(err)
	}
	return versionBin, stable
}

// 运行目录落在 Homebrew 版本目录里时，要改用稳定链接：
// 版本目录会被 brew upgrade 换掉，稳定链接不会。
// 链接不能展开成 Cellar 路径：plist 里要的就是 /<prefix>/bin/qmc 本身。
func TestResolveRuntimePathsUsesStableHomebrewLink(t *testing.T) {
	versionBin, stable := fakeCellar(t)
	paths := resolveRuntimePaths(versionBin)
	if paths.Binary != stable {
		t.Fatalf("该用稳定链接 %s，实际 %s", stable, paths.Binary)
	}
	if paths.WorkDir != filepath.Dir(stable) {
		t.Fatalf("工作目录该是 %s，实际 %s", filepath.Dir(stable), paths.WorkDir)
	}
}

// 稳定链接指向的版本目录虽然真实存在，但 plist 不能写那个版本路径：
// brew upgrade 换掉目录后任务就失效了，所以要原样保留 <prefix>/bin/qmc。
func TestResolveRuntimePathsKeepsStableLinkUnexpanded(t *testing.T) {
	versionBin, stable := fakeCellar(t)
	paths := resolveRuntimePaths(versionBin)
	if strings.Contains(paths.Binary, "Cellar") {
		t.Fatalf("plist 的二进制路径不该展开成 Cellar 路径：%s", paths.Binary)
	}
	if paths.Binary != stable {
		t.Fatalf("二进制路径该原样是稳定链接 %s，实际 %s", stable, paths.Binary)
	}
}

// 不是 Homebrew 布局时保持原行为：运行目录里的 qmc。
func TestResolveRuntimePathsKeepsPlainProjectDir(t *testing.T) {
	dir := t.TempDir()
	paths := resolveRuntimePaths(dir)
	if paths.Binary != runtimeBinary(dir) {
		t.Fatalf("普通目录该用运行目录里的二进制，实际 %s", paths.Binary)
	}
	if paths.WorkDir != dir {
		t.Fatalf("工作目录该是 %s，实际 %s", dir, paths.WorkDir)
	}
}

// 是版本目录但稳定链接不存在时，退回运行目录，不报错。
func TestResolveRuntimePathsFallsBackWithoutStableLink(t *testing.T) {
	root := t.TempDir()
	versionBin := filepath.Join(root, "Cellar", "qmc", "1.5.1", "bin")
	if err := os.MkdirAll(versionBin, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := resolveRuntimePaths(versionBin)
	if paths.Binary != runtimeBinary(versionBin) {
		t.Fatalf("没有稳定链接时该退回运行目录，实际 %s", paths.Binary)
	}
	if paths.WorkDir != versionBin {
		t.Fatalf("工作目录该是 %s，实际 %s", versionBin, paths.WorkDir)
	}
}

// 认出 Homebrew 版本目录；其它路径不算。
func TestHomebrewPrefixRecognizesCellarLayout(t *testing.T) {
	if got := homebrewPrefix("/opt/homebrew/Cellar/qmc/1.5.1/bin"); got != "/opt/homebrew" {
		t.Fatalf("homebrewPrefix = %q，应为 /opt/homebrew", got)
	}
	if got := homebrewPrefix("/opt/homebrew/bin"); got != "" {
		t.Fatalf("普通前缀不该被当成版本目录：%q", got)
	}
	// 少了版本号那几段就不算版本目录。
	if got := homebrewPrefix("/opt/homebrew/Cellar/qmc"); got != "" {
		t.Fatalf("不完整的 Cellar 路径不该被认出来：%q", got)
	}
	if !isCellarVersionPath("/opt/homebrew/Cellar/qmc/1.5.1/bin/qmc") {
		t.Fatal("版本目录里的二进制该被认出来")
	}
	if isCellarVersionPath("/opt/homebrew/bin/qmc") {
		t.Fatal("稳定链接不该被当成版本目录")
	}
}

// 稳定链接指向可执行文件才算数；指向不存在的目标不行。
func TestExecutableFileFollowsSymlink(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "qmc")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(binary, link); err != nil {
		t.Fatal(err)
	}
	if !executableFile(link) {
		t.Fatal("指向可执行文件的链接该算可执行")
	}
	if executableFile(filepath.Join(dir, "missing")) {
		t.Fatal("不存在的路径不该算可执行")
	}
}
