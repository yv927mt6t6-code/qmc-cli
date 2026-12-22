package schedule

import (
	"io"
	"os"
	"path/filepath"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"strings"
	"testing"
	"unicode/utf16"
)

// fakeRunner 记录被调过的命令，按需返回预设结果。
type fakeRunner struct {
	calls [][]string
	reply func(args []string) (int, string)
}

// run 执行一条命令并记录下来。
func (f *fakeRunner) run(args ...string) (int, string) {
	f.calls = append(f.calls, args)
	if f.reply != nil {
		return f.reply(args)
	}
	return 0, ""
}

// called 判断某条命令（按前缀匹配）有没有被调用过。
func (f *fakeRunner) called(prefix ...string) bool {
	for _, call := range f.calls {
		if len(call) < len(prefix) {
			continue
		}
		match := true
		for index, want := range prefix {
			if call[index] != want {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// containsArg 判断有没有哪条命令里出现过这个参数（不要求在开头）。
func (f *fakeRunner) containsArg(want string) bool {
	for _, call := range f.calls {
		for _, arg := range call {
			if arg == want {
				return true
			}
		}
	}
	return false
}

// fakeCrontab 是内存里的 crontab，代替真的 crontab 命令。
type fakeCrontab struct {
	content string
	saved   int
}

// List 返回当前内容。
func (f *fakeCrontab) List() (string, error) {
	return f.content, nil
}

// Save 存下新内容。
func (f *fakeCrontab) Save(content string) error {
	f.content = content
	f.saved++
	return nil
}

// fakeRuntimeDir 造一个「运行目录」：里面有 qmc 与 .env。
func fakeRuntimeDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(runtimeBinary(dir), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("QMC_TOKEN=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// fakeHome 把「用户主目录」指到临时目录。
// os.UserHomeDir() 在 Unix 上读 $HOME、Windows 上读 %USERPROFILE%，两个都设上。
func fakeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

// captureOutput 收集 fn 往标准输出打印的内容。
func captureOutput(t *testing.T, fn func()) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = writer
	collected := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(reader)
		collected <- string(data)
	}()
	fn()
	writer.Close()
	os.Stdout = original
	return <-collected
}

// testConfig 造一份带窗口时间的配置。
func testConfig(project string) *config.Config {
	return &config.Config{
		ProjectDir: project,
		// .env 有固定位置（~/.config/qmc/.env），跟运行目录不是一回事。
		// 测试里就放在运行目录，省事。
		EnvFile:      filepath.Join(project, ".env"),
		LogDir:       filepath.Join(project, "logs"),
		MorningStart: "08:18",
		EveningStart: "19:20",
	}
}

// mustRead 读文件，失败就直接让测试挂掉。
func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// --- launchd 后端 ---

// install 要写出 plist、装进 LaunchAgents、并让 launchd 重新加载。
func TestLaunchdBackendInstall(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	runner := &fakeRunner{}
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}

	output := captureOutput(t, func() {
		if code := backend.Install(); code != 0 {
			t.Errorf("install 应返回 0，实际 %d", code)
		}
	})
	if !strings.Contains(output, "已安装定时任务") {
		t.Errorf("输出里该说明装好了：%q", output)
	}
	if !runner.called("bootstrap") {
		t.Errorf("该调 launchctl bootstrap，实际调用：%v", runner.calls)
	}
	if !runner.called("bootout") {
		t.Errorf("该先把旧任务卸掉，实际调用：%v", runner.calls)
	}
	target := launchdPlistPath(home)
	if !fileExists(target) {
		t.Fatalf("plist 没装到 %s", target)
	}
	if !fileExists(filepath.Join(project, taskLabel+".plist")) {
		t.Fatalf("运行目录里没留 plist 副本")
	}
	triggers := parseLaunchdTriggers(mustRead(t, target))
	if len(triggers) != 2 || triggers[0].Hour != 8 || triggers[0].Minute != 15 {
		t.Fatalf("触发时刻不对：%v", triggers)
	}
}

// 已经装过的任务不该被重算时刻。
func TestLaunchdBackendInstallKeepsExistingTimes(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	target := launchdPlistPath(home)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	existing := []clock.Clock{{Hour: 7, Minute: 30}, {Hour: 18, Minute: 45}}
	blob, err := buildLaunchdPlist(project, project, existing)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(blob), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{}
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}
	captureOutput(t, func() { backend.Install() })

	triggers := parseLaunchdTriggers(mustRead(t, target))
	if len(triggers) != 2 || triggers[0] != existing[0] || triggers[1] != existing[1] {
		t.Fatalf("已装的任务不该被改时刻：%v", triggers)
	}
}

// install --at 改的时刻要写进 plist，两个时刻都在。
func TestLaunchdBackendInstallUsesConfiguredTimes(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	runner := &fakeRunner{}
	cfg := testConfig(project)
	cfg.ScheduleAt = "07:40,18:50"
	backend := &launchdBackend{cfg: cfg, run: runner.run}

	captureOutput(t, func() { backend.Install() })
	triggers := parseLaunchdTriggers(mustRead(t, launchdPlistPath(home)))
	want := []clock.Clock{{Hour: 7, Minute: 40}, {Hour: 18, Minute: 50}}
	if len(triggers) != 2 || triggers[0] != want[0] || triggers[1] != want[1] {
		t.Fatalf("plist 里的触发时刻不对：%v，应为 %v", triggers, want)
	}
}

// 卸载要删掉 plist；本来没装过就说明白。
func TestLaunchdBackendUninstall(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	runner := &fakeRunner{}
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}

	output := captureOutput(t, func() {
		if code := backend.Uninstall(); code != 0 {
			t.Errorf("卸载不该报错，实际 %d", code)
		}
	})
	if !strings.Contains(output, "本来就没有安装") {
		t.Errorf("没装过时该说明白：%q", output)
	}

	target := launchdPlistPath(home)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	output = captureOutput(t, func() {
		if code := backend.Uninstall(); code != 0 {
			t.Errorf("卸载不该报错，实际 %d", code)
		}
	})
	if !strings.Contains(output, "已移除") {
		t.Errorf("输出里该说明移除了：%q", output)
	}
	if fileExists(target) {
		t.Fatal("plist 没被删掉")
	}
}

// status 要说清装没装、加载没加载。
func TestLaunchdBackendStatus(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	runner := &fakeRunner{reply: func(args []string) (int, string) {
		if len(args) > 0 && args[0] == "list" {
			return 1, ""
		}
		return 0, ""
	}}
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}

	output := captureOutput(t, func() { backend.Status() })
	if !strings.Contains(output, "未安装") {
		t.Errorf("没装时该说未安装：%q", output)
	}
	if !strings.Contains(output, "未加载") {
		t.Errorf("没加载时该说未加载：%q", output)
	}

	target := launchdPlistPath(home)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner.reply = nil
	output = captureOutput(t, func() { backend.Status() })
	if !strings.Contains(output, "已安装") {
		t.Errorf("装了之后该说已安装：%q", output)
	}
	if !strings.Contains(output, "已加载") {
		t.Errorf("launchctl 返回 0 时该说已加载：%q", output)
	}
}

