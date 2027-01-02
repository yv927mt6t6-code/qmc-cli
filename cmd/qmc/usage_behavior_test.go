package main

import (
	"net/http"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode"
)

func runHelp(t *testing.T, args ...string) string {
	t.Helper()
	args = append(args, "--help")
	var code int
	out, diag := captureBoth(t, func() { code = run(args) })
	if code != 0 || strings.TrimSpace(out) == "" || diag != "" {
		t.Fatalf("qmc %s 应成功输出帮助，退出码 %d，标准错误 %q", strings.Join(args, " "), code, diag)
	}
	return out
}

func forbidRequests(t *testing.T) {
	t.Helper()
	trap, previous := &oaTrap{}, http.DefaultTransport
	http.DefaultTransport = trap
	t.Cleanup(func() {
		http.DefaultTransport = previous
		if trap.calls != 0 {
			t.Errorf("不应发出业务请求，实际 %d 次", trap.calls)
		}
	})
}

func TestRunRejectsOutOfScopeFlags(t *testing.T) {
	emptyEnv(t)
	forbidRequests(t)
	// 即使误放行，也必须停在配置加载，不能签到、提示输入密码或启动其他业务。
	t.Setenv("QMC_ENV_FILE", t.TempDir())
	for _, command := range []string{
		"att auto --at 示例园区", "att status --submit", "att list --dry-run",
		"doctor --at 示例园区", "att checkin --no-probe", "login --json",
		"contacts --pass-stdin", "att report --submit",
	} {
		t.Run(command, func(t *testing.T) {
			_, option, _ := strings.Cut(command, " --")
			option, _, _ = strings.Cut(option, " ")
			var code int
			out, diag := captureBoth(t, func() { code = run(strings.Fields(command)) })
			if code != 2 || out != "" || !strings.Contains(diag, "参数错误") || !strings.Contains(diag, "-"+option) {
				t.Errorf("qmc %s 应拒绝 --%s，退出码 %d，输出 %q %q", command, option, code, out, diag)
			}
		})
	}
}

// 每个词都是一条独立的用户输入，带值的开关用 = 绑定示例值。
// schedule 共用一份帮助，按动作列出实际可用的开关。
var publicCommands = map[string]string{
	"att":                 "--month=2026-01 --no-details --json --no-probe --verbose",
	"att auto":            "--dry-run --no-delay --no-probe --verbose",
	"att checkin":         "--at=示例园区 --dry-run --verbose",
	"att status":          "--dry-run --no-probe --json --verbose",
	"att list":            "--json --no-probe --use=示例园区 --verbose",
	"att history":         "--days=7 --json --no-probe --verbose",
	"att leave":           "--month=2026-01 --json --no-probe --verbose",
	"att corrected":       "--month=2026-01 --json --no-probe --verbose",
	"att trip":            "--month=2026-01 --json --no-probe --verbose",
	"att outing":          "--month=2026-01 --field --json --no-probe --verbose",
	"att anomalies":       "--month=2026-01 --days=7 --json --no-probe --verbose",
	"att report":          "--month=2026-01 --week=2026-01-05 --year=2026 --compare --deduct=60 --json --no-probe --verbose",
	"att calendar":        "--month=2026-01 --no-color --json --no-probe --verbose",
	"att export":          "--month=2026-01 --days=7 --week=2026-01-05 --year=2026 --format=csv --no-probe --verbose",
	"att request":         "--date=2026-01-05 --shift=上班 --time=08:15 --reason=示例 --form-model=form.json --fetch-form --preview --process-code=sample --node-dtos=nodes.json --confirm --submit --dry-run --json --verbose",
	"att reapply-limits":  "--json --no-probe --verbose",
	"att applications":    "--date=2026-01-05 --json --no-probe --verbose",
	"att reminder-config": "--json --no-probe --verbose",
	"oa count":            "--json --verbose",
	"oa list":             "--type=mine --page=1 --size=10 --title=示例 --json --verbose",
	"oa detail":           "--form-inst-id=123 --form-key=sample --json --verbose",
	"oa flow":             "--process-instance-id=123 --json --verbose",
	"doctor":              "--dry-run --no-probe --json --verbose",
	"notify-test":         "--dry-run --no-probe --json --verbose",
	"login":               "--user=sample --phone=sample --pass=sample --pass-stdin --verbose",
	"contacts":            "--dept=技术部 --search=张三 --lookup-phone=sample --recursive --refresh --overwrite-own-id --json --show-phone --sync-phones --status --diff --cache --confirm-clear --verbose",
	"configs":             "--json --set=QMC_PLACE_NAME=示例园区 --show-secrets --verbose",
	"mcp-serve":           "--read-only --verbose",
	"web-serve":           "--addr=127.0.0.1:8080 --verbose",
	"version":             "",
	"schedule install":    "--at=08:15,19:20 --force --verbose",
	"schedule uninstall":  "--force --verbose",
	"schedule status":     "--verbose",
	"schedule check":      "--verbose",
	"schedule print":      "--verbose",
	"schedule history":    "--days=7 --last --failed --json --verbose",
	"schedule next":       "--days=7 --json --verbose",
	"schedule rules":      "--json --verbose",
	"schedule pause":      "--today --tomorrow --from=2026-01-01 --to=2026-01-02 --shift=上班 --reason=示例 --verbose",
	"schedule resume":     "--today --tomorrow --from=2026-01-01 --to=2026-01-02 --shift=上班 --verbose",
}

