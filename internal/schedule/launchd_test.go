package schedule

import (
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
