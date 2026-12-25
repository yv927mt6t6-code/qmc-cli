package schedule

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 已装任务指向的二进制没了时，Inspect 要报「已失效」。
func TestInspectLaunchdReportsStaleTask(t *testing.T) {
	project := fakeRuntimeDir(t)
	target := filepath.Join(t.TempDir(), taskLabel+".plist")
	missing := filepath.Join(project, "gone", "qmc")
	writeLaunchdPlistForTest(t, target, missing, project)

	state := inspectLaunchd(target)
	if !state.Installed {
		t.Fatal("plist 在就该算已安装")
	}
	if !state.Stale {
		t.Fatalf("二进制没了该报失效：%+v", state)
	}
	if !strings.Contains(state.Problem, "任务已失效") {
		t.Fatalf("该说明任务已失效：%q", state.Problem)
	}
	if !strings.Contains(state.Problem, missing) {
		t.Fatalf("该指出失效的路径：%q", state.Problem)
	}
	if !strings.Contains(state.Problem, "qmc schedule install") {
		t.Fatalf("该提示重新安装：%q", state.Problem)
	}
}

// 二进制还在时不该报失效。
func TestInspectLaunchdHealthyTask(t *testing.T) {
	project := fakeRuntimeDir(t)
	target := filepath.Join(t.TempDir(), taskLabel+".plist")
	writeLaunchdPlistForTest(t, target, runtimeBinary(project), project)

	state := inspectLaunchd(target)
	if !state.Installed {
		t.Fatal("plist 在就该算已安装")
	}
	if state.Stale {
		t.Fatalf("二进制还在不该报失效：%+v", state)
	}
	if state.Problem != "" {
		t.Fatalf("不该有问题文案：%q", state.Problem)
	}
}

// 没装任务时不算失效。
func TestInspectLaunchdWithoutPlist(t *testing.T) {
	state := inspectLaunchd(filepath.Join(t.TempDir(), taskLabel+".plist"))
	if state.Installed || state.Stale {
		t.Fatalf("没装任务不该算已安装或失效：%+v", state)
	}
}

// Inspect 要把失效状态接到结果里：网页面板靠 Stale 与 Error 认出「已失效」。
// 只在 macOS 上验：Inspect 走的是本机后端，Linux 上是 systemd / crontab。
func TestInspectReportsStaleTask(t *testing.T) {
	if BackendName() != "launchd" {
		t.Skip("只在 macOS 上验证 launchd 分支")
	}
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	missing := filepath.Join(project, "gone", "qmc")
	writeLaunchdPlistForTest(t, launchdPlistPath(home), missing, project)
	if _, err := os.Stat(missing); err == nil {
		t.Fatal("测试里的失效路径不该存在")
	}

	result := Inspect(testConfig(project))
	if !result.Installed || !result.Stale {
		t.Fatalf("任务装着但二进制没了，该报已安装且已失效：%+v", result)
	}
	if result.Binary != missing {
		t.Fatalf("该指出失效的路径 %s，实际 %q", missing, result.Binary)
	}
	if !strings.Contains(result.Error, "任务已失效") {
		t.Fatalf("该说明任务已失效：%q", result.Error)
	}
}
