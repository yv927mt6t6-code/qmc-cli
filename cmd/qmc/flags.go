package main

import (
	"flag"
	"io"
	"strconv"
	"strings"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/cli"
	"qmc-attendance/internal/config"
)

// knownCommands 是全部子命令，顺序按用途分组。
// main 用它判断子命令是否存在，测试用它跟文档核对。
var knownCommands = []string{
	"auto",
	"doctor", "att", "contacts",
	"oa",
	"configs",
	"login",
	"notify-test", "schedule", "version",
	"mcp-serve",
	"web-serve",
}

// attCommands 是 qmc att 下的子命令，顺序按用途排（后半是本地考勤分析）。
// 这五条原来是顶层命令（auto / status / list / checkin / reapply），现在统一挂在 att 下面；
// 不带子命令的裸 qmc att 仍然是个人月度考勤统计。
var attCommands = []string{
	"auto", "status", "list", "checkin", "history", "request",
	"leave", "corrected", "trip", "outing", "anomalies", "report", "calendar", "export",
	"reapply-limits", "applications", "reminder-config",
}

// attQueryCommands 是考勤侧的只读查询子命令：
// 补卡次数上限、当日已提交申请、打卡提醒配置。
// 这三条只查不写，参数也只认自己那几个开关。
var attQueryCommands = map[string]bool{
	"att reapply-limits":  true,
	"att applications":    true,
	"att reminder-config": true,
}

// oaCommands 是 qmc oa 下的子命令。
// 这一层全是只读查询：查数量、查四类列表、查单据详情、查审批流转。
var oaCommands = []string{"count", "list", "detail", "flow"}

// slotStates 指定各只读命令筛选的原始月历状态。外勤由 outing --field 单独查询。
var slotStates = map[string]int{
	"att leave":     api.ClockAskForLeave,
	"att corrected": api.ClockCorrection,
	"att trip":      api.ClockBusinessTrip,
	"att outing":    api.ClockGoOut,
}

// movedCommands 记着搬进 qmc att 的老命令：老入口不再执行业务，
// 只告诉用户该敲哪条新命令（参数原样照抄）。
var movedCommands = map[string]string{
	"status":     "att status",
	"list":       "att list",
	"reapply":    "att request",
	"checkin":    "att checkin",
	"attendance": "att",
}

// compatCommands 是还能用、但不再写进帮助的兼容入口。
// qmc auto 留在这里：老版本装好的定时任务还在调它，升级后不能因此漏签。
// 重新装一次定时任务（qmc schedule install）就会换成新的 att auto 写法。
var compatCommands = map[string]string{
	"auto": "att auto",
}

// renamedCommands 记着更早以前改过名的老命令：用户敲老名字时直接告诉他新名字。
var renamedCommands = map[string]string{
	"query":     "att status",
	"points":    "att list",
	"check":     "att status",
	"locations": "att list",
}

// removedCommands 记着已经删掉的命令：用户敲老名字时告诉他该用哪个替代。
var removedCommands = map[string]string{
	"submit": "签到请用 `qmc att checkin`（完整流程用 `qmc att auto`）",
	"probe":  "凭据体检请用 `qmc doctor`",
}