// print 要能看出当前时刻。
func TestLaunchdBackendPrintShowsConfiguredTimes(t *testing.T) {
	fakeHome(t)
	project := fakeRuntimeDir(t)
	cfg := testConfig(project)
	cfg.ScheduleAt = "07:40,18:50"
	backend := &launchdBackend{cfg: cfg, run: (&fakeRunner{}).run}
	output := captureOutput(t, func() { backend.Print() })
	if !strings.Contains(output, "<integer>7</integer>") || !strings.Contains(output, "<integer>18</integer>") {
		t.Fatalf("print 里没有新时刻：\n%s", output)
	}
}

// --- systemd 后端 ---

// install 要写出 unit 文件、重新加载并启用 timer。
func TestSystemdBackendInstall(t *testing.T) {
	fakeHome(t)
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	project := fakeRuntimeDir(t)
	runner := &fakeRunner{}
	backend := &systemdBackend{cfg: testConfig(project), run: runner.run}

	output := captureOutput(t, func() {
		if code := backend.Install(); code != 0 {
			t.Errorf("install 应返回 0，实际 %d", code)
		}
	})
	if !strings.Contains(output, "已安装定时任务") {
		t.Errorf("输出里该说明装好了：%q", output)
	}
	if !runner.called("daemon-reload") {
		t.Errorf("该调 systemctl daemon-reload，实际调用：%v", runner.calls)
	}
	if !runner.called("enable", "--now") {
		t.Errorf("该调 systemctl enable --now，实际调用：%v", runner.calls)
	}
	dir := filepath.Join(configHome, "systemd", "user")
	timer := filepath.Join(dir, systemdUnitName+".timer")
	if !fileExists(timer) {
		t.Fatalf("timer 没写到 %s", timer)
	}
	if !fileExists(filepath.Join(dir, systemdUnitName+".service")) {
		t.Fatal("service 没写出来")
	}
	triggers := parseSystemdTriggers(mustRead(t, timer))
	if len(triggers) != 2 || triggers[0].Hour != 8 || triggers[0].Minute != 15 {
		t.Fatalf("触发时刻不对：%v", triggers)
	}
}

