package schedule

import (
	"howett.net/plist"
	"os"
	"path/filepath"
	"qmc-attendance/internal/clock"
	"strings"
	"testing"
)

// launchd 的 plist 写出再读回，触发时刻要一模一样。
func TestLaunchdPlistRoundTrip(t *testing.T) {
	dir := t.TempDir()
	triggers := []clock.Clock{{Hour: 8, Minute: 15}, {Hour: 19, Minute: 20}}
	blob, err := buildLaunchdPlist(dir, dir, triggers)
	if err != nil {
		t.Fatalf("buildLaunchdPlist: %v", err)
	}
	got := parseLaunchdTriggers([]byte(blob))
	if len(got) != 2 {
		t.Fatalf("触发时刻应有 2 项，实际 %d", len(got))
	}
	if got[0] != triggers[0] || got[1] != triggers[1] {
		t.Fatalf("触发时刻读回来对不上：%v", got)
	}
}

// 定时任务必须跑运行目录里的 qmc：
// 不能是当前进程的路径（go run 的临时文件）或源码目录。
func TestLaunchdPlistPointsAtProjectBinary(t *testing.T) {
	dir := t.TempDir()
	blob, err := buildLaunchdPlist(dir, dir, []clock.Clock{{Hour: 8, Minute: 15}})
	if err != nil {
		t.Fatalf("buildLaunchdPlist: %v", err)
	}
	want := filepath.Join(dir, "qmc")
	if !strings.Contains(blob, "<string>"+want+"</string>") {
		t.Fatalf("plist 里没有指向 %s 的二进制:\n%s", want, blob)
	}
	if !strings.Contains(blob, "<string>auto</string>") {
		t.Fatalf("plist 里没有 auto 子命令:\n%s", blob)
	}
	if strings.Contains(blob, "go-build") {
		t.Fatalf("plist 里出现了 go run 的临时路径:\n%s", blob)
	}
	if !strings.Contains(blob, "<string>"+taskLabel+"</string>") {
		t.Fatalf("plist 的 Label 不是 %s:\n%s", taskLabel, blob)
	}
}

// 日志要落到 logDir 下的 launchd.out.log / launchd.err.log。
func TestLaunchdPlistWritesLogsToLogDir(t *testing.T) {
	project := t.TempDir()
	logDir := t.TempDir()
	blob, err := buildLaunchdPlist(project, logDir, []clock.Clock{{Hour: 8, Minute: 15}})
	if err != nil {
		t.Fatalf("buildLaunchdPlist: %v", err)
	}
	if !strings.Contains(blob, filepath.Join(logDir, "launchd.out.log")) {
		t.Fatalf("plist 里没有标准输出日志路径:\n%s", blob)
	}
	if !strings.Contains(blob, filepath.Join(logDir, "launchd.err.log")) {
		t.Fatalf("plist 里没有标准错误日志路径:\n%s", blob)
	}
	if !strings.Contains(blob, "<string>"+project+"</string>") {
		t.Fatalf("plist 里没有工作目录:\n%s", blob)
	}
}

// plist 坏了就读不出时刻，不能返回一堆零值。
func TestParseLaunchdTriggersRejectsGarbage(t *testing.T) {
	if got := parseLaunchdTriggers([]byte("not a plist at all")); len(got) != 0 {
		t.Fatalf("坏内容不该解析出触发时刻，实际 %v", got)
	}
}

// plist 的安装路径要落在 LaunchAgents 下。
func TestLaunchdPlistPath(t *testing.T) {
	got := launchdPlistPath("/Users/someone")
	want := filepath.Join("/Users/someone", "Library", "LaunchAgents", taskLabel+".plist")
	if got != want {
		t.Fatalf("launchdPlistPath = %s，应为 %s", got, want)
	}
}

// 运行目录在 Homebrew 版本目录里时，plist 要指向稳定链接：
// 版本目录会被 brew upgrade 换掉，稳定链接不会。
func TestLaunchdPlistUsesStableHomebrewLink(t *testing.T) {
	versionBin, stable := fakeCellar(t)
	blob, err := buildLaunchdPlist(versionBin, versionBin, []clock.Clock{{Hour: 8, Minute: 15}})
	if err != nil {
		t.Fatalf("buildLaunchdPlist: %v", err)
	}
	if !strings.Contains(blob, "<string>"+stable+"</string>") {
		t.Fatalf("plist 该指向稳定链接 %s:\n%s", stable, blob)
	}
	if strings.Contains(blob, "<string>"+filepath.Join(versionBin, "qmc")+"</string>") {
		t.Fatalf("plist 不该再钉死版本目录:\n%s", blob)
	}
	if !strings.Contains(blob, "<string>"+filepath.Dir(stable)+"</string>") {
		t.Fatalf("工作目录该是稳定链接所在目录:\n%s", blob)
	}
}

// 造一个已装的 plist，指向指定的二进制。
func writeLaunchdPlistForTest(t *testing.T, path, binary, workDir string) {
	t.Helper()
	document := launchdPlist{
		Label:            taskLabel,
		ProgramArguments: []string{binary, "auto"},
		WorkingDirectory: workDir,
	}
	data, err := plist.MarshalIndent(document, plist.XMLFormat, "\t")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// 已装任务指向的二进制没了（升级后版本目录被换掉）时，
// status 必须显式报警并返回非零退出码。
func TestLaunchdStatusWarnsWhenBinaryMissing(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	missing := filepath.Join(project, "gone", "qmc")
	writeLaunchdPlistForTest(t, launchdPlistPath(home), missing, project)

	runner := &fakeRunner{}
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}
	var code int
	output := captureOutput(t, func() { code = backend.Status() })
	if code == 0 {
		t.Fatalf("二进制不存在时退出码该非零：%q", output)
	}
	if !strings.Contains(output, "定时任务指向的二进制不存在") {
		t.Fatalf("该说明二进制不存在：%q", output)
	}
	if !strings.Contains(output, missing) {
		t.Fatalf("该指出失效的路径：%q", output)
	}
	if !strings.Contains(output, "qmc schedule install") {
		t.Fatalf("该提示重新安装：%q", output)
	}
}

// plist 指向 Homebrew 版本目录时，status 要额外提示可以重装换成稳定路径。
func TestLaunchdStatusHintsAtCellarPath(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	cellar := filepath.Join(project, "Cellar", "qmc", "1.5.1", "bin", "qmc")
	if err := os.MkdirAll(filepath.Dir(cellar), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cellar, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeLaunchdPlistForTest(t, launchdPlistPath(home), cellar, project)

	runner := &fakeRunner{}
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}
	var code int
	output := captureOutput(t, func() { code = backend.Status() })
	if code != 0 {
		t.Fatalf("二进制还在时退出码该是 0：%q", output)
	}
	if !strings.Contains(output, "版本目录") {
		t.Fatalf("该提示版本目录会失效：%q", output)
	}
	if !strings.Contains(output, "qmc schedule install") {
		t.Fatalf("该提示重装换成稳定路径：%q", output)
	}
}