// 把 --help 放在开关之后，必须先解析成功才能看到帮助，且不会开始执行业务。
func TestRunAcceptsDocumentedFlags(t *testing.T) {
	emptyEnv(t)
	forbidRequests(t)
	t.Setenv("QMC_ENV_FILE", t.TempDir())
	for name, examples := range publicCommands {
		for _, arg := range strings.Fields(examples) {
			option, _, _ := strings.Cut(arg, "=")
			t.Run(name+"/"+option, func(t *testing.T) {
				runHelp(t, append(strings.Fields(name), arg)...)
			})
		}
	}
}

// 只认参数定义行，不能把说明文字里对另一项的引用误当成定义。
func helpHasOption(help, option string) bool {
	for line := range strings.Lines(help) {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == option {
			return true
		}
	}
	return false
}

// 同一行可列出多个调度动作，按单词匹配，防止 uninstall 被认作 install。
func scheduleActions(line string) []string {
	return strings.FieldsFunc(line, func(r rune) bool { return !unicode.IsLetter(r) })
}

func helpListsCommand(help, name string) bool {
	action, schedule := strings.CutPrefix(name, "schedule ")
	if !schedule {
		for line := range strings.Lines(help) {
			if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "qmc "+name+" "); ok &&
				(name != "att" || strings.Contains(rest, "月度考勤统计")) {
				return true
			}
		}
		return false
	}
	for line := range strings.Lines(help) {
		if strings.HasPrefix(strings.TrimSpace(line), "qmc schedule ") && slices.Contains(scheduleActions(line), action) {
			return true
		}
	}
	return false
}

func TestRunCommandHelpSucceeds(t *testing.T) {
	emptyEnv(t)
	if len(publicCommands) != 40 {
		t.Fatalf("应逐一验证 40 个公开入口和调度动作，清单中有 %d 个", len(publicCommands))
	}
	mainHelp := runHelp(t)
	groups := map[string]string{"att": runHelp(t, "att"), "oa": runHelp(t, "oa")}
	runHelp(t, "schedule")
	if !strings.HasPrefix(runHelp(t, "auto"), "qmc att auto 的参数") {
		t.Error("兼容入口 qmc auto --help 应给出 qmc att auto 的帮助")
	}
	for name, options := range publicCommands {
		t.Run(name, func(t *testing.T) {
			group, sub, _ := strings.Cut(name, " ")
			if !helpListsCommand(mainHelp, name) {
				t.Errorf("主帮助缺少 qmc %s", name)
			}
			if help, ok := groups[group]; ok && sub != "" && !helpListsCommand(help, name) {
				t.Errorf("qmc %s --help 缺少 qmc %s", group, name)
			}
			details := runHelp(t, strings.Fields(name)...)
			title := name
			if group == "schedule" {
				title = group
			}
			if name != "att" && name != "version" && !strings.HasPrefix(details, "qmc "+title+" 的参数") {
				t.Errorf("qmc %s --help 缺少专属标题 qmc %s 的参数", name, title)
			}
			if name == "att" {
				// 裸 --help 是组帮助，月报自己的完整参数帮助从月报模式进入。
				details = runHelp(t, "att", "--month=2026-01")
			}
			for _, arg := range strings.Fields(options) {
				option, _, _ := strings.Cut(arg, "=")
				if !helpHasOption(details, option) {
					t.Errorf("qmc %s --help 缺少 %s", name, option)
				}
			}
		})
	}
}