// commandNotes 是某些子命令需要额外补一句的话。
var commandNotes = map[string]string{
	"oa list":             "将 formInstId 与 formModelCode 传给 oa detail --form-inst-id 和 --form-key；processInstanceId 用于 oa flow --process-instance-id。不要用任务 id 替代。",
	"oa detail":           "从同一条列表记录取 formInstId 和 formModelCode：qmc oa detail --form-inst-id 1234567890123456789 --form-key leave_sample",
	"oa flow":             "传入列表里的 processInstanceId，不要用表单实例或任务 id。",
	"att leave":           "只统计月历中的请假场次和涉及日期，不能据此计算请假天数、假期余额或申请单数。",
	"att corrected":       "只查月历中已标记为补卡（正常）的场次，不查审批状态，也不提交补卡申请。",
	"att trip":            "只统计月历中的出差场次和涉及日期，不统计申请单数。",
	"att outing":          "默认只查外出。加 --field 只查外勤，待生效的外勤打卡不计入。",
	"att request":         "月度预检会联网发送时间和理由，本地结果含理由与人员显示名。仅月度 --submit 可进入正式模式，--dry-run 优先。月报尚不能确认未申请，当前逐条阻止提交。本机无记录不代表尚未申请，已提交不代表审批通过。单日模式不能提交。",
	"att reapply-limits":  "只读查询补卡次数原始字段 limitTimes 和 recheckTimes，统计口径未核实。",
	"att applications":    "只读：查当天已提交的申请，--date 必填（YYYY-MM-DD），当天过滤由服务端完成。字符串条目打码展示，对象条目只显示隐藏个数。",
	"att reminder-config": "只读：查打卡提醒配置。前端只读过四个键，其余键只计数、不透传；不改提醒设置。",
	"schedule": "定时任务的后端按操作系统自动选：macOS 用 launchd，Linux 用 systemd timer" +
		"（机器上没有 systemd 就退回 crontab），Windows 用「任务计划程序」，其它 POSIX 用 crontab。",
}

// isKnownCommand 报告子命令名是否是受支持的。
func isKnownCommand(name string) bool {
	for _, command := range knownCommands {
		if command == name {
			return true
		}
	}
	// 兼容入口也算受支持：敲了能跑，只是不出现在帮助里。
	if _, ok := compatCommands[name]; ok {
		return true
	}
	return false
}

// isKnownAttCommand 报告 qmc att 下的子命令名是否是受支持的。
func isKnownAttCommand(name string) bool {
	for _, command := range attCommands {
		if command == name {
			return true
		}
	}
	return false
}

// isKnownOACommand 报告 qmc oa 下的子命令名是否是受支持的。
func isKnownOACommand(name string) bool {
	for _, command := range oaCommands {
		if command == name {
			return true
		}
	}
	return false
}

// flagSet 收集各子命令可能用到的 flag 指针。
// 只给当前子命令注册它真正用得到的 flag，
// 这样 `qmc att list --help` 里不会再冒出 `--at` 这种无关参数。
type flagSet struct {
	dryRun         *bool
	noDelay        *bool
	noProbe        *bool
	printOnly      *bool
	jsonOut        *bool
	passStdin      *bool
	verbose        *bool
	phone          *string
	user           *string
	pass           *string
	at             *string
	scheduleAt     *string
	scheduleForce  *bool
	use            *string
	sets           *setValues
	showSecrets    *bool
	addr           *string
	dept           *string
	search         *string
	lookupPhone    *string
	recursive      *bool
	refresh        *bool
	showPhone      *bool
	overwriteOwnID *bool
	syncPhones     *bool
	status         *bool
	diff           *bool
	cache          *bool
	confirmClear   *bool
	readOnly       *bool
	month          *string
	field          *bool
	days           *int
	noDetails      *bool
	date           *string
	shift          *string
	shiftTime      *string
	reason         *string
	formModel      *string
	fetchForm      *bool
	preview        *bool
	processCode    *string
	nodeDtos       *string
	confirm        *bool
	submit         *bool
	// 以下是 qmc schedule 自动化管理用的开关。
	scheduleDays     *int
	scheduleLast     *bool
	scheduleFailed   *bool
	scheduleToday    *bool
	scheduleTomorrow *bool
	scheduleFrom     *string
	scheduleTo       *string
	scheduleShift    *string
	scheduleReason   *string
	// 以下是考勤分析（anomalies / report / calendar / export）用的开关。
	week    *string
	year    *string
	compare *bool
	deduct  *int
	noColor *bool
	format  *string
	// 以下是 qmc oa（办公只读查询）用的开关。
	oaType              *string
	oaPage              *int
	oaSize              *int
	oaTitle             *string
	oaFormInstID        *string
	oaFormKey           *string
	oaProcessInstanceID *string
}

