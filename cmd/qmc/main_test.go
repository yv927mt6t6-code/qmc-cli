package main

import (
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"qmc-attendance/internal/schedule"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestParseFlagsReportsHelpRequest(t *testing.T) {
	// --help 不是参数错误，是「我要看用法」：调用方据此退出 0。
	flags, _ := newFlagSet("auto")
	if _, err := parseFlags(flags, []string{"--help"}); !errors.Is(err, errHelp) {
		t.Fatalf("--help 应该返回 errHelp，实际 %v", err)
	}
	flags, _ = newFlagSet("auto")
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
		flags, set := newFlagSet("reapply")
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
		flags, set := newFlagSet("reapply")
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
		flags, set := newFlagSet("reapply")
		rest, err := parseFlags(flags, input)
		if err == nil && len(rest) == 0 && validReapplyArgs(input, flags, set.options()) {
			t.Fatal("误写、重复或混用单日参数不能触发提交")
		}
	}
	for _, input := range [][]string{
		{"--date", "2026-01", "--reason", "--dry-run", "--submit"},
		{"--date", "2026-01-01", "--reason", "示例", "--submit"},
	} {
		flags, set := newFlagSet("reapply")
		if _, err := parseFlags(flags, input); err == nil && validReapplyArgs(input, flags, set.options()) {
			t.Fatal("单日或缺少理由时不能启用提交")
		}
	}
}

