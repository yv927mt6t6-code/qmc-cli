package schedule

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"howett.net/plist"
	"qmc-attendance/internal/clock"
)

// 旧版本装好的定时任务调的是 `qmc auto`。
// 升级后这些任务必须照样被认出来（不报失效、不被当成没装），
// 否则用户会以为任务丢了，实际上它还能跑（CLI 保留了兼容入口）。

// 旧版 crontab 条目（命令还是 `qmc auto`）仍能读出触发时刻。
func TestCronWithOldAutoCommandStillRecognized(t *testing.T) {
	content := cronBlockStart + "\n" +
		"15 8 * * * cd '/old' && '/old/qmc' auto >> '/old/logs/cron.out.log' 2>> '/old/logs/cron.err.log'\n" +
		"20 19 * * * cd '/old' && '/old/qmc' auto >> '/old/logs/cron.out.log' 2>> '/old/logs/cron.err.log'\n" +
		cronBlockEnd + "\n"
	triggers := parseCronTriggers(content)
	if len(triggers) != 2 {
		t.Fatalf("旧条目该读出 2 个时刻，实际 %d", len(triggers))
	}
	if triggers[0] != (clock.Clock{Hour: 8, Minute: 15}) || triggers[1] != (clock.Clock{Hour: 19, Minute: 20}) {
		t.Fatalf("旧条目的时刻读错了：%+v", triggers)
	}
}

// 旧版 plist（命令还是 `qmc auto`）仍然算已装，且不报失效。
func TestLaunchdPlistWithOldAutoCommandStillInstalled(t *testing.T) {
	project := fakeRuntimeDir(t)
	target := filepath.Join(t.TempDir(), taskLabel+".plist")
	writeLaunchdPlistWithArguments(t, target, runtimeBinary(project), []string{runtimeBinary(project), "auto"}, project)

	state := inspectLaunchd(target, nil)
	if !state.Installed {
		t.Fatal("旧 plist 在就该算已安装")
	}
	if state.Stale {
		t.Fatalf("旧 plist 不该报失效：%+v", state)
	}
	if state.Binary != runtimeBinary(project) {
		t.Fatalf("该指出旧任务指向的二进制：%q", state.Binary)
	}
}

// 旧版 systemd service（命令还是 `qmc auto`）不影响 timer 的时刻读取；
// 重新安装时 service 会被改写成 `att auto`。
func TestSystemdServiceRegeneratedWithNewCommand(t *testing.T) {
	project := t.TempDir()
	logDir := t.TempDir()
	service := buildSystemdService(project, logDir)
	if !strings.Contains(service, "ExecStart="+filepath.Join(project, "qmc")+" att auto\n") {
		t.Fatalf("重新生成的 service 该用新命令：\n%s", service)
	}
}

// 造一个已装的 plist，命令部分可以自定义（用来模拟旧版本装的任务）。
func writeLaunchdPlistWithArguments(t *testing.T, path, binary string, arguments []string, workDir string) {
	t.Helper()
	document := launchdPlist{
		Label:            taskLabel,
		ProgramArguments: arguments,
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
