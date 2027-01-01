package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/cli"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/flow"
	"qmc-attendance/internal/log"
	"qmc-attendance/internal/schedule"
	"qmc-attendance/internal/web"
	"strings"
)

// 以下三个变量在构建时由 Makefile 通过 -ldflags -X 注入；
// 直接 `go build` 时保持 dev/unknown。
var (
	version   = "dev"
	commit    = "unknown"
	buildTime = "unknown"
)

// errHelp 表示用户要的是帮助信息（--help / -h），不是参数错误。
var errHelp = errors.New("用户要看帮助")

// init 强制 DNS 解析走纯 Go resolver，不走 cgo 的 getaddrinfo。
// 有些本机 DNS 工具会占用 127.0.0.1:53，对 getaddrinfo 发的 EDNS 查询
// 返回 FormatError，cgo resolver 会把结果当成「no such host」；
// 纯 Go resolver 不发这类查询，能绕开这个坑。必须在最早处设置，
// 后续所有 Dial（考勤 API、webhook、web 服务）共用这一个 resolver。
func init() {
	net.DefaultResolver = &net.Resolver{PreferGo: true}
}

func main() {
	os.Exit(run(os.Args[1:]))
}

// run 是真正的入口逻辑，返回退出码。
// 从 main 里拆出来是为了能测：main 直接 os.Exit 的话，测试没法调它。
func run(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	command := args[0]

	// --help / -h / help 都算「我要看用法」，成功返回。
	if command == "--help" || command == "-h" || command == "help" {
		usage()
		return 0
	}

	// 版本信息不依赖 .env，放在配置加载之前。
	if command == "version" {
		fmt.Printf("qmc %s\ncommit: %s\nbuilt:  %s\n", version, commit, buildTime)
		return 0
	}

	// 搬进 qmc att 的老命令不再执行业务：只说清该敲哪条新命令，别让人以为跑成了。
	// 这里刻意排在参数解析与配置加载之前 —— 老入口一个字节的业务都不碰。
	if moved, ok := movedCommands[command]; ok {
		fmt.Fprintf(os.Stderr, "qmc %s 已经改成 qmc %s 了，老入口不再执行任何操作。\n", command, moved)
		fmt.Fprintf(os.Stderr, "请改用：qmc %s（参数原样照抄）\n", moved)
		return 2
	}

	// 兼容入口：老版本装好的定时任务还在调 `qmc auto`，它必须还能跑，
	// 否则升级后当天就漏签。这个入口不再写进帮助，但功能与 qmc att auto 完全一样。
	compatTarget, isCompat := compatCommands[command]

	// 子命令写错时明确说错在哪，别只丢一份用法让人自己找。
	if !isKnownCommand(command) {
		fmt.Fprintf(os.Stderr, "未知子命令：%s\n", command)
		switch {
		case renamedCommands[command] != "":
			renamed := renamedCommands[command]
			fmt.Fprintf(os.Stderr, "它已经改名叫 qmc %s 了\n", renamed)
		case removedCommands[command] != "":
			removed := removedCommands[command]
			fmt.Fprintf(os.Stderr, "它已经去掉了，%s\n", removed)
		default:
			fmt.Fprintln(os.Stderr, "可用子命令见 qmc --help")
		}
		usageTo(os.Stderr)
		return 2
	}

	// att 底下还挂着一层子命令：qmc att status / qmc att list / qmc att request；
	// 不带子命令的裸 qmc att 仍然是个人月度考勤统计。
	input := args[1:]
	switch {
	case isCompat:
		command = compatTarget
	case command == "att":
		resolved, rest, handled, code := resolveAtt(args[1:])
		if handled {
			return code
		}
		command, input = resolved, rest
	case command == "oa":
		resolved, rest, handled, code := resolveOA(args[1:])
		if handled {
			return code
		}
		command, input = resolved, rest
	}

	if command == "mcp-serve" || command == "att export" {
		// 先保存调用者原来的日志目标，退出时还原：调用方（测试、嵌入场景）
		// 可能自己设置过日志目标，别把它们的设置丢掉。
		previous := log.Current()
		log.SetOutput(os.Stderr)
		defer log.SetOutput(previous)
	}
	state, slotQuery := slotStates[command]
	oaQuery := strings.HasPrefix(command, "oa ")
	attQuery := attQueryCommands[command]
	flags, set := newFlagSet(command)
	if oaQuery && !validOAArgs(input, flags) {
		fmt.Fprintln(os.Stderr, "参数错误：OA 查询不接受位置参数、重复选项或缺失值，请查看 qmc oa --help")
		return 2
	}
	if attQuery && !validAttQueryArgs(input, flags) {
		fmt.Fprintf(os.Stderr, "参数错误：考勤只读查询不接受位置参数、重复选项或缺失值，请查看 qmc %s --help\n", command)
		return 2
	}
	// 考勤只读查询与 OA 一样，只认自己注册过的开关；
	// 这里不做 --set 的两步改写，免得未注册的 --set 混进它们。
	if !oaQuery && !attQuery && command != "att request" {
		input = normalizeSetArgs(input)
	}
	positional, err := parseFlags(flags, input)
	if err != nil {
		if errors.Is(err, errHelp) {
			commandUsageTo(os.Stdout, command, flags)
			return 0
		}
		if command == "att request" {
			fmt.Fprintln(os.Stderr, "补卡参数错误，未提交")
			return 2
		}
		if slotQuery || oaQuery || attQuery {
			fmt.Fprintf(os.Stderr, "参数错误，请查看 qmc %s --help\n", command)
			return 2
		}
		fmt.Fprintf(os.Stderr, "参数错误：%v\n", err)
		commandUsageTo(os.Stderr, command, flags)
		return 2
	}
	log.VerboseEnabled = set.verboseEnabled()

	options := set.options()
	// 标准库不区分「没给」与「给了零值」，这里补一个标记，
	// 让 --days 0 不会被当成省略了 --days。
	flags.Visit(func(item *flag.Flag) {
		if item.Name == "days" {
			options.DaysSet = true
		}
	})
	remaining := positional
	if slotQuery && (len(remaining) != 0 || !validSlotArgs(input, flags, options.Month)) {
		fmt.Fprintln(os.Stderr, "参数错误：不接受位置或重复参数，--month 应为 YYYY-MM")
		return 2
	}
	if command == "schedule" && len(remaining) != 1 {
		fmt.Println(schedule.Usage)
		return 2
	}
	if command == "contacts" && (len(remaining) != 0 || !validContactFlags(input, flags, options)) {
		fmt.Fprintln(os.Stderr, "参数错误：通讯录不接受位置或重复参数，清理请先用 contacts --cache 预览。")
		return 2
	}
	if command == "att request" && (len(remaining) != 0 || !validReapplyArgs(input, flags, options)) {
		fmt.Fprintln(os.Stderr, "补卡参数错误：检查重复参数、日期及月度与单日选项，未提交")
		return 2
	}
	if (command == "att auto" || command == "att checkin" || command == "att anomalies" || command == "att report" ||
		command == "att calendar" || command == "att export" || command == "notify-test" || command == "mcp-serve") && len(remaining) > 0 {
		fmt.Fprintln(os.Stderr, "参数错误：该命令不接受位置参数")
		return 2
	}
	// 月报模式下混进来的位置参数，多半是把子命令写在了开关后面：
	// 报错说清楚，绝不悄悄回退去查当月。
	if command == "att" && len(remaining) > 0 {
		fmt.Fprintf(os.Stderr, "参数错误：qmc att 的子命令要写在最前面（%s）\n", remaining[0])
		attUsageTo(os.Stderr)
		return 2
	}
	if slotQuery || oaQuery || attQuery || options.JSONOut {
		if previous := log.Current(); previous == nil {
			log.SetOutput(os.Stderr)
			defer log.SetOutput(nil)
		}
	}

	cfg, err := config.Load()
	if err != nil {
		if oaQuery {
			fmt.Fprintln(os.Stderr, "加载配置失败，请检查配置文件的格式及权限")
			return 1
		}
		if attQuery {
			fmt.Fprintln(os.Stderr, "加载配置失败，请检查配置文件的格式及权限")
			return 1
		}
		if slotQuery {
			fmt.Fprintf(os.Stderr, "加载配置失败: %v\n", err)
			return 1
		}
		fmt.Fprintf(os.Stderr, "加载配置失败: %v\n", err)
		return 1
	}

	if slotQuery {
		if set.field != nil && *set.field {
			state = api.ClockField
		}
		return cli.RunSlots(cfg, options, state)
	}

	switch command {
	case "att auto":
		return flow.RunAuto(cfg, flow.AutoOptions{
			DryRun:  options.DryRun,
			NoDelay: options.NoDelay,
			NoProbe: options.NoProbe,
			Version: version,
		})

	case "doctor", "notify-test":
		return cli.RunAction(cfg, command, options)

	case "login":
		return cli.RunLogin(cfg, options)

	case "att checkin":
		return cli.RunCheckin(cfg, options)

	case "att status":
		return cli.RunAction(cfg, "status", options)

	case "att list":
		return cli.RunList(cfg, options)

	case "att history":
		return cli.RunHistory(cfg, options)

	case "att":
		return cli.RunAttendance(cfg, options)

	case "att request":
		return cli.RunReapply(cfg, options)

	case "att anomalies":
		return cli.RunAnomalies(cfg, options)

	case "att report":
		return cli.RunReport(cfg, options)

	case "att calendar":
		return cli.RunCalendar(cfg, options)

	case "att export":
		return cli.RunExport(cfg, options)

	case "att reapply-limits", "att applications", "att reminder-config":
		return cli.RunAttQuery(cfg, options, strings.TrimPrefix(command, "att "))

	case "contacts":
		return cli.RunContacts(cfg, options)

	case "oa count", "oa list", "oa detail", "oa flow":
		return cli.RunOA(cfg, options, strings.TrimPrefix(command, "oa "))

	case "configs":
		return cli.RunConfigs(cfg, options, remaining)

	case "mcp-serve":
		return cli.RunMCPServe(cfg, version, options)

	case "web-serve":
		return web.Serve(cfg, version, options.Addr)

	case "schedule":
		action := ""
		if len(remaining) > 0 {
			action = remaining[0]
		}
		return schedule.Command(cfg, action, schedule.Options{
			At: options.ScheduleAt, Force: options.ScheduleForce,
			Days: options.Days, DaysSet: options.DaysSet, JSON: options.JSONOut, Last: options.ScheduleLast, Failed: options.ScheduleFailed,
			Today: options.ScheduleToday, Tomorrow: options.ScheduleTomorrow,
			From: options.ScheduleFrom, To: options.ScheduleTo, Shift: options.ScheduleShift, Reason: options.ScheduleReason,
		})

	default:
		usage()
		return 2
	}
}

