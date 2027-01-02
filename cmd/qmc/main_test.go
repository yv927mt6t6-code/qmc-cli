package main

import (
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"qmc-attendance/internal/config"
)

func TestParseFlagsReportsHelpRequest(t *testing.T) {
	// --help 不是参数错误，是「我要看用法」：调用方据此退出 0。
	flags, _ := newFlagSet("att auto")
	if _, err := parseFlags(flags, []string{"--help"}); !errors.Is(err, errHelp) {
		t.Fatalf("--help 应该返回 errHelp，实际 %v", err)
	}
	flags, _ = newFlagSet("att auto")
	if _, err := parseFlags(flags, []string{"-h"}); !errors.Is(err, errHelp) {
		t.Fatalf("-h 应该返回 errHelp，实际 %v", err)
	}
}

func TestReapplyReasonPresence(t *testing.T) {
	for _, item := range []struct {
		args   []string
		set    bool
		reason string
	}{
		{[]string{"--dry-run"}, false, ""},
		{[]string{"--submit"}, false, ""},
		{[]string{"--reason="}, true, ""},
		{[]string{"--reason", ""}, true, ""},
		{[]string{"--reason", "示例理由"}, true, "示例理由"},
	} {
		input := append([]string{"--date", "2026-01"}, item.args...)
		flags, set := newFlagSet("att request")
		rest, err := parseFlags(flags, input)
		options := set.options()
		if err != nil || len(rest) != 0 || !validReapplyArgs(input, flags, options) ||
			options.ReasonSet != item.set || options.Reason != item.reason {
			t.Fatal("需要区分省略、显式空值和指定理由")
		}
	}
}

func TestReapplyMonthlyArguments(t *testing.T) {
	valid := []string{"--date", "2026-01", "--reason", "示例理由"}
	for _, extra := range [][]string{nil, {"--dry-run"}, {"--submit"}, {"--submit", "--dry-run", "--json"}} {
		input := append(slices.Clone(valid), extra...)
		flags, set := newFlagSet("att request")
		rest, err := parseFlags(flags, input)
		options := set.options()
		if err != nil || len(rest) != 0 || !validReapplyArgs(input, flags, options) ||
			options.Submit != slices.Contains(extra, "--submit") || options.DryRun != slices.Contains(extra, "--dry-run") {
			t.Fatal("合法月度参数未通过解析")
		}
	}
	for _, extra := range [][]string{
		{"--submit", "unexpected"}, {"--submit", "--subimt"}, {"--submit", "--submit"},
		{"--submit", "--date=2026-02"}, {"--submit", "--time="}, {"--submit", "--preview=false"},
		{"--submit", "--shift", "上班"}, {"--submit", "--confirm"}, {"-submit"}, {"--submit=true"},
		{"--submit", "--dry-run=false"},
	} {
		input := append(slices.Clone(valid), extra...)
		flags, set := newFlagSet("att request")
		rest, err := parseFlags(flags, input)
		if err == nil && len(rest) == 0 && validReapplyArgs(input, flags, set.options()) {
			t.Fatal("误写、重复或混用单日参数不能触发提交")
		}
	}
	for _, input := range [][]string{
		{"--date", "2026-01", "--reason", "--dry-run", "--submit"},
		{"--date", "2026-01-01", "--reason", "示例", "--submit"},
	} {
		flags, set := newFlagSet("att request")
		if _, err := parseFlags(flags, input); err == nil && validReapplyArgs(input, flags, set.options()) {
			t.Fatal("单日或缺少理由时不能启用提交")
		}
	}
}

func TestParseFlagsStillRejectsUnknownFlag(t *testing.T) {
	flags, _ := newFlagSet("att auto")
	_, err := parseFlags(flags, []string{"--not-a-flag"})
	if err == nil {
		t.Fatal("未知参数应该报错")
	}
	if errors.Is(err, errHelp) {
		t.Fatal("未知参数不该被当成要看帮助")
	}
	if !strings.Contains(err.Error(), "flag provided but not defined") {
		t.Fatalf("错误信息里应保留标准库的措辞，实际 %v", err)
	}
}