// 卸载要把 unit 文件删掉。
func TestSystemdBackendUninstall(t *testing.T) {
	fakeHome(t)
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	project := fakeRuntimeDir(t)
	runner := &fakeRunner{}
	backend := &systemdBackend{cfg: testConfig(project), run: runner.run}

	output := captureOutput(t, func() {
		if code := backend.Uninstall(); code != 0 {
			t.Errorf("卸载不该报错，实际 %d", code)
		}
	})
	if !strings.Contains(output, "本来就没有安装") {
		t.Errorf("没装过时该说明白：%q", output)
	}

	captureOutput(t, func() { backend.Install() })
	output = captureOutput(t, func() {
		if code := backend.Uninstall(); code != 0 {
			t.Errorf("卸载不该报错，实际 %d", code)
		}
	})
	if !strings.Contains(output, "已移除") {
		t.Errorf("输出里该说明移除了：%q", output)
	}
	dir := filepath.Join(configHome, "systemd", "user")
	if fileExists(filepath.Join(dir, systemdUnitName+".timer")) {
		t.Fatal("timer 没被删掉")
	}
	if fileExists(filepath.Join(dir, systemdUnitName+".service")) {
		t.Fatal("service 没被删掉")
	}
	if !runner.called("disable", "--now") {
		t.Errorf("该先停用 timer，实际调用：%v", runner.calls)
	}
}

// install --at 改的时刻要写进 timer 的 OnCalendar，两个时刻都在。
func TestSystemdBackendInstallUsesConfiguredTimes(t *testing.T) {
	fakeHome(t)
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	project := fakeRuntimeDir(t)
	runner := &fakeRunner{}
	cfg := testConfig(project)
	cfg.ScheduleAt = "07:40,18:50"
	backend := &systemdBackend{cfg: cfg, run: runner.run}

	captureOutput(t, func() { backend.Install() })
	timer := filepath.Join(configHome, "systemd", "user", systemdUnitName+".timer")
	triggers := parseSystemdTriggers(mustRead(t, timer))
	want := []clock.Clock{{Hour: 7, Minute: 40}, {Hour: 18, Minute: 50}}
	if len(triggers) != 2 || triggers[0] != want[0] || triggers[1] != want[1] {
		t.Fatalf("timer 里的触发时刻不对：%v，应为 %v", triggers, want)
	}
}

// status 要分别报「开机自启」和「加载状态」。
func TestSystemdBackendStatus(t *testing.T) {
	fakeHome(t)
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	project := fakeRuntimeDir(t)
	runner := &fakeRunner{reply: func(args []string) (int, string) {
		switch args[0] {
		case "is-enabled":
			return 0, "enabled"
		case "is-active":
			return 0, "active"
		}
		return 0, ""
	}}
	backend := &systemdBackend{cfg: testConfig(project), run: runner.run}

	output := captureOutput(t, func() { backend.Status() })
	if !strings.Contains(output, "未安装") {
		t.Errorf("没装时该说未安装：%q", output)
	}
	if !strings.Contains(output, "已启用") {
		t.Errorf("该说开机自启已启用：%q", output)
	}
	if !strings.Contains(output, "已加载") {
		t.Errorf("该说已加载：%q", output)
	}
}

// print 要能看出当前时刻。
func TestSystemdBackendPrintShowsConfiguredTimes(t *testing.T) {
	fakeHome(t)
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	project := fakeRuntimeDir(t)
	cfg := testConfig(project)
	cfg.ScheduleAt = "07:40,18:50"
	backend := &systemdBackend{cfg: cfg, run: (&fakeRunner{}).run}
	output := captureOutput(t, func() { backend.Print() })
	if !strings.Contains(output, "OnCalendar=*-*-* 07:40:00") || !strings.Contains(output, "OnCalendar=*-*-* 18:50:00") {
		t.Fatalf("print 里没有新时刻：\n%s", output)
	}
}