// parseFlags 解析命令行参数，支持「子命令 位置参数 --flag」这种混排。
// 标准库 flag 遇到第一个非 flag 参数就停止，所以这里逐轮解析：
// 每轮取走一个位置参数，再继续解析剩下的部分。
func parseFlags(flags *flag.FlagSet, args []string) ([]string, error) {
	positional := []string{}
	for {
		if err := flags.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, errHelp
			}
			return nil, err
		}
		rest := flags.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

// resolveAtt 认出 qmc att 后面跟的是月报还是子命令。
//
// 不带子命令（没有参数，或者第一个参数是开关）时就是月报：裸 qmc att 查当月，
// 参数原样交给月报。第一个参数是子命令名就交给子命令；
// 是别的词一律报错 —— 拼错的子命令绝不能悄悄回退去查当月。
//
// handled 为真表示这次调用已经处理完（帮助或报错），退出码在 code 里。
func resolveAtt(args []string) (command string, input []string, handled bool, code int) {
	if len(args) == 0 {
		return "att", nil, false, 0
	}
	first := args[0]
	if first == "--help" || first == "-h" || first == "help" {
		attUsageTo(os.Stdout)
		return "", nil, true, 0
	}
	if isKnownAttCommand(first) {
		return "att " + first, args[1:], false, 0
	}
	if strings.HasPrefix(first, "-") {
		return "att", args, false, 0
	}
	fmt.Fprintf(os.Stderr, "未知的 att 子命令：%s\n", first)
	attUsageTo(os.Stderr)
	return "", nil, true, 2
}

