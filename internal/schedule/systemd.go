package schedule

import (
	"fmt"
	"os"
	"path/filepath"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/taskid"
	"strings"
)

// systemdUnitName 是 systemd unit 的基名（不含 .service / .timer）。
const systemdUnitName = taskid.Short

// systemdUnitDir 返回用户级 unit 的存放目录。
// systemd 约定：XDG_CONFIG_HOME/systemd/user，没设就用 ~/.config/systemd/user。
func systemdUnitDir() string {
	if base := os.Getenv("XDG_CONFIG_HOME"); base != "" {
		return filepath.Join(base, "systemd", "user")
	}
	return filepath.Join(homeDir(), ".config", "systemd", "user")
}

// systemdAvailable 判断这台机器上有没有 systemd。
// 有 systemd 时才能用 systemctl --user 管定时任务，没有就退回 crontab。
func systemdAvailable() bool {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return false
	}
	return true
}

// buildSystemdService 生成 qmc-cli.service（跑一次 qmc att auto）。
func buildSystemdService(projectDir, logDir string) string {
	var builder strings.Builder
	builder.WriteString("[Unit]\n")
	builder.WriteString("Description=量子密信命令行工具\n")
	builder.WriteString("\n")
	builder.WriteString("[Service]\n")
	builder.WriteString("Type=oneshot\n")
	builder.WriteString("WorkingDirectory=" + projectDir + "\n")
	builder.WriteString("ExecStart=" + runtimeBinary(projectDir) + " att auto\n")
	builder.WriteString("StandardOutput=append:" + filepath.Join(logDir, "systemd.out.log") + "\n")
	builder.WriteString("StandardError=append:" + filepath.Join(logDir, "systemd.err.log") + "\n")
	return builder.String()
}

// buildSystemdTimer 生成 qmc-cli.timer（每天两个时刻各触发一次）。
func buildSystemdTimer(triggers []clock.Clock) string {
	var builder strings.Builder
	builder.WriteString("[Unit]\n")
	builder.WriteString("Description=量子密信命令行工具定时器\n")
	builder.WriteString("\n")
	builder.WriteString("[Timer]\n")
	for _, item := range triggers {
		builder.WriteString(fmt.Sprintf("OnCalendar=*-*-* %02d:%02d:00\n", item.Hour, item.Minute))
	}
	builder.WriteString("Persistent=true\n")
	builder.WriteString("Unit=" + systemdUnitName + ".service\n")
	builder.WriteString("\n")
	builder.WriteString("[Install]\n")
	builder.WriteString("WantedBy=timers.target\n")
	return builder.String()
}

// parseSystemdTriggers 从 timer 文件里读回触发时刻；读不出返回空。
func parseSystemdTriggers(data []byte) []clock.Clock {
	var triggers []clock.Clock
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "OnCalendar=") {
			continue
		}
		value := strings.TrimPrefix(line, "OnCalendar=")
		fields := strings.Fields(value)
		if len(fields) == 0 {
			continue
		}
		parsed, ok := clock.ParseClock(fields[len(fields)-1])
		if !ok {
			continue
		}
		triggers = append(triggers, parsed)
	}
	return triggers
}

// systemdBackend 用 systemd 的用户级 timer 管定时任务。
type systemdBackend struct {
	cfg *config.Config
	run commandRunner
}

// Name 返回后端名。
func (b *systemdBackend) Name() string { return "systemd timer" }

// runner 返回执行 systemctl 的函数；没注入时返回会报错的空实现。
func (b *systemdBackend) runner() commandRunner {
	if b.run != nil {
		return b.run
	}
	return missingRunner("systemctl")
}

// Install 写入 unit 文件并让 systemd 启用 timer。
func (b *systemdBackend) Install() int {
	project := b.cfg.ProjectDir
	if err := checkRuntimeDir(project, b.cfg.EnvFile); err != nil {
		fmt.Printf("%v\n", err)
		return 1
	}
	dir := systemdUnitDir()
	service := filepath.Join(dir, systemdUnitName+".service")
	timer := filepath.Join(dir, systemdUnitName+".timer")
	triggers := triggerTimes(b.cfg, readSystemdTriggers(timer))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Printf("创建 unit 目录失败: %v\n", err)
		return 1
	}
	if err := os.WriteFile(service, []byte(buildSystemdService(project, b.cfg.LogDir)), 0o644); err != nil {
		fmt.Printf("写入 service 失败: %v\n", err)
		return 1
	}
	if err := os.WriteFile(timer, []byte(buildSystemdTimer(triggers)), 0o644); err != nil {
		fmt.Printf("写入 timer 失败: %v\n", err)
		return 1
	}
	if code, output := b.runner()("daemon-reload"); code != 0 {
		fmt.Printf("systemctl daemon-reload 失败: %s\n", output)
		return 1
	}
	if code, output := b.runner()("enable", "--now", systemdUnitName+".timer"); code != 0 {
		fmt.Printf("启用 timer 失败: %s\n", output)
		return 1
	}
	if err := SaveBinaryFingerprint(service, fingerprintTarget(project)); err != nil {
		fmt.Printf("%v\n", err)
		return 1
	}
	fmt.Printf("已安装定时任务 → %s\n", timer)
	printTriggers(triggers)
	fmt.Printf("  运行目录: %s\n", project)
	b.removeLegacyUnits(dir)
	return 0
}

