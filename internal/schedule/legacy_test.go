package schedule

import (
	"fmt"
	"os"
	"path/filepath"
	"qmc-attendance/internal/taskid"
	"strings"
	"testing"
)

// 测试用的旧标识：真实的旧标识带个人前缀，这里用同样的形状代替。
const legacyLabel = "com.example.qmc-sign"

// 上一版统一标识也是旧任务，改名后要继续清掉。
const previousLabel = "com.qmc.auto-sign"
const previousShortName = "qmc-auto-sign"

// 定时任务的标识定死了：改了名字，机器上已经装好的那份就成孤儿了。
func TestTaskLabelIsStable(t *testing.T) {
	if taskLabel != taskid.Label {
		t.Errorf("定时任务标识变了：%q", taskLabel)
	}
	if cronTaskName != taskid.Short {
		t.Errorf("crontab 块标记变了：%q", cronTaskName)
	}
	if systemdUnitName != taskid.Short {
		t.Errorf("systemd unit 名变了：%q", systemdUnitName)
	}
	// 旧标识要留着：装/卸时靠它把老任务清干净。
	if len(legacyLabelSuffixes) == 0 || len(legacyCronTaskNames) == 0 || len(legacySystemdUnitNames) == 0 {
		t.Error("旧标识列表不能为空，否则老任务清不掉")
	}
	// 当前标识不能被当成旧任务：否则装完任务马上就被自己清掉。
	if isLegacyLabel(taskLabel) {
		t.Errorf("当前标识 %q 不该被当成旧标识", taskLabel)
	}
	if !isLegacyLabel(previousLabel) {
		t.Errorf("上一版标识 %q 该被当成旧标识", previousLabel)
	}
}

// 装了新任务就要把改名前留下的旧任务卸掉：
// 两个任务同时挂着的话，一天会打两次卡。
func TestLaunchdInstallRemovesLegacyJob(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	legacy := filepath.Join(home, "Library", "LaunchAgents", legacyLabel+".plist")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	legacyCopy := filepath.Join(project, legacyLabel+".plist")
	if err := os.WriteFile(legacyCopy, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}

	previous := filepath.Join(home, "Library", "LaunchAgents", previousLabel+".plist")
	if err := os.WriteFile(previous, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{}
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}
	output := captureOutput(t, func() {
		if code := backend.Install(); code != 0 {
			t.Errorf("install 应返回 0，实际 %d", code)
		}
	})
	if fileExists(legacy) {
		t.Fatalf("旧任务 %s 没被清掉", legacy)
	}
	if fileExists(legacyCopy) {
		t.Fatalf("运行目录里的旧副本 %s 没被清掉", legacyCopy)
	}
	if fileExists(previous) {
		t.Fatalf("上一版旧任务 %s 没被清掉", previous)
	}
	if !runner.containsArg(fmt.Sprintf("gui/%d/%s", os.Getuid(), legacyLabel)) {
		t.Errorf("该把旧任务 bootout 掉，实际调用：%v", runner.calls)
	}
	if !runner.containsArg(fmt.Sprintf("gui/%d/%s", os.Getuid(), previousLabel)) {
		t.Errorf("该把上一版旧任务 bootout 掉，实际调用：%v", runner.calls)
	}
	// 新装的任务不能被旧任务的清理逻辑误删。
	if !fileExists(launchdPlistPath(home)) {
		t.Fatal("新装的任务被清掉了")
	}
	if !strings.Contains(output, "已清理旧任务") {
		t.Errorf("输出里该说明清理了旧任务：%q", output)
	}
}

// 卸载时也要把旧任务清掉。
func TestLaunchdUninstallRemovesLegacyJob(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	legacy := filepath.Join(home, "Library", "LaunchAgents", legacyLabel+".plist")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}

	previous := filepath.Join(home, "Library", "LaunchAgents", previousLabel+".plist")
	if err := os.WriteFile(previous, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{}
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}
	captureOutput(t, func() { backend.Uninstall() })
	if fileExists(legacy) {
		t.Fatalf("旧任务 %s 没被清掉", legacy)
	}
	if fileExists(previous) {
		t.Fatalf("上一版旧任务 %s 没被清掉", previous)
	}
}