func TestParseFlagsHandlesMixedOrder(t *testing.T) {
	newFlags := func() (*flag.FlagSet, *bool, *string) {
		flags := flag.NewFlagSet("test", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		dryRun := flags.Bool("dry-run", false, "")
		phone := flags.String("phone", "", "")
		return flags, dryRun, phone
	}

	// 位置参数在前、flag 在后（qmc att checkin --at 地点 --dry-run 这种用法）
	flags, dryRun, _ := newFlags()
	positional, err := parseFlags(flags, []string{"capture.har", "--dry-run"})
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if len(positional) != 1 || positional[0] != "capture.har" {
		t.Fatalf("位置参数解析错误: %v", positional)
	}
	if !*dryRun {
		t.Fatal("位置参数之后的 --dry-run 应该被解析到")
	}

	// flag 在前、位置参数在后
	flags, _, phone := newFlags()
	positional, err = parseFlags(flags, []string{"--phone", "13800000000", "capture.har"})
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if len(positional) != 1 || positional[0] != "capture.har" {
		t.Fatalf("位置参数解析错误: %v", positional)
	}
	if *phone != "13800000000" {
		t.Fatalf("带值的 flag 解析错误: %q", *phone)
	}
}

// captureOutput 抓一段标准输出（跑 run 时的）。
func captureOutput(t *testing.T, fn func()) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = writer
	fn()
	os.Stdout = original
	writer.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
	return string(data)
}

// captureError 抓一段标准错误。
func captureError(t *testing.T, fn func()) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stderr
	os.Stderr = writer
	fn()
	os.Stderr = original
	writer.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
	return string(data)
}

// emptyEnv 把 .env 指到一个空文件，让用例不碰真实凭据；
// 主目录与日志目录也一并指到临时目录，免得用例写到真实的 ~/.config/qmc 与日志目录。
func emptyEnv(t *testing.T) {
	t.Helper()
	// 配置加载还会合并进程环境，空文件本身挡不住宿主的账号和通知设置。
	for _, spec := range config.AllowedKeys {
		t.Setenv(spec.Key, "")
	}
	t.Setenv("NOTIFY_CHANNEL", "telegram")
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("# 空配置\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QMC_ENV_FILE", path)
	t.Setenv("QMC_PROJECT_DIR", filepath.Dir(path))
	t.Setenv("QMC_LOG_DIR", filepath.Join(dir, "logs"))
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

// run() 是能测的入口（main 只是 os.Exit(run(...))）。
// 用例都不碰网络。
func TestRunRejectsBadUsage(t *testing.T) {
	emptyEnv(t)
	for _, args := range [][]string{
		{"att", "auto", "dry-run"}, {"checkin", "dry-run"}, {"notify-test", "dry-run"}, {"mcp-serve", "read-only"}, {"urgent"},
		{"ticket-from-app", "--help"}, {"token-from-har", "--help"}, {"get", "--help"}, {"probe", "--help"},
	} {
		if code := run(args); code != 2 {
			t.Errorf("run(%v) 应拒绝错误参数或旧命令，实际退出码 %d", args, code)
		}
	}
	if code := run(nil); code != 2 {
		t.Errorf("没给子命令时该返回 2，实际 %d", code)
	}
	if code := run([]string{"不存在的子命令"}); code != 2 {
		t.Errorf("子命令写错时该返回 2，实际 %d", code)
	}
	if code := run([]string{"att", "auto", "--不存在的参数"}); code != 2 {
		t.Errorf("参数写错时该返回 2，实际 %d", code)
	}
}

// 要看用法与版本都返回 0。
func TestRunHelpAndVersionSucceed(t *testing.T) {
	emptyEnv(t)
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}} {
		if code := run(args); code != 0 {
			t.Errorf("run(%v) 该返回 0，实际 %d", args, code)
		}
	}
	if code := run([]string{"version"}); code != 0 {
		t.Errorf("version 该返回 0，实际 %d", code)
	}
}

