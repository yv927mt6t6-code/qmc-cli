package main

import (
	"flag"
	"io"

	"qmc-attendance/internal/cli"
)

// knownCommands 是全部子命令，顺序按用途分组。
// main 用它判断子命令是否存在，测试用它跟文档核对。
var knownCommands = []string{
	"auto", "checkin",
	"doctor", "status", "list", "contacts",
	"urgent",
	"configs",
	"login",
	"notify-test", "schedule", "version",
	"mcp-serve",
	"web-serve",
}

// renamedCommands 记着改过名的老命令：用户敲老名字时直接告诉他新名字。
var renamedCommands = map[string]string{
	"query":     "status",
	"points":    "list",
	"check":     "status",
	"locations": "list",
}

// removedCommands 记着已经删掉的命令：用户敲老名字时告诉他该用哪个替代。
var removedCommands = map[string]string{
	"submit": "签到请用 `qmc checkin`（完整流程用 `qmc auto`）",
	"probe":  "凭据体检请用 `qmc doctor`",
}

// commandNotes 是某些子命令需要额外补一句的话。
var commandNotes = map[string]string{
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
	return false
}

// flagSet 收集各子命令可能用到的 flag 指针。
// 只给当前子命令注册它真正用得到的 flag，
// 这样 `qmc list --help` 里不会再冒出 `--at` 这种无关参数。
type flagSet struct {
	dryRun        *bool
	noDelay       *bool
	noProbe       *bool
	printOnly     *bool
	jsonOut       *bool
	passStdin     *bool
	verbose       *bool
	phone         *string
	user          *string
	pass          *string
	at            *string
	scheduleAt    *string
	scheduleForce *bool
	use           *string
	sets          *setValues
	showSecrets   *bool
	addr          *string
	dept          *string
	search        *string
	lookupPhone   *string
	recursive     *bool
	refresh       *bool
	showPhone     *bool
	syncPhones    *bool
	person        *string
	group         *string
	message       *string
	userID        *string
	groupID       *string
	msgID         *string
	msgTime       *string
	readOnly      *bool
}

// newFlagSet 按子命令注册 flag。
func newFlagSet(command string) (*flag.FlagSet, *flagSet) {
	flags := flag.NewFlagSet("qmc "+command, flag.ContinueOnError)
	// 标准库默认会把「未知参数」和用法打到 stderr，
	// 这里关掉，由 main 统一决定打到哪里、用什么格式。
	flags.SetOutput(io.Discard)
	flags.Usage = func() {}
	set := &flagSet{}
	switch command {
	case "auto":
		set.dryRun = flags.Bool("dry-run", false, "走完整流程但不真的签到")
		set.noDelay = flags.Bool("no-delay", false, "跳过随机等待，立刻执行")
		set.noProbe = flags.Bool("no-probe", false, "不探测 token 可用性，直接用现成的")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "doctor", "status", "notify-test":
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

	case "checkin":
		set.at = flags.String("at", "", "在哪个考勤点签到")
		set.dryRun = flags.Bool("dry-run", false, "只演练，不真的提交")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "list":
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
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.showPhone = flags.Bool("show-phone", false, "显示完整手机号（默认打码）")
		set.syncPhones = flags.Bool("sync-phones", false, "批量补齐缺失手机号并保存到 contact_phones 表（每次请求间隔 2 秒）")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "urgent":
		set.person = flags.String("person", "", "给谁发加急：姓名（优先精确匹配，再模糊）或 IM 用户 id")
		set.group = flags.String("group", "", "给哪个群发加急：群名或群 id")
		set.dept = flags.String("dept", "", "给哪个部门的全部联系人发加急：部门名（支持部分匹配）或部门 id")
		set.userID = flags.String("user-id", "", "person 命中多人时用这个 IM 用户 id 精确指定")
		set.groupID = flags.String("group-id", "", "group 命中多个群时用这个群 id 精确指定")
		set.message = flags.String("message", "", "加急内容（必填）")
		set.msgID = flags.String("msg-id", "", "被加急 IM 消息的 messageUId（必填）")
		set.msgTime = flags.String("msg-time", "", "被加急消息的 createTime，毫秒时间戳（必填）")
		set.dryRun = flags.Bool("dry-run", false, "只打印将要发送的请求，不调接口")
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "schedule":
		set.scheduleAt = flags.String("at", "", "触发时刻，上班、下班各一个，逗号分隔，例如 --at 08:15,19:20")
		set.scheduleForce = flags.Bool("force", false, "任务正在运行时也照旧重载或卸载（会打断正在跑的这次签到）")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "configs":
		set.jsonOut = flags.Bool("json", false, "以 JSON 输出，便于脚本消费")
		set.showSecrets = flags.Bool("show-secrets", false, "显示敏感项的真实值（默认打码）")
		set.sets = &setValues{}
		flags.Var(set.sets, "set", "更新 .env 里的配置项，写法：--set KEY=VALUE（可写多次）")
		set.verbose = flags.Bool("verbose", false, "输出更多过程信息")

	case "mcp-serve":
		set.readOnly = flags.Bool("read-only", false, "只注册只读工具（查状态/考勤点/通讯录）；写工具不注册")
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
	if s.syncPhones != nil {
		options.SyncPhones = *s.syncPhones
	}
	if s.person != nil {
		options.Person = *s.person
	}
	if s.group != nil {
		options.Group = *s.group
	}
	if s.message != nil {
		options.Message = *s.message
	}
	if s.userID != nil {
		options.UserID = *s.userID
	}
	if s.groupID != nil {
		options.GroupID = *s.groupID
	}
	if s.msgID != nil {
		options.MsgID = *s.msgID
	}
	if s.msgTime != nil {
		options.MsgTime = *s.msgTime
	}
	if s.readOnly != nil {
		options.ReadOnly = *s.readOnly
	}
	return options
}

// verboseEnabled 报告是否要输出更多过程信息。
func (s *flagSet) verboseEnabled() bool {
	return s.verbose != nil && *s.verbose
}
