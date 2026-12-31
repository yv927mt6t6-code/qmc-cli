// Package schedule 管理「定时签到」。
//
// 各平台的定时机制不一样，这里用同一套命令盖住差异：
//
//	macOS       launchd（~/Library/LaunchAgents/*.plist）
//	Linux       systemd 用户级 timer；机器上没有 systemd 时退回 crontab
//	Windows     任务计划程序（schtasks）
//	其它 POSIX  crontab
//
// 文件按两层分：生成配置（plist / unit / crontab / XML）是纯函数，
// 放在没有构建标签的文件里，任何平台都能跑测试；
// 跟系统打交道的 I/O（launchctl / systemctl / crontab / schtasks）
// 放在带构建标签的文件里，按平台隔离。
//
// 自动化管理（执行记录、暂停规则、计划预览）在 history.go / pause.go / next.go。
package schedule

import (
	"fmt"
	"os"
	"path/filepath"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/taskid"
	"runtime"
	"strconv"
	"strings"
)

// Usage 是 qmc schedule 的用法说明。
const Usage = "用法：qmc schedule install|status|uninstall|check|print [--at 上班时刻,下班时刻] [--force]\n" +
	"      qmc schedule history [--days N] [--last] [--failed] [--json]\n" +
	"      qmc schedule next [--days N] [--json]\n" +
	"      qmc schedule pause (--today | --tomorrow | --from YYYY-MM-DD [--to YYYY-MM-DD]) [--shift 上班|下班] [--reason 理由]\n" +
	"      qmc schedule resume (--today | --tomorrow | --from YYYY-MM-DD [--to YYYY-MM-DD]) [--shift 上班|下班]\n" +
	"      qmc schedule rules [--json]"

// taskLabel 是定时任务的统一标识：launchd 的 plist 名、systemd 的 unit 前缀、
// 任务计划程序的任务名都用它。名字都从 internal/taskid 来，别处再抄一份。
const taskLabel = taskid.Label

// cronTaskName 是 crontab 块标记里用的短名。
const cronTaskName = taskid.Short

// commandRunner 执行一条外部命令，返回退出码与输出。
// 各个后端把它当字段注入：生产环境注入真的 launchctl / systemctl / schtasks，
// 测试里注入假的，这样四个平台的逻辑在任何机器上都能测。
type commandRunner func(args ...string) (int, string)

// backend 是各平台定时任务后端。
type backend interface {
	// Name 返回后端名（launchd / systemd / crontab / 任务计划程序）。
	Name() string
	// Install 写入配置并启用定时任务，返回退出码。
	Install() int
	// Uninstall 停用并清理定时任务，返回退出码。
	Uninstall() int
	// Status 打印安装与加载状态，返回退出码。
	Status() int
	// Print 打印定时任务的配置内容，返回退出码。
	Print() int
}

// Options 是 qmc schedule 的参数。
type Options struct {
	// At 是用户在命令行上给的触发时刻（逗号分隔的「时:分」）；没给就是空串。
	At string
	// Force 表示任务正在运行时也照旧重载或卸载：会打断正在跑的那次签到。
	Force bool
	// 以下是自动化管理用的参数（history / next / pause / resume / rules）。
	Days     int
	DaysSet  bool
	JSON     bool
	Last     bool
	Failed   bool
	Today    bool
	Tomorrow bool
	From     string
	To       string
	Shift    string
	Reason   string
}

// Command 处理 qmc schedule 的各个子命令。
func Command(cfg *config.Config, action string, options Options) int {
	switch action {
	case "install", "uninstall", "status", "check", "print",
		"history", "next", "pause", "resume", "rules":
	default:
		fmt.Println(Usage)
		return 2
	}
	// check 只读，不使用任何修改参数。
	if action == "check" && (strings.TrimSpace(options.At) != "" || options.Force) {
		fmt.Println("check 是只读体检，不支持 --at 或 --force")
		fmt.Println(CheckUsage)
		return 2
	}
	// install 之外的子命令不给 --at：改时刻要重新装卸才有意义。
	if action != "install" && strings.TrimSpace(options.At) != "" {
		fmt.Println("--at 只用于 qmc schedule install")
		fmt.Println(Usage)
		return 2
	}
	// --force 只跟着 install / uninstall 走：status 与 print 不动系统，没有东西可强制。
	if options.Force && action != "install" && action != "uninstall" {
		fmt.Println("--force 只用于 qmc schedule install 和 qmc schedule uninstall")
		fmt.Println(Usage)
		return 2
	}
	if isAutomation(action) {
		return runAutomation(cfg, action, options)
	}
	// 旧的五个子命令不认自动化的参数，给了就是敲错了。
	if options.DaysSet || options.Days != 0 || options.JSON || options.Last || options.Failed || options.Today || options.Tomorrow ||
		strings.TrimSpace(options.From) != "" || strings.TrimSpace(options.To) != "" ||
		strings.TrimSpace(options.Shift) != "" || strings.TrimSpace(options.Reason) != "" {
		fmt.Println("--days / --json / --last / --failed / --today / --tomorrow / --from / --to / --shift / --reason 只用于 qmc schedule history、next、pause、resume、rules")
		fmt.Println(Usage)
		return 2
	}
	// 时刻写进 .env 得赶在 newBackend 之前：后端装任务时会读它。
	if action == "install" && strings.TrimSpace(options.At) != "" {
		if err := saveScheduleAt(cfg, options.At); err != nil {
			fmt.Printf("%v\n", err)
			return 2
		}
	}
	be := newBackend(cfg)
	applyForce(be, options.Force)
	switch action {
	case "install":
		return be.Install()
	case "uninstall":
		return be.Uninstall()
	case "status":
		return be.Status()
	case "check":
		return RunCheck(cfg)
	case "print":
		return be.Print()
	}
	return 2
}