func TestParseFlagsStillRejectsUnknownFlag(t *testing.T) {
	flags, _ := newFlagSet("auto")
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

func TestKnownCommandsMatchDocumentedCommands(t *testing.T) {
	known := map[string]bool{}
	for _, command := range knownCommands {
		if known[command] {
			t.Errorf("knownCommands 里 %s 重复了", command)
		}
		known[command] = true
	}
	for command := range documentedCommands {
		if !known[command] {
			t.Errorf("knownCommands 里少了 %s", command)
		}
	}
	if !known["version"] {
		t.Error("knownCommands 里少了 version")
	}
}

func TestCommandUsageListsCommandFlags(t *testing.T) {
	var builder strings.Builder
	flags, _ := newFlagSet("auto")
	commandUsageTo(&builder, "auto", flags)
	text := builder.String()
	for _, name := range documentedCommands["auto"] {
		if !strings.Contains(text, "--"+name) {
			t.Errorf("qmc auto 的参数说明里没有 --%s", name)
		}
	}
	if !strings.Contains(text, "qmc auto") {
		t.Error("参数说明里应该写明是哪个子命令")
	}
}

// TestUsageHasSingleCommandForLocations 考勤点只能有一个入口：
// `qmc points` → `qmc locations` → `qmc list`，老名字不该再出现在用法里。
func TestUsageHasSingleCommandForLocations(t *testing.T) {
	var builder strings.Builder
	usageTo(&builder)
	text := builder.String()
	if strings.Contains(text, "get locations") {
		t.Error("usage 里不该再有 qmc get locations（已合并进 qmc points）")
	}
	if strings.Contains(text, "qmc points") {
		t.Error("usage 里不该再有 qmc points（已改名成 qmc list）")
	}
	if strings.Contains(text, "qmc locations") {
		t.Error("usage 里不该再有 qmc locations（已改名成 qmc list）")
	}
	if !strings.Contains(text, "qmc list") {
		t.Error("usage 里应该有 qmc list")
	}
}

// TestRemovedCommandsStayRemoved 已经删掉的命令别再回来。
func TestRemovedCommandsStayRemoved(t *testing.T) {
	for _, command := range []string{"ticket-from-app", "token-from-har", "get", "submit", "probe"} {
		if isKnownCommand(command) {
			t.Errorf("qmc %s 已删除，不该再被当成子命令", command)
		}
	}
}

// TestUsageHasSingleCommandForRecords 今日签到记录只能有一个入口：
// `qmc query` → `qmc check` → `qmc status`，老名字不该再出现在用法里。
func TestUsageHasSingleCommandForRecords(t *testing.T) {
	var builder strings.Builder
	usageTo(&builder)
	text := builder.String()
	if strings.Contains(text, "get checkin") {
		t.Error("usage 里不该再有 qmc get checkin（已合并进 qmc status）")
	}
	if strings.Contains(text, "qmc query") {
		t.Error("usage 里不该再有 qmc query（已改名成 qmc status）")
	}
	if strings.Contains(text, "qmc check ") {
		t.Error("usage 里不该再有 qmc check（已改名成 qmc status）")
	}
	if !strings.Contains(text, "qmc status") {
		t.Error("usage 里应该有 qmc status")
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

	// 位置参数在前、flag 在后（qmc checkin --at 地点 --dry-run 这种用法）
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

// documentedCommands 是 docs/使用说明.md 里列出的命令，
// 连同它们用到的 flag。改了 CLI 就要同步这里。
var documentedCommands = map[string][]string{
	"auto":        {"dry-run", "no-delay", "no-probe", "verbose"},
	"attendance":  {"month", "no-details", "json", "no-probe", "verbose"},
	"doctor":      {"dry-run", "no-probe", "json", "verbose"},
	"status":      {"dry-run", "no-probe", "json", "verbose"},
	"notify-test": {"dry-run", "no-probe", "json", "verbose"},
	"login":       {"user", "phone", "pass", "pass-stdin", "verbose"},
	"checkin":     {"at", "dry-run", "verbose"},
	"list":        {"json", "no-probe", "use", "verbose"},
	"contacts":    {"dept", "search", "lookup-phone", "recursive", "refresh", "json", "show-phone", "sync-phones", "verbose"},
	"reapply":     {"date", "shift", "time", "reason", "form-model", "fetch-form", "preview", "process-code", "node-dtos", "confirm", "submit", "dry-run", "json", "verbose"},
	"configs":     {"json", "set", "show-secrets", "verbose"},
	"mcp-serve":   {"read-only", "verbose"},
	"schedule":    {"at", "force", "verbose"},
	"web-serve":   {"addr", "verbose"},
}

func TestDocumentedCommandsAcceptTheirFlags(t *testing.T) {
	for command, expected := range documentedCommands {
		flags, _ := newFlagSet(command)
		for _, name := range expected {
			if flags.Lookup(name) == nil {
				t.Errorf("qmc %s 缺少 --%s", command, name)
			}
		}
	}
}

func TestFlagsAreScopedPerCommand(t *testing.T) {
	// 每个子命令只暴露自己用得到的 flag：
	// `qmc list --help` 里不该冒出 `--at` 这种无关参数。
	for command := range documentedCommands {
		flags, _ := newFlagSet(command)
		allowed := documentedCommands[command]
		flags.VisitAll(func(item *flag.Flag) {
			if !slices.Contains(allowed, item.Name) {
				t.Errorf("qmc %s 多注册了 --%s", command, item.Name)
			}
		})
	}
}

// usageDoc 是命令清单的文档位置（相对本包）。
const usageDoc = "../../docs/使用说明.md"

// docCommandPattern 匹配文档里的命令行：`qmc <子命令> [--flag ...]`。
// 子命令名必须以小写字母开头，`qmc --help` 这类开关不算子命令。
var docCommandPattern = regexp.MustCompile("`qmc ([a-z][a-z-]*)([^`]*)`")

// docFlagPattern 匹配命令行里的 --flag。
var docFlagPattern = regexp.MustCompile(`--([a-z-]+)`)

// TestUsageDocMatchesImplementation 保证文档里的命令清单与实现一致：
// 文档写了但实现没有、实现有但文档没写，都要报错。
func TestUsageDocMatchesImplementation(t *testing.T) {
	content, err := os.ReadFile(usageDoc)
	if err != nil {
		t.Skipf("读不到 %s：%v", usageDoc, err)
	}
	// 表格区（子命令速查）才是命令清单；正文里的顺带提及不算。
	table := extractCommandTable(string(content))
	documented := map[string][]string{}
	for _, match := range docCommandPattern.FindAllStringSubmatch(table, -1) {
		command := match[1]
		var names []string
		for _, flagMatch := range docFlagPattern.FindAllStringSubmatch(match[2], -1) {
			names = append(names, flagMatch[1])
		}
		documented[command] = append(documented[command], names...)
	}
	if len(documented) == 0 {
		t.Fatalf("%s 里没找到任何 qmc 命令行", usageDoc)
	}

	// 文档里的每条命令：子命令存在、flag 都注册过。
	for command, names := range documented {
		flags, _ := newFlagSet(command)
		for _, name := range names {
			if flags.Lookup(name) == nil {
				t.Errorf("文档写了 `qmc %s --%s`，但 %s 没有这个参数", command, name, command)
			}
		}
	}

	// 实现里的每条命令：文档里也要提到。
	for command := range documentedCommands {
		if _, ok := documented[command]; !ok {
			t.Errorf("%s 没有写 `qmc %s`", usageDoc, command)
		}
	}
	if _, ok := documented["version"]; !ok {
		t.Errorf("%s 没有写 `qmc version`", usageDoc)
	}
}

// TestUsageDocHasNoUnknownCommands 防止文档里出现实现里没有的命令。
func TestUsageDocHasNoUnknownCommands(t *testing.T) {
	content, err := os.ReadFile(usageDoc)
	if err != nil {
		t.Skipf("读不到 %s：%v", usageDoc, err)
	}
	known := map[string]bool{"version": true, "help": true}
	for command := range documentedCommands {
		known[command] = true
	}
	for _, match := range docCommandPattern.FindAllStringSubmatch(extractCommandTable(string(content)), -1) {
		command := match[1]
		if !known[command] {
			t.Errorf("%s 写了不存在的子命令 `qmc %s`", usageDoc, command)
		}
	}
}

// extractCommandTable 取出「子命令速查」那一节的表格正文。
func extractCommandTable(content string) string {
	const heading = "## 7. 附：子命令速查"
	start := strings.Index(content, heading)
	if start < 0 {
		return content
	}
	rest := content[start+len(heading):]
	if end := strings.Index(rest, "\n## "); end >= 0 {
		rest = rest[:end]
	}
	return rest
}

// TestUsageTextListsAllCommands 二进制里的 usage 也要列全子命令。
func TestUsageTextListsAllCommands(t *testing.T) {
	var builder strings.Builder
	usageTo(&builder)
	text := builder.String()
	for command := range documentedCommands {
		if !strings.Contains(text, "qmc "+command) {
			t.Errorf("usage 里没有 qmc %s", command)
		}
	}
	if !strings.Contains(text, "qmc version") {
		t.Error("usage 里没有 qmc version")
	}
}

// 用法里的 schedule 说明要跟当前平台的后端对得上：
// 子命令给全，还要写清本机用的是哪个后端。
func TestScheduleUsageLineMatchesPlatform(t *testing.T) {
	line := scheduleUsageLine()
	if !strings.Contains(line, "qmc schedule install|status|uninstall|print") {
		t.Errorf("用法该给出完整子命令：%q", line)
	}
	if !strings.Contains(line, schedule.BackendName()) {
		t.Errorf("用法该说明本机后端（%s）：%q", schedule.BackendName(), line)
	}
}

// 用法里 schedule 那一行要跟平台对上，不能两个平台说两套。
func TestUsageScheduleLineFollowsPlatform(t *testing.T) {
	var builder strings.Builder
	usageTo(&builder)
	text := builder.String()
	want := scheduleUsageLine()
	if !strings.Contains(text, want) {
		t.Errorf("用法里的 schedule 那一行应是 %q，实际输出:\n%s", want, text)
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

// emptyEnv 把 .env 指到一个空文件，让用例不碰真实凭据。
func emptyEnv(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("# 空配置\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QMC_ENV_FILE", path)
	t.Setenv("QMC_PROJECT_DIR", filepath.Dir(path))
}

// run() 是能测的入口（main 只是 os.Exit(run(...))）。
// 用例都不碰网络。
func TestRunRejectsBadUsage(t *testing.T) {
	emptyEnv(t)
	for _, args := range [][]string{{"auto", "dry-run"}, {"checkin", "dry-run"}, {"notify-test", "dry-run"}, {"mcp-serve", "read-only"}, {"urgent"}} {
		if code := run(args); code != 2 {
			t.Fatal("不应忽略错误参数")
		}
	}
	if code := run(nil); code != 2 {
		t.Errorf("没给子命令时该返回 2，实际 %d", code)
	}
	if code := run([]string{"不存在的子命令"}); code != 2 {
		t.Errorf("子命令写错时该返回 2，实际 %d", code)
	}
	if code := run([]string{"auto", "--不存在的参数"}); code != 2 {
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
	if !strings.Contains(renamed, "改名叫 qmc status 了") {
		t.Errorf("该告诉用户新名字是 status：%q", renamed)
	}

	// locations / check 也改过名了，老名字同样要指出新名字。
	for old, want := range map[string]string{"check": "status", "locations": "list"} {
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

// 子命令的 --help 也返回 0。
func TestRunCommandHelpSucceeds(t *testing.T) {
	emptyEnv(t)
	for _, command := range knownCommands {
		if code := run([]string{command, "--help"}); code != 0 {
			t.Errorf("qmc %s --help 该返回 0，实际 %d", command, code)
		}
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