// 只在目标章节中寻找两列 Markdown 表格，表头文字、对齐方式和缩进不限。
func quickReferenceRows(doc string) []string {
	separator := regexp.MustCompile(`^\|\s*:?-+:?\s*\|\s*:?-+:?\s*\|$`)
	var rows []string
	var fence string
	var section, header, table bool
	for raw := range strings.Lines(doc) {
		line := strings.TrimSpace(raw)
		if fence != "" {
			if strings.HasPrefix(line, fence) && strings.Trim(line, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fence = line[:len(line)-len(strings.TrimLeft(line, line[:1]))]
			header = false
			continue
		}
		if strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "# ") {
			if section {
				break
			}
			section = strings.Contains(line, "子命令速查")
			continue
		}
		if !section {
			continue
		}
		row := strings.HasPrefix(line, "|") && strings.HasSuffix(line, "|")
		if !table {
			table = header && separator.MatchString(line)
			header = row && strings.Count(line, "|") == 3
			continue
		}
		if !row {
			break
		}
		rows = append(rows, line)
	}
	return rows
}

func TestQuickReferenceSkipsExamples(t *testing.T) {
	doc := "## 子命令速查\n~~~md\n| 假 | 表 |\n|---|---|\n| 假 | 行 |\n~~~\n" +
		"```\n| 另 | 一 |\n|---|---|\n| 假 | 行 |\n```\n" +
		"| 非 | 表 |\n|---|坏|\n\n  | 命令 | 说明 |\n  |:---|---:|\n  | 真 | 行 |\n\n| 表 | 外 |"
	if rows := quickReferenceRows(doc); !slices.Equal(rows, []string{"| 真 | 行 |"}) {
		t.Fatalf("速查表识别错误：%q", rows)
	}
}

// 两列都查完整的 qmc 行内代码。只把契约中的固定参数交给 run，不执行文档内容。
func TestQuickReferenceCommands(t *testing.T) {
	emptyEnv(t)
	forbidRequests(t)
	t.Setenv("QMC_ENV_FILE", t.TempDir())
	doc, err := os.ReadFile("../../docs/使用说明.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := quickReferenceRows(string(doc))
	if len(rows) == 0 {
		t.Fatal("未找到带有效分隔行的子命令速查表")
	}
	mainHelp := runHelp(t)
	seen := make(map[string]bool)
	inline := regexp.MustCompile("`qmc\\s+([^`]+)`")
	for _, row := range rows {
		first, description, _ := strings.Cut(row[1:], "|")
		for _, match := range inline.FindAllStringSubmatch(first, -1) {
			seen[checkQuickExample(t, mainHelp, match[1])] = true
		}
		for _, match := range inline.FindAllStringSubmatch(description, -1) {
			checkQuickExample(t, mainHelp, match[1])
		}
	}
	for name := range publicCommands {
		if !seen[name] {
			t.Errorf("速查表缺少 qmc %s", name)
		}
	}
}

func checkQuickExample(t *testing.T, mainHelp, example string) string {
	t.Helper()
	if example == "--help" || example == "help" || example == "<子命令> --help" {
		return ""
	}
	words := strings.Fields(strings.ReplaceAll(example, "[--", "--"))
	end := slices.IndexFunc(words, func(word string) bool { return strings.HasPrefix(word, "-") })
	if end < 0 {
		end = len(words)
	}
	name := strings.Join(words[:end], " ")
	options, known := publicCommands[name]
	if !known || !helpListsCommand(mainHelp, name) {
		t.Errorf("速查表中的 qmc %s 不是帮助中的公开命令", name)
		return ""
	}
	runHelp(t, strings.Fields(name)...)
	for _, word := range words[end:] {
		option, _, _ := strings.Cut(strings.TrimSuffix(word, "]"), "=")
		if !strings.HasPrefix(option, "-") || option == "--help" || option == "-h" {
			continue
		}
		args := strings.Fields(options)
		index := slices.IndexFunc(args, func(arg string) bool {
			flag, _, _ := strings.Cut(arg, "=")
			return flag == option
		})
		if index < 0 || !helpHasOption(runHelp(t, append(strings.Fields(name), args[index])...), option) {
			t.Errorf("速查表中的 qmc %s 有未知开关 %s", name, option)
		}
	}
	return name
}

func TestScheduleUsageLineMatchesPlatform(t *testing.T) {
	emptyEnv(t)
	backend := "crontab"
	switch runtime.GOOS {
	case "darwin":
		backend = "launchd"
	case "linux":
		if _, err := os.Stat("/run/systemd/system"); err == nil {
			backend = "systemd timer"
		}
	case "windows":
		backend = "任务计划程序"
	}
	for line := range strings.Lines(runHelp(t)) {
		if !strings.HasPrefix(strings.TrimSpace(line), "qmc schedule ") || !strings.Contains(line, backend) {
			continue
		}
		actions := scheduleActions(line)
		for _, action := range []string{"install", "status", "uninstall", "check", "print"} {
			if !slices.Contains(actions, action) {
				t.Errorf("主帮助的 %s 调度行缺少动作 %s", backend, action)
			}
		}
		return
	}
	t.Errorf("主帮助的 qmc schedule 行应说明本机后端 %s", backend)
}