// Uninstall 停用并删除 unit 文件。
func (b *systemdBackend) Uninstall() int {
	dir := systemdUnitDir()
	service := filepath.Join(dir, systemdUnitName+".service")
	timer := filepath.Join(dir, systemdUnitName+".timer")
	b.runner()("disable", "--now", systemdUnitName+".timer")
	if !fileExists(service) && !fileExists(timer) {
		fmt.Println("本来就没有安装")
		return 0
	}
	for _, path := range []string{service, timer} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			fmt.Printf("移除 %s 失败: %v\n", path, err)
			return 1
		}
	}
	if err := RemoveBinaryFingerprint(service); err != nil {
		fmt.Printf("%v\n", err)
		return 1
	}
	b.runner()("daemon-reload")
	b.removeLegacyUnits(dir)
	fmt.Printf("已移除 %s\n", timer)
	return 0
}

// removeLegacyUnits 停用并删掉改名前留下的旧 unit。
// 不清掉的话 systemd 里会同时挂着新旧两个 timer，一天打两次卡。
func (b *systemdBackend) removeLegacyUnits(dir string) {
	for _, name := range legacySystemdUnitNames {
		b.runner()("disable", "--now", name+".timer")
		for _, path := range []string{
			filepath.Join(dir, name+".service"),
			filepath.Join(dir, name+".timer"),
		} {
			if !fileExists(path) {
				continue
			}
			if err := os.Remove(path); err != nil {
				fmt.Printf("清理旧定时任务 %s 失败: %v\n", path, err)
				continue
			}
			fmt.Printf("已清理旧定时任务: %s\n", path)
		}
	}
	b.runner()("daemon-reload")
}

// Status 打印安装与加载状态。
func (b *systemdBackend) Status() int {
	dir := systemdUnitDir()
	timer := filepath.Join(dir, systemdUnitName+".timer")
	installed := fileExists(timer)
	fmt.Printf("运行目录: %s\n", b.cfg.ProjectDir)
	fmt.Printf("定时任务配置: %s（%s）\n", timer, installedText(installed))
	enabledCode, enabled := b.runner()("is-enabled", systemdUnitName+".timer")
	activeCode, active := b.runner()("is-active", systemdUnitName+".timer")
	if enabledCode == 0 {
		fmt.Printf("开机自启: 已启用（%s）\n", enabled)
	} else {
		fmt.Println("开机自启: 未启用")
	}
	if activeCode == 0 {
		fmt.Printf("加载状态: 已加载（%s）\n", active)
	} else {
		fmt.Println("加载状态: 未加载")
	}
	// systemd 后端不做运行中检测：口径与其它后端一致，读不到就显示未运行。
	printRunningStatus(0)
	printTriggers(triggerTimes(b.cfg, readSystemdTriggers(timer)))
	service := filepath.Join(systemdUnitDir(), systemdUnitName+".service")
	if fileExists(timer) && fileExists(service) && executableFile(fingerprintTarget(b.cfg.ProjectDir)) {
		if hasRecord, matches := checkBinaryFingerprint(service, fingerprintTarget(b.cfg.ProjectDir)); hasRecord && !matches {
			fmt.Println("二进制指纹不匹配：已升级，请重新安装：qmc schedule install")
			return 1
		}
	}
	return 0
}

// Print 打印定时任务的配置内容，不动系统。
func (b *systemdBackend) Print() int {
	project := b.cfg.ProjectDir
	timer := filepath.Join(systemdUnitDir(), systemdUnitName+".timer")
	triggers := triggerTimes(b.cfg, readSystemdTriggers(timer))
	fmt.Printf("# %s\n", filepath.Join(systemdUnitDir(), systemdUnitName+".service"))
	fmt.Print(buildSystemdService(project, b.cfg.LogDir))
	fmt.Printf("# %s\n", timer)
	fmt.Print(buildSystemdTimer(triggers))
	return 0
}

// readSystemdTriggers 读回 timer 文件里的触发时刻。
func readSystemdTriggers(path string) []clock.Clock {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return parseSystemdTriggers(data)
}
