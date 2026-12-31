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

func TestKnownCommandsMatchDocumentedCommands(t *testing.T) {
	known := map[string]bool{}
	for _, command := range knownCommands {
		if known[command] {
			t.Errorf("knownCommands 里 %s 重复了", command)
		}
		known[command] = true
	}
	for command := range documentedCommands {
		// qmc att 底下还挂着一层：文档里的 `qmc att <子命令>` 不是顶层子命令。
		if sub, ok := strings.CutPrefix(command, "att "); ok {
			if !isKnownAttCommand(sub) {
				t.Errorf("attCommands 里少了 %s", sub)
			}
			continue
		}
		// qmc oa 底下同样挂着一层。
		if sub, ok := strings.CutPrefix(command, "oa "); ok {
			if !isKnownOACommand(sub) {
				t.Errorf("oaCommands 里少了 %s", sub)
			}
			continue
		}
		if !known[command] {
			t.Errorf("knownCommands 里少了 %s", command)
		}
	}
	if !known["att"] {
		t.Error("knownCommands 里少了 att")
	}
	if !known["version"] {
		t.Error("knownCommands 里少了 version")
	}
}

func TestCommandUsageListsCommandFlags(t *testing.T) {
	var builder strings.Builder
	flags, _ := newFlagSet("att auto")
	commandUsageTo(&builder, "att auto", flags)
	text := builder.String()
	for _, name := range documentedCommands["att auto"] {
		if !strings.Contains(text, "--"+name) {
			t.Errorf("qmc att auto 的参数说明里没有 --%s", name)
		}
	}
	if !strings.Contains(text, "qmc att auto") {
		t.Error("参数说明里应该写明是哪个子命令")
	}
}

// TestUsageHasSingleCommandForLocations 考勤点只能有一个入口：
// `qmc points` → `qmc locations` → `qmc list` → `qmc att list`，老名字不该再出现在用法里。
func TestUsageHasSingleCommandForLocations(t *testing.T) {
	var builder strings.Builder
	usageTo(&builder)
	text := builder.String()
	if strings.Contains(text, "get locations") {
		t.Error("usage 里不该再有 qmc get locations（已合并进 qmc points）")
	}
	if strings.Contains(text, "qmc points") {
		t.Error("usage 里不该再有 qmc points（已改名成 qmc att list）")
	}
	if strings.Contains(text, "qmc locations") {
		t.Error("usage 里不该再有 qmc locations（已改名成 qmc att list）")
	}
	if strings.Contains(text, "qmc list") {
		t.Error("usage 里不该再有 qmc list（已搬成 qmc att list）")
	}
	if !strings.Contains(text, "qmc att list") {
		t.Error("usage 里应该有 qmc att list")
	}
}

// TestRemovedCommandsStayRemoved 已经删掉或搬走的命令别再回来。
func TestRemovedCommandsStayRemoved(t *testing.T) {
	for _, command := range []string{"ticket-from-app", "token-from-har", "get", "submit", "probe", "status", "list", "reapply", "checkin"} {
		if isKnownCommand(command) {
			t.Errorf("qmc %s 已删除，不该再被当成子命令", command)
		}
	}
}