// 子命令写错时要说错在哪；改过名的还要告诉新名字。
func TestRunUnknownCommandExplains(t *testing.T) {
	emptyEnv(t)
	output := captureError(t, func() {
		if code := run([]string{"完全不存在的命令"}); code != 2 {
			t.Errorf("该返回 2，实际 %d", code)
		}
	})
	if !strings.Contains(output, "未知子命令") {
		t.Errorf("该说清是哪个子命令不对：%q", output)
	}
	if !strings.Contains(output, "qmc --help") {
		t.Errorf("该告诉用户看哪里：%q", output)
	}

	renamed := captureError(t, func() {
		if code := run([]string{"query"}); code != 2 {
			t.Errorf("改过名的老命令该返回 2，实际 %d", code)
		}
	})
	if !strings.Contains(renamed, "改名叫 qmc att status 了") {
		t.Errorf("该告诉用户新名字是 att status：%q", renamed)
	}

	// 更早的老名字同样要指出新名字。
	for old, want := range map[string]string{"check": "att status", "locations": "att list", "points": "att list"} {
		output := captureError(t, func() {
			if code := run([]string{old}); code != 2 {
				t.Errorf("改过名的老命令 %s 该返回 2，实际 %d", old, code)
			}
		})
		if !strings.Contains(output, "改名叫 qmc "+want+" 了") {
			t.Errorf("该告诉用户 %s 的新名字是 %s：%q", old, want, output)
		}
	}
}

// 已经删掉的命令也要说清替代方案，别只说「未知子命令」。
func TestRunRemovedCommandExplains(t *testing.T) {
	emptyEnv(t)
	removed := captureError(t, func() {
		if code := run([]string{"submit"}); code != 2 {
			t.Errorf("删掉的命令该返回 2，实际 %d", code)
		}
	})
	if !strings.Contains(removed, "已经去掉") {
		t.Errorf("该说明命令已经去掉：%q", removed)
	}
	if !strings.Contains(removed, "checkin") {
		t.Errorf("该指出替代命令：%q", removed)
	}
}

// 没有 token 时 doctor 要说「未登录」，并把用户引到 qmc login。
func TestRunDoctorWithoutTokenSaysNotLoggedIn(t *testing.T) {
	emptyEnv(t)
	var code int
	output := captureOutput(t, func() {
		code = run([]string{"doctor"})
	})
	if code != 1 {
		t.Errorf("没有 token 时该返回 1，实际 %d", code)
	}
	if !strings.Contains(output, "未登录") {
		t.Errorf("该提示未登录：%q", output)
	}
	if !strings.Contains(output, "qmc login") {
		t.Errorf("该提示去登录：%q", output)
	}
}

// schedule 少了子命令要给用法提示。
func TestRunScheduleWithoutActionShowsUsage(t *testing.T) {
	emptyEnv(t)
	output := captureOutput(t, func() {
		if code := run([]string{"schedule"}); code != 2 {
			t.Errorf("该返回 2，实际 %d", code)
		}
	})
	if !strings.Contains(output, "qmc schedule install") {
		t.Errorf("该给出用法：%q", output)
	}
}

// captureBoth 同时抓标准输出与标准错误（各走各的管道）。
func captureBoth(t *testing.T, fn func()) (string, string) {
	t.Helper()
	outReader, outWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errReader, errWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	originalOut, originalErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outWriter, errWriter
	fn()
	os.Stdout, os.Stderr = originalOut, originalErr
	outWriter.Close()
	errWriter.Close()
	outData, err := io.ReadAll(outReader)
	if err != nil {
		t.Fatal(err)
	}
	errData, err := io.ReadAll(errReader)
	if err != nil {
		t.Fatal(err)
	}
	outReader.Close()
	errReader.Close()
	return string(outData), string(errData)
}

// att 分发：三条子命令都要真的走到各自的业务入口。
// 空配置下它们分别停在「未登录」和补卡的参数检查上，全程不联网、不碰真实凭据。
func TestRunAttDispatchesSubcommands(t *testing.T) {
	emptyEnv(t)
	for _, item := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"att", "status"}, 1, "登录"},
		{[]string{"att", "list"}, 1, "登录"},
		// 手动签到也要真的走到签到流程：空配置下停在「未登录」，不会提交任何记录。
		{[]string{"att", "checkin", "--dry-run"}, 1, "登录"},
		{[]string{"att", "request"}, 2, "缺少 --date"},
		// 单日模式走到补卡逻辑里才要表单定义：证明 --date/--shift 原样透传到了业务层。
		{[]string{"att", "request", "--date", "2026-01-15", "--shift", "上班"}, 2, "表单定义"},
	} {
		var code int
		out, errOut := captureBoth(t, func() { code = run(item.args) })
		if code != item.code {
			t.Errorf("run(%v) 该返回 %d，实际 %d（输出 %q%q）", item.args, item.code, code, out, errOut)
		}
		if !strings.Contains(out+errOut, item.want) {
			t.Errorf("run(%v) 的输出里该有 %q：%q%q", item.args, item.want, out, errOut)
		}
	}
}