// newFlagSet 按子命令注册 flag。
func newFlagSet(command string) (*flag.FlagSet, *flagSet) {
	flags := flag.NewFlagSet("qmc "+command, flag.ContinueOnError)
	// 标准库默认会把「未知参数」和用法打到 stderr，
	// 这里关掉，由 main 统一决定打到哪里、用什么格式。
	flags.SetOutput(io.Discard)
	flags.Usage = func() {}
	set := &flagSet{}
	if _, ok := slotStates[command]; ok {
		set.month = flags.String("month", "", "查询月份（YYYY-MM，默认当前月，当月截至今天）")
		if command == "att outing" {
			set.field = flags.Bool("field", false, "只查外勤场次，不含外出和待生效")
		}
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.noProbe = flags.Bool("no-probe", false, "不探测 token 可用性，直接用现成的")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")
		return flags, set
	}
	switch command {
	case "att auto":
		set.dryRun = flags.Bool("dry-run", false, "走完整流程但不真的签到")
		set.noDelay = flags.Bool("no-delay", false, "跳过随机等待，立刻执行")
		set.noProbe = flags.Bool("no-probe", false, "不探测 token 可用性，直接用现成的")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "doctor", "att status", "notify-test":
		set.dryRun = flags.Bool("dry-run", false, "只演练，不真的提交")
		set.noProbe = flags.Bool("no-probe", false, "不探测 token 可用性，直接用现成的")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "login":
		set.user = flags.String("user", "", "登录用的手机号（账号；不给就用 .env 里的 QMC_PHONE，再没有就提示输入）")
		set.phone = flags.String("phone", "", "登录用的手机号（--user 的别名）")
		set.pass = flags.String("pass", "", "登录密码（会进 shell 历史，不如让程序提示输入）")
		set.passStdin = flags.Bool("pass-stdin", false, "从标准输入读取密码")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "att checkin":
		set.at = flags.String("at", "", "在哪个考勤点签到")
		set.dryRun = flags.Bool("dry-run", false, "只演练，不真的提交")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "att list":
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.noProbe = flags.Bool("no-probe", false, "不探测 token 可用性，直接用现成的")
		set.use = flags.String("use", "", "把某个考勤点设为默认（写进 .env 的 QMC_PLACE_NAME）")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "contacts":
		set.dept = flags.String("dept", "", "只看某个部门：部门名（支持部分匹配，不区分大小写）或部门 id")
		set.search = flags.String("search", "", "按姓名、手机号或用户 id 搜人")
		set.lookupPhone = flags.String("lookup-phone", "", "按完整手机号精确反查联系人（与 --search、--dept 互斥）")
		set.recursive = flags.Bool("recursive", false, "配合 --dept：把子部门的人也算进来")
		set.refresh = flags.Bool("refresh", false, "先重新登录并整表重建联系人数据，再查询")
		set.overwriteOwnID = flags.Bool("overwrite-own-id", false, "刷新时用识别出的本人 id 覆盖 .env 里不同的 QMC_OWN_CONTACT_ID（默认不覆盖）")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.showPhone = flags.Bool("show-phone", false, "显示完整手机号（默认打码）")
		set.syncPhones = flags.Bool("sync-phones", false, "批量补齐缺失手机号并保存到 contact_phones 表（每次请求间隔 2 秒）")
		set.status = flags.Bool("status", false, "查看当前账号的同步时间、缓存年龄与缓存数量")
		set.diff = flags.Bool("diff", false, "查看最近一次完整同步与上一轮的差异")
		set.cache = flags.Bool("cache", false, "查看或清理当前账号缓存；与 --confirm-clear 一起用才真删")
		set.confirmClear = flags.Bool("confirm-clear", false, "实际清理当前账号缓存（先跑 contacts --cache 预览影响范围）")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "oa count":
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "oa list":
		set.oaType = flags.String("type", "pending", "列表口径：pending 待我审批 / mine 我发起的 / approved 已审批 / notice 我收到的")
		set.oaPage = decimalFlag(flags, "page", 1, "页码，从 1 开始（最多 100 页）")
		set.oaSize = decimalFlag(flags, "size", api.OADefaultPageSize, "每页条数（1-50）")
		set.oaTitle = flags.String("title", "", "按标题关键字筛选（最多 100 个字）")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "oa detail":
		set.oaFormInstID = flags.String("form-inst-id", "", "表单实例 id（列表里的 formInstId）")
		set.oaFormKey = flags.String("form-key", "", "可选，列表同一条记录的 formModelCode（对应关系未真机核验）")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "oa flow":
		set.oaProcessInstanceID = flags.String("process-instance-id", "", "流程实例 id（列表里的 processInstanceId）")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "schedule":
		set.scheduleAt = flags.String("at", "", "触发时刻，上班、下班各一个，逗号分隔，例如 --at 08:15,19:20")
		set.scheduleForce = flags.Bool("force", false, "任务正在运行时也照旧重载或卸载（会打断正在跑的这次签到）")
		set.scheduleDays = flags.Int("days", 0, "history 回看最近几天（默认 7，1-90）；next 逐日列出几天（1-31）")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费（history / next / rules）")
		set.scheduleLast = flags.Bool("last", false, "history 只看最新一条")
		set.scheduleFailed = flags.Bool("failed", false, "history 只看失败、未确认与未完成的记录")
		set.scheduleToday = flags.Bool("today", false, "pause / resume：范围是今天")
		set.scheduleTomorrow = flags.Bool("tomorrow", false, "pause / resume：范围是明天")
		set.scheduleFrom = flags.String("from", "", "pause / resume：范围开始日期 YYYY-MM-DD")
		set.scheduleTo = flags.String("to", "", "pause / resume：范围结束日期 YYYY-MM-DD（含），要和 --from 一起用")
		set.scheduleShift = flags.String("shift", "", "pause / resume：只针对这个场次：上班 / 下班（默认全天）")
		set.scheduleReason = flags.String("reason", "", "pause：暂停理由（可选，单行，最多 200 字）")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "att":
		set.month = flags.String("month", "", "统计哪个月（YYYY-MM，省略为当前考勤月）")
		set.noDetails = flags.Bool("no-details", false, "只看统计汇总，不查每日明细")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.noProbe = flags.Bool("no-probe", false, "不探测 token 可用性，直接用现成的")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "att history":
		set.days = flags.Int("days", 7, "回看最近几天，1-31")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.noProbe = flags.Bool("no-probe", false, "不探测 token 可用性，直接用现成的")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "att anomalies":
		set.month = flags.String("month", "", "检查哪个月（YYYY-MM；省略且没有 --days 时为当前月）")
		set.days = flags.Int("days", 0, "检查截至今天的最近几天，1-31（与 --month 互斥）")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.noProbe = flags.Bool("no-probe", false, "不探测 token 可用性，直接用现成的")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "att report":
		set.month = flags.String("month", "", "统计哪个月（YYYY-MM；省略时为当前月）")
		set.week = flags.String("week", "", "统计这个日期所在的周一到周日（YYYY-MM-DD）")
		set.year = flags.String("year", "", "统计哪一年（YYYY）")
		set.compare = flags.Bool("compare", false, "同时对比上一个同类型区间（上月 / 上周 / 去年）")
		set.deduct = flags.Int("deduct", 0, "净时长估算：每个有效配对日扣除的休息分钟数（不小于 0，默认不扣）")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.noProbe = flags.Bool("no-probe", false, "不探测 token 可用性，直接用现成的")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "att calendar":
		set.month = flags.String("month", "", "看哪个月的月历（YYYY-MM，省略为当前月）")
		set.noColor = flags.Bool("no-color", false, "月历不使用颜色")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.noProbe = flags.Bool("no-probe", false, "不探测 token 可用性，直接用现成的")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "att export":
		set.month = flags.String("month", "", "导出哪个月（YYYY-MM；省略时为当前月）")
		set.days = flags.Int("days", 0, "导出截至今天的最近几天，1-31")
		set.week = flags.String("week", "", "导出这个日期所在的周一到周日（YYYY-MM-DD）")
		set.year = flags.String("year", "", "导出哪一年（YYYY）")
		set.format = flags.String("format", "csv", "导出格式：csv 或 json")
		set.noProbe = flags.Bool("no-probe", false, "不探测 token 可用性，直接用现成的")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "att reapply-limits", "att reminder-config":
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.noProbe = flags.Bool("no-probe", false, "不探测 token 可用性，直接用现成的")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "att applications":
		set.date = flags.String("date", "", "查哪一天已提交的申请（YYYY-MM-DD，必填）")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.noProbe = flags.Bool("no-probe", false, "不探测 token 可用性，直接用现成的")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "att request":
		set.date = flags.String("date", "", "YYYY-MM 按月联网查询和预检；YYYY-MM-DD 单日演练")
		set.shift = flags.String("shift", "", "补哪个场次：上班 / 下班")
		set.shiftTime = flags.String("time", "", "补卡时间（HH:MM，即当天这个场次的正常时间；省略用缺省值）")
		flags.Func("reason", "补卡理由（月度可选，默认「"+config.DefaultMonthlyReapplyReason+"」；显式指定须为非空单行，最多 1000 字；联网预检会发送理由）", func(reason string) error {
			set.reason = &reason
			return nil
		})
		set.formModel = flags.String("form-model", "", "本地导出的补卡表单定义 JSON（离线；与 --fetch-form 互斥）")
		set.fetchForm = flags.Bool("fetch-form", false, "用现有登录态只读拉一次表单定义 getForm（只读，不是申请；与 --form-model 互斥）")
		set.preview = flags.Bool("preview", false, "显式发一次 formData/preview：提交前的校验与审批流程预览（不产生补卡申请记录）")
		set.processCode = flags.String("process-code", "", "单日离线演练用的流程编码（未核实）")
		set.nodeDtos = flags.String("node-dtos", "", "单日离线演练用的审批流节点 JSON 文件（未核实）")
		set.confirm = flags.Bool("confirm", false, "组装并打印加密后的请求体（只打印密文，不回显表单与凭据；本阶段绝不提交）")
		set.submit = flags.Bool("submit", false, "仅 YYYY-MM：真实提交逐条预检通过的申请（默认不提交）")
		set.dryRun = flags.Bool("dry-run", false, "优先于 --submit 和 --confirm；月度仍联网预检，绝不提交")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "configs":
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.showSecrets = flags.Bool("show-secrets", false, "显示敏感项的真实值（默认打码）")
		set.sets = &setValues{}
		flags.Var(set.sets, "set", "更新 .env 里的配置项，写法：--set KEY=VALUE（可写多次）")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "mcp-serve":
		set.readOnly = flags.Bool("read-only", false, "只注册只读工具（查状态/考勤点/考勤历史/通讯录）；写工具不注册")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "web-serve":
		set.addr = flags.String("addr", "127.0.0.1:8080", "监听地址（默认只绑 loopback；改成 0.0.0.0 会暴露本机服务）")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	default:
		// 未知子命令由 main 处理，这里先给一个通用集合。
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")
	}
	return flags, set
}