// resolveOA 认出 qmc oa 后面跟的是哪个子命令。
//
// 这一层全是只读查询。不带子命令时不猜：直接报用法，
// 免得敲错一个词就跑到别的口径上去查。
func resolveOA(args []string) (command string, input []string, handled bool, code int) {
	if len(args) == 0 {
		oaUsageTo(os.Stderr)
		return "", nil, true, 2
	}
	first := args[0]
	if first == "--help" || first == "-h" || first == "help" {
		if len(args) != 1 {
			oaUsageTo(os.Stderr)
			return "", nil, true, 2
		}
		oaUsageTo(os.Stdout)
		return "", nil, true, 0
	}
	if isKnownOACommand(first) {
		return "oa " + first, args[1:], false, 0
	}
	if strings.HasPrefix(first, "-") {
		fmt.Fprintln(os.Stderr, "qmc oa 需要一个子命令：count / list / detail / flow")
		oaUsageTo(os.Stderr)
		return "", nil, true, 2
	}
	fmt.Fprintln(os.Stderr, "未知的 qmc oa 子命令")
	oaUsageTo(os.Stderr)
	return "", nil, true, 2
}

// oaUsageTo 打印 qmc oa 的用法。
func oaUsageTo(writer io.Writer) {
	fmt.Fprintln(writer, `办公（OA）只读查询（qmc oa）：

  qmc oa count                    待我审批的数量
  qmc oa list                     查单据列表（--type 选口径，--page/--size 分页，--title 按标题筛选）
  qmc oa detail --form-inst-id <formInstId> [--form-key <formModelCode>]  查单据详情
  qmc oa flow --process-instance-id <流程实例id>  查审批流转记录

口径（--type）：
  pending  待我审批（默认）    mine     我发起的
  approved 已审批              notice   我收到的

用法：
  qmc oa <子命令> [参数]
  qmc oa <子命令> --help      看这个子命令支持哪些参数
  先用 qmc oa list --json 查找单据，再从同一行取标识（示例为虚构值）：
  qmc oa detail --form-inst-id 1234567890123456789 --form-key leave_sample
  qmc oa flow --process-instance-id 9876543210987654321
  流转用 processInstanceId，详情用 formInstId，不能用 taskId 替代。
  姓名与常见敏感号码打码；JSON 中业务 id 是字符串，请原样传递。

这一层只读：不提交、不审批、不撤回、不标已读、不下载附件，
OA 凭据与考勤凭据分开，也不会写进 .env。`)
}

