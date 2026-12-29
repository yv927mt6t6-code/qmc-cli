package schedule

import (
	"fmt"
	"howett.net/plist"
	"os"
	"path/filepath"
	"qmc-attendance/internal/clock"
	"strings"
	"testing"
)

// fakePID 是测试里用的假进程号，不是这台机器上的真实 PID。
const fakePID = 4242

// runningListOutput 是「任务正在运行」时 launchctl list 的输出。
func runningListOutput() string {
	return fmt.Sprintf("%d\t0\t%s", fakePID, taskLabel)
}

// idleListOutput 是「任务没在跑」时 launchctl list 的输出。
func idleListOutput() string {
	return "-\t0\t" + taskLabel
}

// fakeListRunner 造一个只会回答 `launchctl list` 的假 runner，
// 其它命令一律成功返回。
func fakeListRunner(output string) *fakeRunner {
	return &fakeRunner{reply: func(args []string) (int, string) {
		if len(args) > 0 && args[0] == "list" {
			return 0, output
		}
		return 0, ""
	}}
}

// launchd 的 plist 写出再读回，触发时刻要一模一样。
func TestLaunchdPlistRoundTrip(t *testing.T) {
	dir := t.TempDir()
	triggers := []clock.Clock{{Hour: 8, Minute: 15}, {Hour: 19, Minute: 20}}
	blob, err := buildLaunchdPlist(dir, dir, triggers)
	if err != nil {
		t.Fatalf("buildLaunchdPlist: %v", err)
	}
	var document launchdPlist
	if _, err := plist.Unmarshal([]byte(blob), &document); err != nil {
		t.Fatal(err)
	}
	path := ":" + document.EnvironmentVariables["PATH"] + ":"
	for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"} {
		if !strings.Contains(path, ":"+dir+":") {
			t.Errorf("launchd PATH 缺少 %s", dir)
		}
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
	if !strings.Contains(blob, "<string>att</string>") || !strings.Contains(blob, "<string>auto</string>") {
		t.Fatalf("plist 里没有 att auto 子命令:\n%s", blob)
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
		ProgramArguments: []string{binary, "att", "auto"},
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

// launchctl list 的输出要能读出进程号：数字是正在跑，「-」是没在跑。
func TestParseLaunchdPID(t *testing.T) {
	cases := []struct {
		name   string
		output string
		want   int
	}{
		{name: "正在运行", output: runningListOutput(), want: fakePID},
		{name: "没有运行", output: idleListOutput(), want: 0},
		{name: "空输出", output: "", want: 0},
		{name: "看不懂的输出", output: "Could not find service", want: 0},
		{
			name:   "多行里挑本任务那行",
			output: "111\t0\tcom.example.other\n" + runningListOutput(),
			want:   fakePID,
		},
		{
			name:   "本任务那行没在跑",
			output: "111\t0\tcom.example.other\n" + idleListOutput(),
			want:   0,
		},
	}
	for _, item := range cases {
		if got := parseLaunchdPID(item.output); got != item.want {
			t.Errorf("%s：parseLaunchdPID = %d，应为 %d", item.name, got, item.want)
		}
	}
}

// 任务正在跑的时候装：只写盘不重载。重载会杀掉正在等签到时刻的进程。
func TestLaunchdInstallSkipsReloadWhileRunning(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	runner := fakeListRunner(runningListOutput())
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}

	var code int
	output := captureOutput(t, func() { code = backend.Install() })
	if code != 0 {
		t.Fatalf("只写盘也算成功，实际 %d：%q", code, output)
	}
	if runner.called("bootout") || runner.called("bootstrap") {
		t.Fatalf("正在运行时不该重载，实际调用：%v", runner.calls)
	}
	if !fileExists(launchdPlistPath(home)) {
		t.Fatal("配置该照常写盘")
	}
	if !strings.Contains(output, fmt.Sprintf("定时任务正在运行（PID %d）", fakePID)) {
		t.Fatalf("该说明任务正在运行：%q", output)
	}
	if !strings.Contains(output, "已更新配置但没有重载") {
		t.Fatalf("该说明没有重载：%q", output)
	}
	if !strings.Contains(output, "等这次跑完后再执行一次 qmc schedule install") {
		t.Fatalf("该说明什么时候再装一次：%q", output)
	}
}

// --force 是逃生口：正在跑也照旧重载，但要说明会打断当前这次运行。
func TestLaunchdInstallForceReloadsWhileRunning(t *testing.T) {
	fakeHome(t)
	project := fakeRuntimeDir(t)
	runner := fakeListRunner(runningListOutput())
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run, force: true}

	var code int
	output := captureOutput(t, func() { code = backend.Install() })
	if code != 0 {
		t.Fatalf("强制重载该成功，实际 %d：%q", code, output)
	}
	if !runner.called("bootout") || !runner.called("bootstrap") {
		t.Fatalf("--force 该照旧重载，实际调用：%v", runner.calls)
	}
	if !strings.Contains(output, "--force") {
		t.Fatalf("该说明是 --force 触发的：%q", output)
	}
	if !strings.Contains(output, "会打断") {
		t.Fatalf("该说明会打断当前这次运行：%q", output)
	}
}