// --- crontab 后端 ---

// install 只加自己那一段，用户自己写的任务要留着。
func TestCronBackendInstall(t *testing.T) {
	project := fakeRuntimeDir(t)
	store := &fakeCrontab{content: "0 3 * * * /usr/bin/backup.sh\n"}
	backend := &cronBackend{cfg: testConfig(project), tab: store}

	output := captureOutput(t, func() {
		if code := backend.Install(); code != 0 {
			t.Errorf("install 应返回 0，实际 %d", code)
		}
	})
	if !strings.Contains(output, "已安装定时任务") {
		t.Errorf("输出里该说明装好了：%q", output)
	}
	if !strings.Contains(store.content, "/usr/bin/backup.sh") {
		t.Errorf("别人写的任务被弄丢了：\n%s", store.content)
	}
	if strings.Count(store.content, cronBlockStart) != 1 {
		t.Fatalf("自己的块只能有一份：\n%s", store.content)
	}
	if !strings.Contains(store.content, "15 8 * * * ") {
		t.Fatalf("块里的时刻不对：\n%s", store.content)
	}
}

// 卸载只删自己那一段。
func TestCronBackendUninstall(t *testing.T) {
	project := fakeRuntimeDir(t)
	store := &fakeCrontab{content: "0 3 * * * /usr/bin/backup.sh\n"}
	backend := &cronBackend{cfg: testConfig(project), tab: store}

	output := captureOutput(t, func() {
		if code := backend.Uninstall(); code != 0 {
			t.Errorf("卸载不该报错，实际 %d", code)
		}
	})
	if !strings.Contains(output, "本来就没有安装") {
		t.Errorf("没装过时该说明白：%q", output)
	}

	captureOutput(t, func() { backend.Install() })
	output = captureOutput(t, func() {
		if code := backend.Uninstall(); code != 0 {
			t.Errorf("卸载不该报错，实际 %d", code)
		}
	})
	if !strings.Contains(output, "已移除") {
		t.Errorf("输出里该说明移除了：%q", output)
	}
	if strings.Contains(store.content, cronBlockStart) {
		t.Fatalf("自己的块没删干净：\n%s", store.content)
	}
	if !strings.Contains(store.content, "/usr/bin/backup.sh") {
		t.Fatalf("别人写的任务被弄丢了：\n%s", store.content)
	}
}

// 装两次不能装出两份。
func TestCronBackendInstallTwiceKeepsOneBlock(t *testing.T) {
	project := fakeRuntimeDir(t)
	store := &fakeCrontab{}
	backend := &cronBackend{cfg: testConfig(project), tab: store}
	captureOutput(t, func() { backend.Install() })
	captureOutput(t, func() { backend.Install() })
	if strings.Count(store.content, cronBlockStart) != 1 {
		t.Fatalf("装两次也只有一份：\n%s", store.content)
	}
}

// install --at 改的时刻要写进 crontab，两行各一个时刻。
func TestCronBackendInstallUsesConfiguredTimes(t *testing.T) {
	project := fakeRuntimeDir(t)
	store := &fakeCrontab{}
	cfg := testConfig(project)
	cfg.ScheduleAt = "07:40,18:50"
	backend := &cronBackend{cfg: cfg, tab: store}

	captureOutput(t, func() { backend.Install() })
	triggers := parseCronTriggers(store.content)
	want := []clock.Clock{{Hour: 7, Minute: 40}, {Hour: 18, Minute: 50}}
	if len(triggers) != 2 || triggers[0] != want[0] || triggers[1] != want[1] {
		t.Fatalf("crontab 里的触发时刻不对：%v，应为 %v\n%s", triggers, want, store.content)
	}
}

// status 要说清装没装。
func TestCronBackendStatus(t *testing.T) {
	project := fakeRuntimeDir(t)
	store := &fakeCrontab{}
	backend := &cronBackend{cfg: testConfig(project), tab: store}

	output := captureOutput(t, func() { backend.Status() })
	if !strings.Contains(output, "未安装") {
		t.Errorf("没装时该说未安装：%q", output)
	}

	captureOutput(t, func() { backend.Install() })
	output = captureOutput(t, func() { backend.Status() })
	if !strings.Contains(output, "已安装") {
		t.Errorf("装了之后该说已安装：%q", output)
	}
	if !strings.Contains(output, "触发时刻: 08:15") {
		t.Errorf("该打印触发时刻：%q", output)
	}
}

