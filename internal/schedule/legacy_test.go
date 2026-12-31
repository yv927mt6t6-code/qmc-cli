package schedule

import (
	"fmt"
	"howett.net/plist"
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

// legacySelfPlist 造一份旧版工具会生成的 plist：命令指向本工具二进制。
// 真实旧任务就是这种内容；只把后缀当证据会误删别人的同后缀任务。
func legacySelfPlist() []byte {
	document := launchdPlist{
		Label:            legacyLabel,
		ProgramArguments: []string{"/old/dir/qmc", "att", "auto"},
	}
	data, err := plist.MarshalIndent(document, plist.XMLFormat, "\t")
	if err != nil {
		panic(err)
	}
	return data
}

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
	if err := os.WriteFile(legacy, legacySelfPlist(), 0o644); err != nil {
		t.Fatal(err)
	}
	legacyCopy := filepath.Join(project, legacyLabel+".plist")
	if err := os.WriteFile(legacyCopy, legacySelfPlist(), 0o644); err != nil {
		t.Fatal(err)
	}

	previous := filepath.Join(home, "Library", "LaunchAgents", previousLabel+".plist")
	if err := os.WriteFile(previous, legacySelfPlist(), 0o644); err != nil {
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
	if err := os.WriteFile(legacy, legacySelfPlist(), 0o644); err != nil {
		t.Fatal(err)
	}

	previous := filepath.Join(home, "Library", "LaunchAgents", previousLabel+".plist")
	if err := os.WriteFile(previous, legacySelfPlist(), 0o644); err != nil {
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
		// 旧任务的定义要能证明归属：命令是本工具的 cmd 包装才删。
		if len(args) > 3 && args[1] == "/TN" && isLegacyLabel(args[2]) {
			return 0, legacySelfTaskXML(args[2])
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

// legacySelfTaskXML 造一份旧版工具会注册的任务定义：
// cmd.exe 带 /c 与本工具的 att auto 命令行。
func legacySelfTaskXML(taskName string) string {
	arguments := xmlEscape(fmt.Sprintf(`/c ""%s" att auto >> "%s" 2>> "%s""`,
		"/old/dir/qmc.exe",
		"/old/dir/logs/cron.out.log",
		"/old/dir/logs/cron.err.log",
	))
	return "<Task><Actions><Exec><Command>cmd.exe</Command><Arguments>" + arguments + "</Arguments></Exec></Actions></Task>"
}

// 别人用同样后缀起名的任务不能删：后缀只筛候选，认领要靠命令内容。
func TestLaunchdKeepsForeignPlistWithLegacySuffix(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	target := filepath.Join(home, "Library", "LaunchAgents", legacyLabel+".plist")
	foreign := launchdPlist{
		Label:            legacyLabel,
		ProgramArguments: []string{"/usr/bin/sleep", "60"},
	}
	data, err := plist.MarshalIndent(foreign, plist.XMLFormat, "\t")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{}
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}
	output := captureOutput(t, func() { backend.Uninstall() })
	if !fileExists(target) {
		t.Fatal("别人的同后缀任务不该被删")
	}
	if !strings.Contains(output, "跳过疑似旧任务") {
		t.Errorf("该说明保留了可疑任务：%q", output)
	}
	if runner.containsArg(legacyLabel) {
		t.Errorf("不该 bootout 别人的任务，实际调用：%v", runner.calls)
	}
}

// 读不出内容的 plist（损坏、没命令）也不能删。
func TestLaunchdKeepsUnreadableLegacyPlist(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	target := filepath.Join(home, "Library", "LaunchAgents", legacyLabel+".plist")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("<plist><dict><key>Label</key><string>x"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{}
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}
	output := captureOutput(t, func() { backend.Uninstall() })
	if !fileExists(target) {
		t.Fatal("读不出归属的任务不该被删")
	}
	if !strings.Contains(output, "跳过疑似旧任务") {
		t.Errorf("该说明保留了可疑任务：%q", output)
	}
}

// 上一版统一标识的任务只在命令确属本工具时才清。
func TestLaunchdPreviousLabelForeignPlistKept(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	target := filepath.Join(home, "Library", "LaunchAgents", previousLabel+".plist")
	foreign := launchdPlist{
		Label:            previousLabel,
		ProgramArguments: []string{"/usr/bin/backup.sh"},
	}
	data, err := plist.MarshalIndent(foreign, plist.XMLFormat, "\t")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		t.Fatal(err)
	}
	backend := &launchdBackend{cfg: testConfig(project), run: (&fakeRunner{}).run}
	captureOutput(t, func() { backend.Uninstall() })
	if !fileExists(target) {
		t.Fatal("命令不是本工具的任务不该被删")
	}
}

// 别的同名 Windows 任务不能删；定义里的命令不是本工具也一样。
func TestSchtasksKeepsForeignLegacyTask(t *testing.T) {
	project := fakeRuntimeDir(t)
	runner := &fakeRunner{reply: func(args []string) (int, string) {
		if len(args) > 2 && args[1] == "/FO" {
			return 0, "\"TaskName\",\"Next Run Time\"\n\"" + legacyLabel + "\",\"\"\n"
		}
		// 定义里的命令是 python，不是本工具。
		if len(args) > 3 && args[1] == "/TN" {
			return 0, "<Task><Actions><Exec><Command>python.exe</Command><Arguments>script.py --qmc-sign</Arguments></Exec></Actions></Task>"
		}
		return 0, ""
	}}
	backend := &schtasksBackend{cfg: testConfig(project), run: runner.run}
	captureOutput(t, func() { backend.Install() })
	if runner.called("/Delete", "/TN", legacyLabel) {
		t.Fatalf("别人的任务不该被删，实际调用：%v", runner.calls)
	}
}

// 当前任务不存在时，卸载也要清掉确属本工具的旧任务（systemd 的遗留缺口）。
func TestSystemdUninstallWithoutCurrentRemovesSelfLegacy(t *testing.T) {
	fakeHome(t)
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	project := fakeRuntimeDir(t)
	dir := filepath.Join(configHome, "systemd", "user")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacyTimer := filepath.Join(dir, "qmc-sign.timer")
	legacyService := filepath.Join(dir, "qmc-sign.service")
	for _, path := range []string{legacyTimer, legacyService} {
		if err := os.WriteFile(path, []byte("[Unit]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runner := &fakeRunner{}
	backend := &systemdBackend{cfg: testConfig(project), run: runner.run}
	output := captureOutput(t, func() {
		if code := backend.Uninstall(); code != 0 {
			t.Fatalf("有旧任务且清理成功时该返回 0，实际 %d", code)
		}
	})
	if fileExists(legacyTimer) || fileExists(legacyService) {
		t.Fatal("本工具的旧 unit 该被清掉")
	}
	if !strings.Contains(output, "已清理旧定时任务") {
		t.Errorf("该说明清掉了旧任务：%q", output)
	}
}

// 旧任务停不掉时（比如 systemctl 报错），不能删文件也不能装作成功。
func TestSystemdUninstallWithoutCurrentReportsLegacyFailure(t *testing.T) {
	fakeHome(t)
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	project := fakeRuntimeDir(t)
	dir := filepath.Join(configHome, "systemd", "user")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacyTimer := filepath.Join(dir, "qmc-sign.timer")
	if err := os.WriteFile(legacyTimer, []byte("[Timer]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{reply: func(args []string) (int, string) {
		if len(args) > 0 && args[0] == "disable" {
			return 1, "failed"
		}
		return 0, ""
	}}
	backend := &systemdBackend{cfg: testConfig(project), run: runner.run}
	output := captureOutput(t, func() {
		if code := backend.Uninstall(); code != 1 {
			t.Fatalf("旧任务没清掉时该返回 1，实际 %d", code)
		}
	})
	if !fileExists(legacyTimer) {
		t.Fatal("停用失败的旧 timer 不能直接删文件")
	}
	if !strings.Contains(output, "停用旧定时任务") {
		t.Errorf("该说明停用失败：%q", output)
	}
}

// 装新任务时，确属本工具的旧 unit 照样清掉。
func TestSystemdInstallStillRemovesSelfLegacy(t *testing.T) {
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
	backend := &systemdBackend{cfg: testConfig(project), run: (&fakeRunner{}).run}
	captureOutput(t, func() { backend.Install() })
	if fileExists(legacy) {
		t.Fatal("装新任务时本工具的旧 unit 该被清掉")
	}
}