// options 把已注册的 flag 收成 cli.Options。
// 没有注册的 flag 取零值。
func (s *flagSet) options() cli.Options {
	options := cli.Options{}
	if s.dryRun != nil {
		options.DryRun = *s.dryRun
	}
	if s.noDelay != nil {
		options.NoDelay = *s.noDelay
	}
	if s.noProbe != nil {
		options.NoProbe = *s.noProbe
	}
	if s.printOnly != nil {
		options.PrintOnly = *s.printOnly
	}
	if s.jsonOut != nil {
		options.JSONOut = *s.jsonOut
	}
	if s.passStdin != nil {
		options.PassStdin = *s.passStdin
	}
	if s.phone != nil {
		options.Phone = *s.phone
	}
	if s.user != nil {
		options.User = *s.user
	}
	if s.pass != nil {
		options.Pass = *s.pass
	}
	if s.at != nil {
		options.At = *s.at
	}
	if s.scheduleAt != nil {
		options.ScheduleAt = *s.scheduleAt
	}
	if s.scheduleForce != nil {
		options.ScheduleForce = *s.scheduleForce
	}
	if s.scheduleDays != nil {
		options.Days = *s.scheduleDays
	}
	if s.scheduleLast != nil {
		options.ScheduleLast = *s.scheduleLast
	}
	if s.scheduleFailed != nil {
		options.ScheduleFailed = *s.scheduleFailed
	}
	if s.scheduleToday != nil {
		options.ScheduleToday = *s.scheduleToday
	}
	if s.scheduleTomorrow != nil {
		options.ScheduleTomorrow = *s.scheduleTomorrow
	}
	if s.scheduleFrom != nil {
		options.ScheduleFrom = *s.scheduleFrom
	}
	if s.scheduleTo != nil {
		options.ScheduleTo = *s.scheduleTo
	}
	if s.scheduleShift != nil {
		options.ScheduleShift = *s.scheduleShift
	}
	if s.scheduleReason != nil {
		options.ScheduleReason = *s.scheduleReason
	}
	if s.use != nil {
		options.Use = *s.use
	}
	if s.sets != nil {
		options.Sets = s.sets.items
	}
	if s.showSecrets != nil {
		options.ShowSecrets = *s.showSecrets
	}
	if s.addr != nil {
		options.Addr = *s.addr
	}
	if s.dept != nil {
		options.Dept = *s.dept
	}
	if s.search != nil {
		options.Search = *s.search
	}
	if s.lookupPhone != nil {
		options.LookupPhone = *s.lookupPhone
	}
	if s.recursive != nil {
		options.Recursive = *s.recursive
	}
	if s.refresh != nil {
		options.Refresh = *s.refresh
	}
	if s.showPhone != nil {
		options.ShowPhone = *s.showPhone
	}
	if s.overwriteOwnID != nil {
		options.OverwriteOwnID = *s.overwriteOwnID
	}
	if s.syncPhones != nil {
		options.SyncPhones = *s.syncPhones
	}
	if s.status != nil {
		options.ContactsStatus = *s.status
	}
	if s.diff != nil {
		options.ContactsDiff = *s.diff
	}
	if s.cache != nil {
		options.ContactsCache = *s.cache
	}
	if s.confirmClear != nil {
		options.ContactsConfirmClear = *s.confirmClear
	}
	if s.readOnly != nil {
		options.ReadOnly = *s.readOnly
	}
	if s.month != nil {
		options.Month = *s.month
	}
	if s.days != nil {
		options.Days = *s.days
	}
	if s.noDetails != nil {
		options.SkipDetails = *s.noDetails
	}
	if s.date != nil {
		options.Date = *s.date
	}
	if s.shift != nil {
		options.Shift = *s.shift
	}
	if s.shiftTime != nil {
		options.ShiftTime = *s.shiftTime
	}
	if s.reason != nil {
		options.Reason = *s.reason
		options.ReasonSet = true
	}
	if s.formModel != nil {
		options.FormModel = *s.formModel
	}
	if s.fetchForm != nil {
		options.FetchForm = *s.fetchForm
	}
	if s.preview != nil {
		options.Preview = *s.preview
	}
	if s.processCode != nil {
		options.ProcessCode = *s.processCode
	}
	if s.nodeDtos != nil {
		options.NodeDtos = *s.nodeDtos
	}
	if s.confirm != nil {
		options.Confirm = *s.confirm
	}
	if s.submit != nil {
		options.Submit = *s.submit
	}
	if s.week != nil {
		options.Week = *s.week
	}
	if s.year != nil {
		options.Year = *s.year
	}
	if s.compare != nil {
		options.Compare = *s.compare
	}
	if s.deduct != nil {
		options.Deduct = *s.deduct
	}
	if s.noColor != nil {
		options.NoColor = *s.noColor
	}
	if s.format != nil {
		options.Format = *s.format
	}
	if s.oaType != nil {
		options.OAType = *s.oaType
	}
	if s.oaPage != nil {
		options.OAPage = *s.oaPage
	}
	if s.oaSize != nil {
		options.OASize = *s.oaSize
	}
	if s.oaTitle != nil {
		options.OATitle = *s.oaTitle
	}
	if s.oaFormInstID != nil {
		options.OAFormInstID = *s.oaFormInstID
	}
	if s.oaFormKey != nil {
		options.OAFormKey = *s.oaFormKey
	}
	if s.oaProcessInstanceID != nil {
		options.OAProcessInstanceID = *s.oaProcessInstanceID
	}
	return options
}