// print 要能看出当前时刻：已保存的配置变了，打印的内容也要跟着变。
func TestCronBackendPrintShowsConfiguredTimes(t *testing.T) {
	project := fakeRuntimeDir(t)
	cfg := testConfig(project)
	cfg.ScheduleAt = "07:40,18:50"
	backend := &cronBackend{cfg: cfg, tab: &fakeCrontab{}}
	output := captureOutput(t, func() { backend.Print() })
	if !strings.Contains(output, "40 7 * * *") || !strings.Contains(output, "50 18 * * *") {
		t.Fatalf("print 里没有新时刻：\n%s", output)
	}
}

// --- 任务计划程序后端 ---

// install 要写好任务定义并注册，注册时带 /F 覆盖同名任务。
func TestSchtasksBackendInstall(t *testing.T) {
	project := fakeRuntimeDir(t)
	runner := &fakeRunner{}
	backend := &schtasksBackend{cfg: testConfig(project), run: runner.run}

	output := captureOutput(t, func() {
		if code := backend.Install(); code != 0 {
			t.Errorf("install 应返回 0，实际 %d", code)
		}
	})
	if !strings.Contains(output, "已安装定时任务") {
		t.Errorf("输出里该说明装好了：%q", output)
	}
	if !runner.called("/Create", "/TN", taskLabel) {
		t.Errorf("该调 schtasks /Create，实际调用：%v", runner.calls)
	}
	if !runner.containsArg("/F") {
		t.Errorf("该带 /F 覆盖同名任务，实际调用：%v", runner.calls)
	}
}

// install --at 改的时刻要写进任务定义的 StartBoundary，两个时刻都在。
func TestSchtasksBackendInstallUsesConfiguredTimes(t *testing.T) {
	project := fakeRuntimeDir(t)
	var document string
	runner := &fakeRunner{}
	runner.reply = func(args []string) (int, string) {
		// schtasks /Create /XML <path>：趁临时文件还没被删，把它读出来检查。
		for index, arg := range args {
			if arg == "/XML" && index+1 < len(args) {
				if data, err := os.ReadFile(args[index+1]); err == nil {
					document = decodeTaskXML(t, data)
				}
			}
		}
		return 0, ""
	}
	cfg := testConfig(project)
	cfg.ScheduleAt = "07:40,18:50"
	backend := &schtasksBackend{cfg: cfg, run: runner.run}

	captureOutput(t, func() { backend.Install() })
	for _, want := range []string{"<StartBoundary>2020-01-01T07:40:00</StartBoundary>", "<StartBoundary>2020-01-01T18:50:00</StartBoundary>"} {
		if !strings.Contains(document, want) {
			t.Fatalf("任务定义里缺少 %s:\n%s", want, document)
		}
	}
}

// decodeTaskXML 把 UTF-16（带 BOM）的任务定义解回字符串。
func decodeTaskXML(t *testing.T, raw []byte) string {
	t.Helper()
	if len(raw) < 2 {
		return ""
	}
	units := make([]uint16, 0, (len(raw)-2)/2)
	for index := 2; index+1 < len(raw); index += 2 {
		units = append(units, uint16(raw[index])|uint16(raw[index+1])<<8)
	}
	return string(utf16.Decode(units))
}

// 写出去的任务定义得是 UTF-16，读回来内容要对。
func TestWriteTaskXMLIsUTF16WithBOM(t *testing.T) {
	document := buildTaskXML("/tmp/proj", "/tmp/logs", []clock.Clock{{Hour: 8, Minute: 15}}, "CORP\\someone")
	path, err := writeTaskXML(document)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	raw := mustRead(t, path)
	if len(raw) < 2 || raw[0] != 0xFF || raw[1] != 0xFE {
		t.Fatalf("少了 UTF-16 BOM：% x", raw[:min(4, len(raw))])
	}
	units := make([]uint16, 0, (len(raw)-2)/2)
	for index := 2; index+1 < len(raw); index += 2 {
		units = append(units, uint16(raw[index])|uint16(raw[index+1])<<8)
	}
	decoded := string(utf16.Decode(units))
	if decoded != document {
		t.Fatalf("写出去再读回来内容变了")
	}
}