// TestUsageHasSingleCommandForRecords 今日签到记录只能有一个入口：
// `qmc query` → `qmc check` → `qmc status` → `qmc att status`，老名字不该再出现在用法里。
func TestUsageHasSingleCommandForRecords(t *testing.T) {
	var builder strings.Builder
	usageTo(&builder)
	text := builder.String()
	if strings.Contains(text, "get checkin") {
		t.Error("usage 里不该再有 qmc get checkin（已合并进 qmc status）")
	}
	if strings.Contains(text, "qmc query") {
		t.Error("usage 里不该再有 qmc query（已改名成 qmc att status）")
	}
	if strings.Contains(text, "qmc check ") {
		t.Error("usage 里不该再有 qmc check（已改名成 qmc att status）")
	}
	if strings.Contains(text, "qmc status") {
		t.Error("usage 里不该再有 qmc status（已搬成 qmc att status）")
	}
	if !strings.Contains(text, "qmc att status") {
		t.Error("usage 里应该有 qmc att status")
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

// documentedCommands 是 docs/使用说明.md 里列出的命令，
// 连同它们用到的 flag。改了 CLI 就要同步这里。
var documentedCommands = map[string][]string{
	"att auto":            {"dry-run", "no-delay", "no-probe", "verbose"},
	"att":                 {"month", "no-details", "json", "no-probe", "verbose"},
	"doctor":              {"dry-run", "no-probe", "json", "verbose"},
	"att status":          {"dry-run", "no-probe", "json", "verbose"},
	"notify-test":         {"dry-run", "no-probe", "json", "verbose"},
	"login":               {"user", "phone", "pass", "pass-stdin", "verbose"},
	"att checkin":         {"at", "dry-run", "verbose"},
	"att list":            {"json", "no-probe", "use", "verbose"},
	"att history":         {"days", "json", "no-probe", "verbose"},
	"att leave":           {"month", "json", "no-probe", "verbose"},
	"att corrected":       {"month", "json", "no-probe", "verbose"},
	"att trip":            {"month", "json", "no-probe", "verbose"},
	"att outing":          {"month", "field", "json", "no-probe", "verbose"},
	"contacts":            {"dept", "search", "lookup-phone", "recursive", "refresh", "overwrite-own-id", "json", "show-phone", "sync-phones", "status", "diff", "cache", "confirm-clear", "verbose"},
	"oa count":            {"json", "verbose"},
	"oa list":             {"type", "page", "size", "title", "json", "verbose"},
	"oa detail":           {"form-inst-id", "form-key", "json", "verbose"},
	"oa flow":             {"process-instance-id", "json", "verbose"},
	"att anomalies":       {"month", "days", "json", "no-probe", "verbose"},
	"att report":          {"month", "week", "year", "compare", "deduct", "json", "no-probe", "verbose"},
	"att calendar":        {"month", "no-color", "json", "no-probe", "verbose"},
	"att export":          {"month", "days", "week", "year", "format", "no-probe", "verbose"},
	"att request":         {"date", "shift", "time", "reason", "form-model", "fetch-form", "preview", "process-code", "node-dtos", "confirm", "submit", "dry-run", "json", "verbose"},
	"att reapply-limits":  {"json", "no-probe", "verbose"},
	"att applications":    {"date", "json", "no-probe", "verbose"},
	"att reminder-config": {"json", "no-probe", "verbose"},
	"configs":             {"json", "set", "show-secrets", "verbose"},
	"mcp-serve":           {"read-only", "verbose"},
	"schedule":            {"at", "force", "days", "json", "last", "failed", "today", "tomorrow", "from", "to", "shift", "reason", "verbose"},
	"web-serve":           {"addr", "verbose"},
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
	// `qmc att list --help` 里不该冒出 `--at` 这种无关参数。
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
		command, rest := docCommandOf(t, match[1], match[2])
		if command == "" {
			continue
		}
		var names []string
		for _, flagMatch := range docFlagPattern.FindAllStringSubmatch(rest, -1) {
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
		command, _ := docCommandOf(t, match[1], match[2])
		if command == "" {
			continue
		}
		if !known[command] {
			t.Errorf("%s 写了不存在的子命令 `qmc %s`", usageDoc, command)
		}
	}
}

// docCommandOf 把文档里的一条命令行拆成（命令名, 参数部分）。
// qmc att 是两层命令：文档里写成 `qmc att <子命令> ...`，
// 拆的时候要把子命令并进命令名，后面才能跟实现的 flag 集合对上；
// 裸 `qmc att` 和只带开关的 `qmc att --month ...` 是月报，命令名就是 att。
func docCommandOf(t *testing.T, head, rest string) (string, string) {
	t.Helper()
	switch head {
	case "att":
		fields := strings.Fields(rest)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "-") {
			return "att", rest
		}
		if !isKnownAttCommand(fields[0]) {
			t.Errorf("%s 写了 `qmc att`，但后面不是已知子命令：%q", usageDoc, rest)
			return "", ""
		}
		return "att " + fields[0], strings.Join(fields[1:], " ")
	case "oa":
		fields := strings.Fields(rest)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "-") {
			return "oa", rest
		}
		if !isKnownOACommand(fields[0]) {
			t.Errorf("%s 写了 `qmc oa`，但后面不是已知子命令：%q", usageDoc, rest)
			return "", ""
		}
		return "oa " + fields[0], strings.Join(fields[1:], " ")
	}
	return head, rest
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
	if !strings.Contains(line, "qmc schedule install|status|uninstall|check|print") {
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

// emptyEnv 把 .env 指到一个空文件，让用例不碰真实凭据；
// 主目录与日志目录也一并指到临时目录，免得用例写到真实的 ~/.config/qmc 与日志目录。
func emptyEnv(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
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
	for _, args := range [][]string{{"att", "auto", "dry-run"}, {"checkin", "dry-run"}, {"notify-test", "dry-run"}, {"mcp-serve", "read-only"}, {"urgent"}} {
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

	// locations / check 也改过名了，老名字同样要指出新名字。
	for old, want := range map[string]string{"check": "att status", "locations": "att list"} {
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
	// att 底下的子命令也要能看自己的参数说明。
	for _, sub := range attCommands {
		if code := run([]string{"att", sub, "--help"}); code != 0 {
			t.Errorf("qmc att %s --help 该返回 0，实际 %d", sub, code)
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

// 搬走的老入口不再执行业务：只提示新命令，退出码 2。
func TestRunMovedCommandsOnlyHint(t *testing.T) {
	emptyEnv(t)
	for old, moved := range map[string]string{
		"status":     "att status",
		"list":       "att list",
		"reapply":    "att request",
		"checkin":    "att checkin",
		"attendance": "att",
	} {
		for _, args := range [][]string{
			{old},
			{old, "--json"},
			{old, "--submit", "--date", "2026-01"},
			{old, "--month", "2026-11"},
		} {
			var code int
			out, errOut := captureBoth(t, func() { code = run(args) })
			if code != 2 {
				t.Errorf("run(%v) 该返回 2，实际 %d（输出 %q%q）", args, code, out, errOut)
			}
			if !strings.Contains(errOut, "qmc "+moved) {
				t.Errorf("run(%v) 该提示新命令 qmc %s：%q", args, moved, errOut)
			}
			for _, business := range []string{"未登录", "个人月度考勤统计", "补卡申请"} {
				if strings.Contains(out+errOut, business) {
					t.Errorf("run(%v) 不该执行业务（出现了 %q）：%q%q", args, business, out, errOut)
				}
			}
		}
	}
}

// 参数透传：att 下注册的 flag 与默认值跟搬迁前完全一致。
func TestAttFlagsMatchMovedCommands(t *testing.T) {
	expected := map[string]map[string]string{
		"att": {
			"month": "", "no-details": "false", "json": "false", "no-probe": "false", "verbose": "false",
		},
		"att status": {
			"dry-run": "false", "no-probe": "false", "json": "false", "verbose": "false",
		},
		"att list": {
			"json": "false", "no-probe": "false", "use": "", "verbose": "false",
		},
		"att checkin": {
			"at": "", "dry-run": "false", "verbose": "false",
		},
		"att request": {
			"date": "", "shift": "", "time": "", "reason": "", "form-model": "",
			"fetch-form": "false", "preview": "false", "process-code": "", "node-dtos": "",
			"confirm": "false", "submit": "false", "dry-run": "false", "json": "false", "verbose": "false",
		},
	}
	for command, want := range expected {
		flags, _ := newFlagSet(command)
		seen := map[string]bool{}
		flags.VisitAll(func(item *flag.Flag) {
			seen[item.Name] = true
			defaultValue, ok := want[item.Name]
			if !ok {
				t.Errorf("qmc %s 多注册了 --%s", command, item.Name)
				return
			}
			if item.DefValue != defaultValue {
				t.Errorf("qmc %s 的 --%s 默认值该是 %q，实际 %q", command, item.Name, defaultValue, item.DefValue)
			}
		})
		for name := range want {
			if !seen[name] {
				t.Errorf("qmc %s 少了 --%s", command, name)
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

// 手动签到只有一个入口：用法里该是 qmc att checkin，老的 qmc checkin 不该再出现。
func TestUsageHasSingleCommandForManualCheckin(t *testing.T) {
	var builder strings.Builder
	usageTo(&builder)
	text := builder.String()
	if strings.Contains(text, "qmc checkin") {
		t.Error("usage 里不该再有 qmc checkin（已改名成 qmc att checkin）")
	}
	if !strings.Contains(text, "qmc att checkin") {
		t.Error("usage 里应该有 qmc att checkin")
	}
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
	flags, set = newFlagSet("att auto")
	options = set.options()
	if options.DryRun || options.NoDelay || options.NoProbe {
		t.Errorf("默认值该都是 false：%+v", options)
	}
}

// 兼容入口 qmc auto 还得能跑：
// 老版本装好的定时任务调的就是它，升级后不能因此漏签。
// 它不在帮助里，但行为跟 qmc att auto 一样。
func TestAutoCompatEntryStillRuns(t *testing.T) {
	emptyEnv(t)
	var compatCode, newCode int
	compatOut, compatErr := captureBoth(t, func() {
		compatCode = run([]string{"auto", "--dry-run", "--no-delay"})
	})
	captureBoth(t, func() {
		newCode = run([]string{"att", "auto", "--dry-run", "--no-delay"})
	})
	if compatCode != newCode {
		t.Errorf("兼容入口与新命令的退出码该一致：%d vs %d", compatCode, newCode)
	}
	if compatCode == 2 {
		t.Errorf("兼容入口不该是参数错误：%q%q", compatOut, compatErr)
	}
	if !strings.Contains(compatOut+compatErr, "量子密信命令行工具") {
		t.Errorf("兼容入口该走到完整流程：%q%q", compatOut, compatErr)
	}
	if strings.Contains(compatOut+compatErr, "签到成功") {
		t.Errorf("兼容入口不该真的签到：%q%q", compatOut, compatErr)
	}
}

// 兼容入口不该出现在帮助里：它只是给老定时任务留的过渡入口。
func TestAutoCompatEntryNotInUsage(t *testing.T) {
	var builder strings.Builder
	usageTo(&builder)
	if strings.Contains(builder.String(), "qmc auto") {
		t.Errorf("usage 里不该再有 qmc auto（已搬成 qmc att auto）：\n%s", builder.String())
	}
	if !strings.Contains(builder.String(), "qmc att auto") {
		t.Error("usage 里应该有 qmc att auto")
	}
	var attBuilder strings.Builder
	attUsageTo(&attBuilder)
	if !strings.Contains(attBuilder.String(), "qmc att auto") {
		t.Errorf("att 的帮助里该列出 qmc att auto：\n%s", attBuilder.String())
	}
}

// 老入口与新入口在帮助里的分工：auto 是兼容入口，checkin 之类才是真删了。
func TestAutoIsCompatNotMoved(t *testing.T) {
	if _, ok := movedCommands["auto"]; ok {
		t.Error("qmc auto 是兼容入口，不该当成搬走的命令")
	}
	if _, ok := removedCommands["auto"]; ok {
		t.Error("qmc auto 是兼容入口，不该当成删掉的命令")
	}
	if compatCommands["auto"] != "att auto" {
		t.Errorf("qmc auto 该指向 qmc att auto，实际 %q", compatCommands["auto"])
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