// 裸 qmc att 与只带开关的 qmc att 仍然是月报，参数原样交给月报。
func TestRunAttWithoutSubcommandIsMonthlyReport(t *testing.T) {
	emptyEnv(t)
	for _, args := range [][]string{
		{"att"},
		{"att", "--json"},
		{"att", "--no-details"},
		{"att", "--month", "2026-11"},
		{"att", "--month", "2026-11", "--no-details", "--json"},
	} {
		var code int
		out, errOut := captureBoth(t, func() { code = run(args) })
		if code != 1 {
			t.Errorf("run(%v) 在空配置下该停在未登录（1），实际 %d（输出 %q%q）", args, code, out, errOut)
		}
		if !strings.Contains(out+errOut, "登录") {
			t.Errorf("run(%v) 该提示去登录：%q%q", args, out, errOut)
		}
	}
	// 月份写坏由月报自己报错（退出码 2），说明参数确实透传进了月报。
	var code int
	out, errOut := captureBoth(t, func() { code = run([]string{"att", "--month", "2026-13"}) })
	if code != 2 {
		t.Errorf("月份写坏该返回 2，实际 %d（输出 %q%q）", code, out, errOut)
	}
	if !strings.Contains(out+errOut, "YYYY-MM") {
		t.Errorf("该由月报报出月份格式：%q%q", out, errOut)
	}
}

// 未知子命令要报错，绝不能悄悄回退去查当月。
func TestRunAttRejectsUnknownSubcommand(t *testing.T) {
	emptyEnv(t)
	for _, args := range [][]string{
		{"att", "stauts"},
		{"att", "chekin"},
		{"att", "--json", "status"},
	} {
		var code int
		out, errOut := captureBoth(t, func() { code = run(args) })
		if code != 2 {
			t.Errorf("run(%v) 该返回 2，实际 %d（输出 %q%q）", args, code, out, errOut)
		}
		if !strings.Contains(errOut, "未知的 att 子命令") && !strings.Contains(errOut, "子命令要写在最前面") {
			t.Errorf("run(%v) 该说清是 att 的子命令写错了：%q", args, errOut)
		}
		// 月报真跑起来会把报告或「未登录」打到标准输出；报错时标准输出该是空的。
		if out != "" {
			t.Errorf("run(%v) 不该回退去跑月报（标准输出应为空）：%q", args, out)
		}
		if strings.Contains(out+errOut, "未登录") {
			t.Errorf("run(%v) 不该走进月报业务：%q%q", args, out, errOut)
		}
	}
}

// 无效输入：未知参数、位置参数、重复与混用的补卡参数都要挡住，退出码 2。
func TestRunAttRejectsInvalidInput(t *testing.T) {
	emptyEnv(t)
	for _, args := range [][]string{
		{"att", "--不存在的参数"},
		{"att", "status", "--不存在的参数"},
		{"att", "list", "--不存在的参数"},
		{"att", "list", "--at", "示例园区"},
		{"att", "request", "--不存在的参数"},
		{"att", "request", "多余的参数"},
		{"att", "request", "--submit"},
		{"att", "request", "--date", "2026-01", "--date", "2026-02"},
		{"att", "request", "--date", "2026-01", "--submit", "--shift", "上班"},
		{"att", "request", "--date", "2026-01-15", "--reason", "示例", "--submit"},
		{"att", "request", "--submit", "--date", "2026-01", "status"},
	} {
		var code int
		out, errOut := captureBoth(t, func() { code = run(args) })
		if code != 2 {
			t.Errorf("run(%v) 该返回 2，实际 %d（输出 %q%q）", args, code, out, errOut)
		}
	}
}

// qmc att --help 要同时给出月报用法和三个子命令。
func TestRunAttHelpListsMonthlyAndSubcommands(t *testing.T) {
	emptyEnv(t)
	for _, args := range [][]string{{"att", "--help"}, {"att", "-h"}, {"att", "help"}} {
		var code int
		out, errOut := captureBoth(t, func() { code = run(args) })
		if code != 0 {
			t.Errorf("run(%v) 该返回 0，实际 %d", args, code)
		}
		for _, want := range []string{"qmc att --month", "qmc att status", "qmc att list", "qmc att checkin", "qmc att request"} {
			if !strings.Contains(out+errOut, want) {
				t.Errorf("run(%v) 的帮助里该有 %q：%q%q", args, want, out, errOut)
			}
		}
	}
}