// verboseEnabled 报告是否要输出更多过程信息。
func (s *flagSet) verboseEnabled() bool {
	return s.verbose != nil && *s.verbose
}

// validOAArgs 校验 OA 只读查询的参数。
func validOAArgs(args []string, flags *flag.FlagSet) bool {
	return validFlagOnlyArgs(args, flags)
}

// validAttQueryArgs 校验考勤只读查询的参数，规则与 OA 一样：
// 只接受已注册的开关，不接受位置参数、重复选项与缺失值。
func validAttQueryArgs(args []string, flags *flag.FlagSet) bool {
	return validFlagOnlyArgs(args, flags)
}

// validFlagOnlyArgs 只放行「已注册的开关 + 它的值」：
// 位置参数、未知开关、重复开关、缺值、值长得像开关的一律拒绝。
// --help / -h 只在它排在最后时放行，交给后面的解析去出用法。
func validFlagOnlyArgs(args []string, flags *flag.FlagSet) bool {
	seen := make(map[string]bool)
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--help" || arg == "-h" {
			return index == len(args)-1
		}
		if !strings.HasPrefix(arg, "-") {
			return false
		}
		name, value, inline := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		item := flags.Lookup(name)
		if item == nil || seen[name] {
			return false
		}
		seen[name] = true
		if isBoolFlag(item) {
			continue
		}
		if !inline {
			index++
			if index >= len(args) {
				return false
			}
			value = args[index]
		}
		if trimmed := strings.TrimSpace(value); trimmed == "" || strings.HasPrefix(trimmed, "-") {
			return false
		}
	}
	return true
}