// 卸载要调 /Delete。
func TestSchtasksBackendUninstall(t *testing.T) {
	project := fakeRuntimeDir(t)
	runner := &fakeRunner{reply: func(args []string) (int, string) {
		if len(args) > 0 && args[0] == "/Query" {
			return 0, "任务存在"
		}
		return 0, ""
	}}
	backend := &schtasksBackend{cfg: testConfig(project), run: runner.run}

	output := captureOutput(t, func() {
		if code := backend.Uninstall(); code != 0 {
			t.Errorf("卸载不该报错，实际 %d", code)
		}
	})
	if !strings.Contains(output, "已移除") {
		t.Errorf("输出里该说明移除了：%q", output)
	}
	if !runner.called("/Delete", "/TN", taskLabel) {
		t.Errorf("该调 schtasks /Delete，实际调用：%v", runner.calls)
	}

	runner.reply = func(args []string) (int, string) { return 1, "找不到" }
	output = captureOutput(t, func() {
		if code := backend.Uninstall(); code != 0 {
			t.Errorf("卸载不该报错，实际 %d", code)
		}
	})
	if !strings.Contains(output, "本来就没有安装") {
		t.Errorf("没装过时该说明白：%q", output)
	}
}

// status 要说清注册没注册。
func TestSchtasksBackendStatus(t *testing.T) {
	project := fakeRuntimeDir(t)
	runner := &fakeRunner{reply: func(args []string) (int, string) { return 1, "找不到" }}
	backend := &schtasksBackend{cfg: testConfig(project), run: runner.run}

	output := captureOutput(t, func() { backend.Status() })
	if !strings.Contains(output, "未注册") {
		t.Errorf("没注册时该说未注册：%q", output)
	}

	runner.reply = func(args []string) (int, string) { return 0, "任务存在" }
	output = captureOutput(t, func() { backend.Status() })
	if !strings.Contains(output, "已注册") {
		t.Errorf("注册之后该说已注册：%q", output)
	}
}

// print 要能看出当前时刻。
func TestSchtasksBackendPrintShowsConfiguredTimes(t *testing.T) {
	project := fakeRuntimeDir(t)
	cfg := testConfig(project)
	cfg.ScheduleAt = "07:40,18:50"
	backend := &schtasksBackend{cfg: cfg, run: (&fakeRunner{}).run}
	output := captureOutput(t, func() { backend.Print() })
	for _, want := range []string{"2020-01-01T07:40:00", "2020-01-01T18:50:00"} {
		if !strings.Contains(output, want) {
			t.Fatalf("print 里缺少 %s", want)
		}
	}
}

// --- 共用的前置检查 ---

// 运行目录里缺东西时不能装：装出来的任务指向不存在的文件更糟。
func TestBackendsRefuseIncompleteRuntimeDir(t *testing.T) {
	empty := t.TempDir()
	runner := &fakeRunner{}
	backends := []backend{
		&launchdBackend{cfg: testConfig(empty), run: runner.run},
		&systemdBackend{cfg: testConfig(empty), run: runner.run},
		&cronBackend{cfg: testConfig(empty), tab: &fakeCrontab{}},
		&schtasksBackend{cfg: testConfig(empty), run: runner.run},
	}
	for _, item := range backends {
		code := captureOutput(t, func() {
			if got := item.Install(); got != 1 {
				t.Errorf("%s：缺运行目录时该返回 1，实际 %d", item.Name(), got)
			}
		})
		if !strings.Contains(code, "运行目录里没有") {
			t.Errorf("%s：该说清缺什么，实际 %q", item.Name(), code)
		}
	}
}

// 后端名不能重样：用户要能分清用的是哪套机制。
func TestBackendNamesAreDistinct(t *testing.T) {
	names := map[string]bool{}
	for _, item := range []backend{
		&launchdBackend{},
		&systemdBackend{},
		&cronBackend{},
		&schtasksBackend{},
	} {
		name := item.Name()
		if name == "" {
			t.Error("后端名不能为空")
		}
		if names[name] {
			t.Errorf("后端名 %q 重样了", name)
		}
		names[name] = true
	}
}