// usage 打印常用子命令。
func usage() {
	usageTo(os.Stdout)
}

// usageTo 把用法写到指定的 writer，方便测试检查内容。
func usageTo(writer io.Writer) {
	fmt.Fprintln(writer, `量子密信命令行工具

用法：
  qmc --help              看这份用法
  qmc help                同上

签到：
  qmc att auto           完整流程（定时任务用的就是它）
  qmc att auto --dry-run 走完整流程但不真的签到
  qmc att auto --no-delay 跳过随机等待，立刻执行
  qmc att checkin --at 地点 在指定考勤点签到

查询：
  qmc doctor          检查凭据还能不能用
  qmc att             看个人月度考勤统计（--month 2026-12 指定月份，省略为当前月）
  qmc att history     按日看最近考勤记录（--days 7，--json 结构化输出）
  qmc att leave       查请假场次和涉及日期（--month、--json）
  qmc att corrected   查补卡（正常）场次（--month、--json）
  qmc att trip        查出差场次（--month、--json）
  qmc att outing      查外出场次（--field 单独查外勤，--month、--json）
  qmc att anomalies   检查缺卡等异常，只在终端提醒（--month 2026-12 或 --days 7，不推送、不补卡）
  qmc att report      时段考勤报表：应出勤、缺卡、跨度与超长天数（默认当月，--week / --year / --compare）
  qmc att calendar    月历（带状态图例，--no-color，--json）
  qmc att export      导出逐场次考勤记录（--format csv|json，只含考勤必需字段）
  qmc att status      查今天的签到记录
  qmc att list        列出可签到的考勤点
  qmc att reapply-limits   查补卡次数原始字段，口径未核实（只读，不发起申请）
  qmc att applications --date 2026-12-30   查当天已提交的申请（只读，不提交、不审批）
  qmc att reminder-config  查打卡提醒配置（只读，不改提醒设置）
  qmc contacts         看联系人部门树（--dept 看某个部门，--search 搜人，--lookup-phone 按手机号精确反查）
  qmc contacts --sync-phones  批量补齐缺失手机号（每次请求间隔 2 秒）
  qmc contacts --status       查同步时间、缓存年龄与缓存数量
  qmc contacts --diff         查最近一次完整同步差异
  qmc contacts --cache        预览当前账号缓存清理（加 --confirm-clear 真删）

补卡申请：
  qmc att request --date 2026-01 --dry-run               联网查缺卡和逐条预检，默认不提交
  月度可省略 --reason，默认使用「`+config.DefaultMonthlyReapplyReason+`」
  qmc att request --date 2026-01 --reason 示例理由 --submit  真实提交符合条件的申请，--dry-run 优先
  本机无记录不代表未申请；月报尚不能确认未申请，当前逐条阻止提交
  qmc att request --date 2026-01-15 --shift 上班 --reason 示例理由 --form-model <表单定义.json>
  单日模式只演练：--fetch-form 只读获取表单，--preview 联网预检，--confirm 只在本地组装密文

办公（OA）只读查询：
  qmc oa count                    待我审批的数量
  qmc oa list                     查单据列表（--type pending|mine|approved|notice，--page、--size、--title）
  qmc oa detail --form-inst-id <formInstId> [--form-key <formModelCode>]  查单据详情
  qmc oa flow --process-instance-id <流程实例id>  查审批流转记录
  这一层只读：不提交、不审批、不撤回、不标已读、不下载附件

配置：
  qmc configs          看 .env 里的配置项
  qmc configs --set KEY=VALUE  改一项配置

登录与凭据：
  qmc login                            用 .env 里的账号密码登录（没写就提示输入）
  qmc login --user 手机号              提示输入密码（不回显，推荐）
  qmc login --user 手机号 --pass 密码   密码写在命令行上（会进 shell 历史）

其他：
  qmc notify-test      发一条测试通知
  qmc mcp-serve        以 MCP 服务的方式跑起来（stdio，供大模型调用）
  qmc web-serve        打开本机网页面板（默认 127.0.0.1:8080）
  qmc version          查看版本`)
	fmt.Fprintln(writer, scheduleUsageLine())
}