// flag 会用最后一次取值覆盖前值。场次查询不接受重复开关或显式空月份。
func validSlotArgs(args []string, flags *flag.FlagSet, month string) bool {
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		name, _, inline := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		item := flags.Lookup(name)
		if item == nil || seen[name] {
			return false
		}
		seen[name] = true
		if !inline && !isBoolFlag(item) {
			i++
		}
	}
	return !seen["month"] || (month != "" && month == strings.TrimSpace(month))
}

func validReapplyArgs(args []string, flags *flag.FlagSet, options cli.Options) bool {
	monthly := len(options.Date) == len("2006-01")
	seen := make(map[string]bool)
	for index := 0; index < len(args); index++ {
		arg := args[index]
		name, _, inline := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		item := flags.Lookup(name)
		if item == nil || seen[name] || !strings.HasPrefix(arg, "-") {
			return false
		}
		seen[name] = true
		if monthly {
			if name == "dry-run" && inline {
				return false
			}
			switch name {
			case "date", "reason", "json", "verbose", "dry-run", "submit":
			default:
				return false
			}
		}
		if name == "submit" && (!monthly || arg != "--submit") {
			return false
		}
		if _, boolean := item.Value.(interface{ IsBoolFlag() bool }); !boolean && !inline {
			index++
			if index >= len(args) || strings.HasPrefix(args[index], "-") {
				return false
			}
		}
	}
	return true
}

func validContactFlags(args []string, flags *flag.FlagSet, options cli.Options) bool {
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		name, _, inline := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		f := flags.Lookup(name)
		if f == nil || seen[name] {
			return false
		}
		seen[name] = true
		if options.ContactsConfirmClear {
			switch name {
			case "cache", "confirm-clear", "json", "verbose":
			default:
				return false
			}
		}
		if _, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok && !inline {
			i++
		}
	}
	return !seen["confirm-clear"] || options.ContactsCache
}

func decimalFlag(flags *flag.FlagSet, name string, value int, help string) *int {
	flags.Func(name, help, func(raw string) error {
		n, err := strconv.Atoi(raw)
		value = n
		return err
	})
	return &value
}