// forceAware 是能判断任务是否正在运行、并支持 --force 的后端。
// 目前只有 launchd：重载会杀掉正在等待签到时刻的进程，所以要先问一句。
type forceAware interface {
	setForce(force bool)
}

// applyForce 把 --force 交给支持它的后端；不做运行中检测的后端忽略它。
func applyForce(be backend, force bool) {
	if aware, ok := be.(forceAware); ok {
		aware.setForce(force)
	}
}

// BackendName 返回本机用的定时任务后端名，给用法提示用。
// Linux 上有没有 systemd 决定了走 systemd 还是 crontab，所以要现查。
func BackendName() string {
	switch runtime.GOOS {
	case "darwin":
		return "launchd"
	case "linux":
		if systemdAvailable() {
			return "systemd timer"
		}
		return "crontab"
	case "windows":
		return "任务计划程序"
	default:
		return "crontab"
	}
}

// triggerTimes 决定触发时刻，优先级从高到低：
// .env 里的 QMC_SCHEDULE_AT → 已经装好的配置 → 按窗口推算的默认值。
func triggerTimes(cfg *config.Config, existing []clock.Clock) []clock.Clock {
	if len(cfg.ScheduleAt) > 0 {
		if parsed := parseScheduleAt(cfg.ScheduleAt); len(parsed) == 2 {
			return parsed
		}
	}
	if len(existing) > 0 {
		return existing
	}
	morning := clock.ParseHM(cfg.MorningStart, config.DefaultMorningStart)
	evening := clock.ParseHM(cfg.EveningStart, config.DefaultEveningStart)
	morning = shiftClock(morning.Hour, morning.Minute, -3)
	return []clock.Clock{
		{Hour: morning.Hour, Minute: morning.Minute},
		{Hour: evening.Hour, Minute: evening.Minute},
	}
}

// ParseScheduleAt 解析「上班,下班」两个时刻：逗号分隔，只给一个时另一个用空位。
// 返回的切片固定两项，第二项的 Has 值为 false 表示用户没给。
// 格式不对时返回错误，错误信息用中文说清正确写法。
func ParseScheduleAt(raw string) ([2]ScheduledTime, error) {
	var result [2]ScheduledTime
	text := strings.TrimSpace(raw)
	if text == "" {
		return result, fmt.Errorf("触发时刻不能为空，应写成 --at 08:15,19:20")
	}
	if strings.Count(text, ",") >= 2 {
		return result, fmt.Errorf("触发时刻只能写两个（上班、下班），应写成 --at 08:15,19:20")
	}
	for index, item := range strings.Split(text, ",") {
		// 允许留空：只改一个时刻时，另一个写成空位（例如 ",19:20"）。
		if strings.TrimSpace(item) == "" {
			continue
		}
		parsed, err := ParseTrigger(item)
		if err != nil {
			return result, err
		}
		result[index] = ScheduledTime{Clock: parsed, Given: true}
	}
	if !result[0].Given && !result[1].Given {
		return result, fmt.Errorf("触发时刻不能为空，应写成 --at 08:15,19:20")
	}
	if !result[0].Given || !result[1].Given {
		return result, nil
	}
	return result, nil
}

// ScheduledTime 是一个触发时刻，Given 表示用户这次有没有点名改它。
type ScheduledTime struct {
	clock.Clock
	Given bool
}

// ParseTrigger 解析单个「时:分」，小时 0-23、分钟 0-59，其余都算错。
func ParseTrigger(raw string) (clock.Clock, error) {
	text := strings.TrimSpace(raw)
	parts := strings.Split(text, ":")
	if len(parts) != 2 {
		return clock.Clock{}, fmt.Errorf("触发时刻 %q 格式不对，应写成 HH:MM（例如 08:15）", raw)
	}
	hour, errHour := strconv.Atoi(parts[0])
	minute, errMinute := strconv.Atoi(parts[1])
	if errHour != nil || errMinute != nil {
		return clock.Clock{}, fmt.Errorf("触发时刻 %q 格式不对，应写成 HH:MM（例如 08:15）", raw)
	}
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return clock.Clock{}, fmt.Errorf("触发时刻 %q 超出范围，小时要在 0-23、分钟要在 0-59", raw)
	}
	return clock.Clock{Hour: hour, Minute: minute}, nil
}