// systemd 也要清掉改名前的旧 unit。
func TestSystemdInstallRemovesLegacyUnits(t *testing.T) {
	fakeHome(t)
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	project := fakeRuntimeDir(t)
	dir := filepath.Join(configHome, "systemd", "user")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(dir, "qmc-sign.timer")
	if err := os.WriteFile(legacy, []byte("[Timer]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(dir, previousShortName+".timer")
	if err := os.WriteFile(previous, []byte("[Timer]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{}
	backend := &systemdBackend{cfg: testConfig(project), run: runner.run}
	captureOutput(t, func() { backend.Install() })
	if fileExists(legacy) {
		t.Fatalf("旧 unit %s 没被清掉", legacy)
	}
	if !runner.called("disable", "--now", "qmc-sign.timer") {
		t.Errorf("该把旧 timer 停掉，实际调用：%v", runner.calls)
	}
	if !runner.called("disable", "--now", previousShortName+".timer") {
		t.Errorf("该把上一版旧 timer 停掉，实际调用：%v", runner.calls)
	}
	if fileExists(previous) {
		t.Fatalf("上一版旧 unit %s 没被清掉", previous)
	}
}

// crontab 里的旧块要被换成新块，不能两段并存。
func TestCronInstallReplacesLegacyBlock(t *testing.T) {
	project := fakeRuntimeDir(t)
	store := &fakeCrontab{content: "# >>> qmc-sign >>>\n0 8 * * * cd /old && /old/qmc auto\n# <<< qmc-sign <<<\n# >>> " + previousShortName + " >>>\n20 8 * * * cd /old && /old/qmc auto\n# <<< " + previousShortName + " <<<\n"}
	backend := &cronBackend{cfg: testConfig(project), tab: store}
	captureOutput(t, func() { backend.Install() })
	if strings.Contains(store.content, "# >>> qmc-sign >>>") {
		t.Fatalf("旧块还在：\n%s", store.content)
	}
	if strings.Contains(store.content, previousShortName) {
		t.Fatalf("上一版旧块还在：\n%s", store.content)
	}
	if !strings.Contains(store.content, cronBlockStart) {
		t.Fatalf("新块没写进去：\n%s", store.content)
	}
}

// 卸载时只有旧块也要删干净。
func TestCronUninstallRemovesLegacyBlock(t *testing.T) {
	project := fakeRuntimeDir(t)
	store := &fakeCrontab{content: "# >>> qmc-sign >>>\n0 8 * * * cd /old && /old/qmc auto\n# <<< qmc-sign <<<\n# >>> " + previousShortName + " >>>\n20 8 * * * cd /old && /old/qmc auto\n# <<< " + previousShortName + " <<<\n"}
	backend := &cronBackend{cfg: testConfig(project), tab: store}
	captureOutput(t, func() { backend.Uninstall() })
	if strings.Contains(store.content, "qmc-sign") {
		t.Fatalf("旧块没删干净：\n%s", store.content)
	}
	if strings.Contains(store.content, previousShortName) {
		t.Fatalf("上一版旧块没删干净：\n%s", store.content)
	}
	if store.saved == 0 {
		t.Fatal("该把清理后的 crontab 写回去")
	}
}

// Windows 上改名前的旧任务也要删掉。
func TestSchtasksInstallRemovesLegacyTask(t *testing.T) {
	project := fakeRuntimeDir(t)
	runner := &fakeRunner{reply: func(args []string) (int, string) {
		if len(args) > 2 && args[1] == "/FO" {
			return 0, "\"TaskName\",\"Next Run Time\"\n\"" + legacyLabel + "\",\"\"\n\"" + previousLabel + "\",\"\"\n"
		}
		return 0, ""
	}}
	backend := &schtasksBackend{cfg: testConfig(project), run: runner.run}
	captureOutput(t, func() { backend.Install() })
	if !runner.called("/Delete", "/TN", legacyLabel) {
		t.Errorf("该删掉旧任务，实际调用：%v", runner.calls)
	}
	if !runner.called("/Delete", "/TN", previousLabel) {
		t.Errorf("该删掉上一版旧任务，实际调用：%v", runner.calls)
	}
	if runner.called("/Delete", "/TN", taskLabel) {
		t.Errorf("不该删掉当前任务，实际调用：%v", runner.calls)
	}
}