// 手动签到的老入口零副作用：不加载配置、不签到、不写任何文件。
func TestRunMovedCheckinEntryHasNoSideEffects(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("# 空配置\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QMC_ENV_FILE", envPath)
	t.Setenv("QMC_PROJECT_DIR", dir)
	t.Setenv("QMC_LOG_DIR", filepath.Join(dir, "logs"))
	t.Setenv("HOME", dir)
	before := dirEntries(t, dir)

	var code int
	out, errOut := captureBoth(t, func() { code = run([]string{"checkin", "--at", "示例园区"}) })
	if code != 2 {
		t.Errorf("老入口该返回 2，实际 %d（输出 %q%q）", code, out, errOut)
	}
	if !strings.Contains(errOut, "qmc att checkin") {
		t.Errorf("该提示新命令 qmc att checkin：%q", errOut)
	}
	if out != "" {
		t.Errorf("老入口不该有标准输出：%q", out)
	}
	if strings.Contains(errOut, "未登录") || strings.Contains(errOut, "签到") {
		t.Errorf("老入口不该走进签到流程：%q", errOut)
	}
	if after := dirEntries(t, dir); !slices.Equal(before, after) {
		t.Errorf("老入口不该留下文件：之前 %v，之后 %v", before, after)
	}
}

// dirEntries 列出目录里的条目名（排序后），用来对比「有没有留下文件」。
func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	return names
}

// qmc att auto 要真的走到完整流程：
// 空配置下它会停在「非工作日跳过」或「未登录」，但绝不是参数错误（2），
// 也绝不会提交任何考勤记录。
func TestRunAttAutoDispatches(t *testing.T) {
	emptyEnv(t)
	for _, args := range [][]string{
		{"att", "auto", "--dry-run", "--no-delay"},
		{"att", "auto", "--dry-run", "--no-delay", "--no-probe", "--verbose"},
	} {
		var code int
		out, errOut := captureBoth(t, func() { code = run(args) })
		if code == 2 {
			t.Errorf("run(%v) 不该是参数错误：%q%q", args, out, errOut)
		}
		if !strings.Contains(out+errOut, "量子密信命令行工具") {
			t.Errorf("run(%v) 该走进完整流程：%q%q", args, out, errOut)
		}
		if strings.Contains(out+errOut, "签到成功") {
			t.Errorf("run(%v) 不该真的签到：%q%q", args, out, errOut)
		}
	}
}

// 参数透传：att auto 的开关与默认值跟搬迁前完全一致。
func TestAttAutoFlagsUnchanged(t *testing.T) {
	flags, set := newFlagSet("att auto")
	rest, err := parseFlags(flags, []string{"--dry-run", "--no-delay", "--no-probe", "--verbose"})
	options := set.options()
	if err != nil || len(rest) != 0 {
		t.Fatalf("att auto 的参数该原样解析：%v %v", rest, err)
	}
	if !options.DryRun || !options.NoDelay || !options.NoProbe {
		t.Errorf("开关该原样透传：%+v", options)
	}
	_, set = newFlagSet("att auto")
	options = set.options()
	if options.DryRun || options.NoDelay || options.NoProbe {
		t.Errorf("默认值该都是 false：%+v", options)
	}
}

// mcp-serve 的协议帧走标准输出，其余一律走标准错误：
// 坏配置的报错也必须改道 stderr，不得污染 stdout（审查报告 16）。
func TestMCPServeBrokenConfigKeepsStdoutClean(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("1 行不是键值对\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QMC_ENV_FILE", path)
	t.Setenv("QMC_PROJECT_DIR", dir)
	t.Setenv("QMC_LOG_DIR", filepath.Join(dir, "logs"))
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	var code int
	stdout, stderr := captureBoth(t, func() { code = run([]string{"mcp-serve", "--read-only"}) })
	if code != 1 {
		t.Errorf("坏配置该返回 1，实际 %d", code)
	}
	if stdout != "" {
		t.Errorf("坏配置的报错不许进 stdout：%q", stdout)
	}
	if !strings.Contains(stderr, "加载配置失败") {
		t.Errorf("报错该落在 stderr：%q", stderr)
	}
}
