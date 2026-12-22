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
// 对外的子命令始终是 install / status / uninstall / print。
package schedule

import (
	"fmt"
	"os"
	"path/filepath"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/taskid"
	"runtime"
	"strings"
)

// Usage 是 qmc schedule 的用法说明。
const Usage = "用法：qmc schedule install|status|uninstall|print"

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

// Command 处理 qmc schedule 的各个子命令。
func Command(cfg *config.Config, action string) int {
	switch action {
	case "install", "uninstall", "status", "print":
	default:
		fmt.Println(Usage)
		return 2
	}
	be := newBackend(cfg)
	switch action {
	case "install":
		return be.Install()
	case "uninstall":
		return be.Uninstall()
	case "status":
		return be.Status()
	case "print":
		return be.Print()
	}
	return 2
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

// triggerTimes 决定触发时刻：沿用已经装好的配置，
// 没装过就按上班窗口起点往前推 3 分钟。
func triggerTimes(cfg *config.Config, existing []clock.Clock) []clock.Clock {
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
	name := "qmc"
	if runtime.GOOS == "windows" {
		name = "qmc.exe"
	}
	return filepath.Join(projectDir, name)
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