// 任务没在跑的时候装：照旧写盘加重载。
func TestLaunchdInstallReloadsWhenNotRunning(t *testing.T) {
	fakeHome(t)
	project := fakeRuntimeDir(t)
	runner := fakeListRunner(idleListOutput())
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}

	output := captureOutput(t, func() { backend.Install() })
	if !runner.called("bootout") || !runner.called("bootstrap") {
		t.Fatalf("没在跑时该照旧重载，实际调用：%v", runner.calls)
	}
	if strings.Contains(output, "正在运行") {
		t.Fatalf("没在跑时不该说正在运行：%q", output)
	}
}

// 任务正在跑的时候卸载：默认不卸载，等它跑完。
func TestLaunchdUninstallKeepsTaskWhileRunning(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	target := launchdPlistPath(home)
	writeLaunchdPlistForTest(t, target, runtimeBinary(project), project)
	runner := fakeListRunner(runningListOutput())
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}

	var code int
	output := captureOutput(t, func() { code = backend.Uninstall() })
	if code != 0 {
		t.Fatalf("按预期跳过不该报错，实际 %d：%q", code, output)
	}
	if runner.called("bootout") {
		t.Fatalf("正在运行时不该卸载，实际调用：%v", runner.calls)
	}
	if !fileExists(target) {
		t.Fatal("任务该留着没删")
	}
	if !strings.Contains(output, "没有卸载") {
		t.Fatalf("该说明没有卸载：%q", output)
	}
	if !strings.Contains(output, fmt.Sprintf("PID %d", fakePID)) {
		t.Fatalf("该说明是哪个进程在跑：%q", output)
	}
}

// --force 才强制卸载正在跑的任务。
func TestLaunchdUninstallForceRemovesWhileRunning(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	target := launchdPlistPath(home)
	writeLaunchdPlistForTest(t, target, runtimeBinary(project), project)
	runner := fakeListRunner(runningListOutput())
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run, force: true}

	var code int
	output := captureOutput(t, func() { code = backend.Uninstall() })
	if code != 0 {
		t.Fatalf("强制卸载该成功，实际 %d：%q", code, output)
	}
	if !runner.called("bootout") {
		t.Fatalf("--force 该照旧卸载，实际调用：%v", runner.calls)
	}
	if fileExists(target) {
		t.Fatal("plist 该被删掉")
	}
	if !strings.Contains(output, "--force") {
		t.Fatalf("该说明是 --force 触发的：%q", output)
	}
}

// status 要说清任务此刻在不在跑：在跑就带上进程号。
func TestLaunchdStatusShowsRunningPID(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	writeLaunchdPlistForTest(t, launchdPlistPath(home), runtimeBinary(project), project)
	runner := fakeListRunner(runningListOutput())
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}

	output := captureOutput(t, func() { backend.Status() })
	if !strings.Contains(output, fmt.Sprintf("运行状态: 运行中（PID %d）", fakePID)) {
		t.Fatalf("该显示运行中的进程号：%q", output)
	}
}

// 任务没在跑时 status 显示「未运行」。
func TestLaunchdStatusShowsNotRunning(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	writeLaunchdPlistForTest(t, launchdPlistPath(home), runtimeBinary(project), project)
	runner := fakeListRunner(idleListOutput())
	backend := &launchdBackend{cfg: testConfig(project), run: runner.run}

	output := captureOutput(t, func() { backend.Status() })
	if !strings.Contains(output, "运行状态: 未运行") {
		t.Fatalf("该显示未运行：%q", output)
	}
}