// attUsageTo 打印 qmc att 的用法：月报（默认）与子命令。
func attUsageTo(writer io.Writer) {
	fmt.Fprintln(writer, `考勤查询与补卡申请（qmc att）：

月报（不带子命令时就是它）：
  qmc att                    看个人月度考勤统计（省略 --month 为当前考勤月）
  qmc att --month 2026-12    指定月份（YYYY-MM）
  qmc att --no-details       只看统计汇总，不查每日明细
  qmc att --json             结构化输出

子命令：
  qmc att auto       完整流程（定时任务用的就是它）
  qmc att status     查今天的签到记录
  qmc att list       列出可签到的考勤点
  qmc att checkin    在指定考勤点手动签到
  qmc att history    按日看最近考勤记录（--days 7）
  qmc att leave      查请假场次和涉及日期（--month、--json）
  qmc att corrected  查补卡（正常）场次（--month、--json）
  qmc att trip       查出差场次（--month、--json）
  qmc att outing     查外出场次（--field 单独查外勤，--month、--json）
  qmc att anomalies  检查缺卡等异常并提醒（--month 或 --days；不推送、不补卡）
  qmc att report     时段考勤报表（默认当月；--week、--year、--compare、--deduct）
  qmc att calendar   月历与状态图例（--month、--no-color、--json）
  qmc att export     导出 CSV / JSON（--month、--days、--week、--year、--format）
  qmc att request    补卡申请（月度联网预检与申请、单日离线演练）
  qmc att reapply-limits   查补卡次数原始字段，口径未核实（只读）
  qmc att applications     查当天已提交的申请（--date YYYY-MM-DD，必填；只读）
  qmc att reminder-config  查打卡提醒配置（只读）

用法：
  qmc att [参数]
  qmc att <子命令> [参数]
  qmc att <子命令> --help   看这个子命令支持哪些参数`)
}

// scheduleUsageLine 返回 qmc schedule 在用法里占的那一行。
// 定时任务的后端按操作系统不同，用法里要说清本机用的是哪个，
// 免得用户照着别的平台的说明白折腾。
func scheduleUsageLine() string {
	return fmt.Sprintf(`
定时任务：
	qmc schedule install|status|uninstall|check|print   定时任务（本机后端：%s）
	qmc schedule history    最近 7 天的自动签到执行记录（--days N、--last、--failed、--json）
	qmc schedule pause      暂停自动签到（--today / --tomorrow / --from --to，可选 --shift、--reason）
	qmc schedule resume     提前恢复被暂停的自动签到
	qmc schedule rules      查看生效中的暂停规则
	qmc schedule next       下一次自动签到的计划（--days 7 逐日、--json）`, schedule.BackendName())
}

// commandUsageTo 打印某个子命令的参数说明，格式跟主用法一致（中文）。
func commandUsageTo(writer io.Writer, command string, flags *flag.FlagSet) {
	fmt.Fprintf(writer, "qmc %s 的参数：\n\n", command)
	flags.VisitAll(func(item *flag.Flag) {
		if isBoolFlag(item) || item.DefValue == "" {
			fmt.Fprintf(writer, "  --%-12s %s\n", item.Name, item.Usage)
			return
		}
		fmt.Fprintf(writer, "  --%-12s %s（默认 %s）\n", item.Name, item.Usage, item.DefValue)
	})
	if note, ok := commandNotes[command]; ok {
		fmt.Fprintf(writer, "\n%s\n", note)
	}
	fmt.Fprintf(writer, "\n用法：qmc %s [参数]\n", command)
}

// isBoolFlag 报告这个 flag 是不是布尔开关（开关没有「默认值」这回事）。
func isBoolFlag(item *flag.Flag) bool {
	getter, ok := item.Value.(flag.Getter)
	if !ok {
		return false
	}
	_, isBool := getter.Get().(bool)
	return isBool
}