// parseScheduleAt 把 .env 里的 QMC_SCHEDULE_AT 读成两个时刻；不合法返回 nil。
func parseScheduleAt(raw string) []clock.Clock {
	spec, _ := config.FindKey("QMC_SCHEDULE_AT")
	if spec.ValidateValue(raw) != nil {
		return nil
	}
	parsed, err := ParseScheduleAt(raw)
	if err != nil || !parsed[0].Given || !parsed[1].Given {
		return nil
	}
	return []clock.Clock{parsed[0].Clock, parsed[1].Clock}
}

// saveScheduleAt 校验并保存触发时刻：只给一个时另一个沿用当前值。
func saveScheduleAt(cfg *config.Config, raw string) error {
	parsed, err := ParseScheduleAt(raw)
	if err != nil {
		return err
	}
	current := currentScheduleAt(cfg)
	if !parsed[0].Given {
		parsed[0] = current[0]
	}
	if !parsed[1].Given {
		parsed[1] = current[1]
	}
	value := fmt.Sprintf("%s,%s", parsed[0].String(), parsed[1].String())
	if err := config.SaveValue(cfg, "QMC_SCHEDULE_AT", value); err != nil {
		return err
	}
	cfg.ScheduleAt = value
	return nil
}

// currentScheduleAt 返回现在生效的两个触发时刻：优先 .env，其次按窗口推算。
func currentScheduleAt(cfg *config.Config) [2]ScheduledTime {
	times := triggerTimes(cfg, nil)
	return [2]ScheduledTime{
		{Clock: times[0], Given: true},
		{Clock: times[1], Given: true},
	}
}

// shiftClock 把「时:分」整体偏移若干分钟。
func shiftClock(hour, minute, delta int) clock.Clock {
	total := (hour*60 + minute + delta) % 1440
	if total < 0 {
		total += 1440
	}
	return clock.Clock{Hour: total / 60, Minute: total % 60}
}

// runtimeBinary 返回运行目录里的二进制路径。
func runtimeBinary(projectDir string) string {
	return filepath.Join(projectDir, runtimeBinaryName())
}

// runtimeBinaryName 返回二进制文件名：Windows 上带 .exe 后缀。
func runtimeBinaryName() string {
	if runtime.GOOS == "windows" {
		return "qmc.exe"
	}
	return "qmc"
}

// checkRuntimeDir 检查运行目录里该有的东西在不在。
// 缺了就别装：装出来的任务指向不存在的文件，比不装还糟。
//
// 二进制在运行目录里，.env 在它固定的位置（~/.config/qmc/.env）——
// 两者不是同一个目录，所以要分开检查。
func checkRuntimeDir(projectDir, envFile string) error {
	binary := runtimeBinary(projectDir)
	if info, err := os.Stat(binary); err != nil || info.IsDir() {
		return fmt.Errorf("运行目录里没有 %s：请先在该目录放好编译产物（make install）", binary)
	}
	if _, err := os.Stat(envFile); err != nil {
		return fmt.Errorf("找不到配置文件 %s：定时任务要读它，先把 .env 放过去（cp .env.example %s）", envFile, envFile)
	}
	return nil
}

// printTriggers 打印触发时刻。
func printTriggers(triggers []clock.Clock) {
	for _, item := range triggers {
		fmt.Printf("  触发时刻: %02d:%02d\n", item.Hour, item.Minute)
	}
}

// printRunningStatus 打印运行状态一行，各后端口径一致：
// 有进程号就是「运行中（PID n）」，读不到就按「未运行」显示。
func printRunningStatus(pid int) {
	if pid > 0 {
		fmt.Printf("运行状态: 运行中（PID %d）\n", pid)
		return
	}
	fmt.Println("运行状态: 未运行")
}

// shellQuote 把路径包成 shell 里安全的单引号形式。
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// fileExists 判断路径是否存在且是普通文件。
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// installedText 把「装没装」写成中文。
func installedText(installed bool) string {
	if installed {
		return "已安装"
	}
	return "未安装"
}

// homeDir 返回用户主目录，取不到就用空串（调用方自己报错）。
func homeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// missingRunner 返回一个「命令不存在」的 runner。
// 后端没注入 runner 时用它兜底，免得空指针 panic。
func missingRunner(name string) commandRunner {
	return func(args ...string) (int, string) {
		return 1, "当前平台没有 " + name
	}
}
