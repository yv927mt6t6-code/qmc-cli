package schedule

import (
	"fmt"
	"howett.net/plist"
	"os"
	"path/filepath"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"strconv"
	"strings"
)

// launchdCalendarItem 是 StartCalendarInterval 里的一项。
type launchdCalendarItem struct {
	Hour   int `plist:"Hour"`
	Minute int `plist:"Minute"`
}

// launchdPlist 是 launchd 定时任务配置的完整结构。
// 字段顺序就是 plist 里键的顺序，改动会让已装的任务与仓库里的样例对不上。
type launchdPlist struct {
	EnvironmentVariables   map[string]string     `plist:"EnvironmentVariables"`
	Label                  string                `plist:"Label"`
	LimitLoadToSessionType string                `plist:"LimitLoadToSessionType"`
	ProcessType            string                `plist:"ProcessType"`
	ProgramArguments       []string              `plist:"ProgramArguments"`
	StandardErrorPath      string                `plist:"StandardErrorPath"`
	StandardOutPath        string                `plist:"StandardOutPath"`
	StartCalendarInterval  []launchdCalendarItem `plist:"StartCalendarInterval"`
	WorkingDirectory       string                `plist:"WorkingDirectory"`
}

// launchdBackend 用 launchd 管定时任务：配置写在
// ~/Library/LaunchAgents/com.qmc.cli.plist。
type launchdBackend struct {
	cfg *config.Config
	run commandRunner
	// force 为真时，任务正在运行也照旧重载或卸载（会打断正在跑的这次签到）。
	force bool
}

// setForce 记下用户有没有给 --force。
func (b *launchdBackend) setForce(force bool) { b.force = force }

// launchdPlistPath 返回 launchd 任务的安装路径。
func launchdPlistPath(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", taskLabel+".plist")
}

// buildLaunchdPlist 生成 launchd 定时任务配置（XML 格式）。
// 二进制固定取运行目录下的 qmc：不能用 os.Executable()，
// 否则 go run 或在源码目录里跑会把临时路径写进 plist，定时任务就指向错的地方。
// 运行目录在 Homebrew 版本目录里时改用稳定链接，升级后依然有效。
func buildLaunchdPlist(projectDir, logDir string, triggers []clock.Clock) (string, error) {
	items := make([]launchdCalendarItem, 0, len(triggers))
	for _, item := range triggers {
		items = append(items, launchdCalendarItem{Hour: item.Hour, Minute: item.Minute})
	}
	paths := resolveRuntimePaths(projectDir)
	document := launchdPlist{
		EnvironmentVariables: map[string]string{
			"PATH": "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin",
		},
		Label:                  taskLabel,
		LimitLoadToSessionType: "Aqua",
		ProcessType:            "Interactive",
		ProgramArguments:       []string{paths.Binary, "att", "auto"},
		StandardErrorPath:      filepath.Join(logDir, "launchd.err.log"),
		StandardOutPath:        filepath.Join(logDir, "launchd.out.log"),
		StartCalendarInterval:  items,
		WorkingDirectory:       paths.WorkDir,
	}
	data, err := plist.MarshalIndent(document, plist.XMLFormat, "\t")
	if err != nil {
		return "", fmt.Errorf("生成 plist 失败: %w", err)
	}
	return string(data), nil
}

// launchdPlistBinary 读回已装 plist 里指向的二进制路径；读不到返回空串。
func launchdPlistBinary(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var document launchdPlist
	if _, err := plist.Unmarshal(data, &document); err != nil {
		return ""
	}
	if len(document.ProgramArguments) == 0 {
		return ""
	}
	return document.ProgramArguments[0]
}

// parseLaunchdPID 从 `launchctl list <标识>` 的输出里读出正在运行的进程号。
// 每行是「PID 状态 标识」：正在运行时第一列是数字，没运行时是「-」。
// 找不到本任务那一行、或者第一列不是正整数，就返回 0（当作没在跑）。
func parseLaunchdPID(output string) int {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[len(fields)-1] != taskLabel {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			return 0
		}
		return pid
	}
	return 0
}

// runningPID 返回定时任务正在运行的进程号；
// 没在跑、任务没加载或输出读不懂时都返回 0。
func (b *launchdBackend) runningPID() int {
	code, output := b.runner()("list", taskLabel)
	if code != 0 {
		return 0
	}
	return parseLaunchdPID(output)
}

// parseLaunchdTriggers 解析 plist 里的触发时刻；解析不了返回空。
func parseLaunchdTriggers(data []byte) []clock.Clock {
	var document launchdPlist
	if _, err := plist.Unmarshal(data, &document); err != nil {
		return nil
	}
	triggers := make([]clock.Clock, 0, len(document.StartCalendarInterval))
	for _, item := range document.StartCalendarInterval {
		triggers = append(triggers, clock.Clock{Hour: item.Hour, Minute: item.Minute})
	}
	return triggers
}

// Name 返回后端名。
func (b *launchdBackend) Name() string { return "launchd" }

// runner 返回执行 launchctl 的函数；没注入时返回会报错的空实现。
func (b *launchdBackend) runner() commandRunner {
	if b.run != nil {
		return b.run
	}
	return missingRunner("launchctl")
}

// Install 写入 plist 并让 launchd 重新加载。
func (b *launchdBackend) Install() int {
	project := b.cfg.ProjectDir
	if err := checkRuntimeDir(project, b.cfg.EnvFile); err != nil {
		fmt.Printf("%v\n", err)
		return 1
	}
	home := homeDir()
	if home == "" {
		fmt.Println("取不到用户目录")
		return 1
	}
	target := launchdPlistPath(home)
	triggers := triggerTimes(b.cfg, readLaunchdTriggers(project, target))
	blob, err := buildLaunchdPlist(project, b.cfg.LogDir, triggers)
	if err != nil {
		fmt.Printf("%v\n", err)
		return 1
	}
	if err := writeLaunchdPlist(blob, project, target); err != nil {
		fmt.Printf("%v\n", err)
		return 1
	}
	pid := b.runningPID()
	if pid > 0 && !b.force {
		// 重载要 bootout 正在跑的进程：它可能正在等随机签到时刻，
		// 被打断这次卡就丢了。配置已经写盘，等它跑完再重装一次就生效。
		fmt.Printf("定时任务正在运行（PID %d），已更新配置但没有重载；等这次跑完后再执行一次 qmc schedule install 生效\n", pid)
		printTriggers(triggers)
		fmt.Printf("  运行目录: %s\n", project)
		reportDeferredLegacyJobs(home, project)
		return 0
	}
	if pid > 0 {
		fmt.Printf("定时任务正在运行（PID %d），按 --force 立刻重载，会打断当前这次运行\n", pid)
	}
	uid := os.Getuid()
	b.runner()("bootout", fmt.Sprintf("gui/%d/%s", uid, taskLabel))
	code, output := b.runner()("bootstrap", fmt.Sprintf("gui/%d", uid), target)
	if code != 0 {
		fmt.Printf("加载失败: %s\n", output)
		return 1
	}
	if err := SaveBinaryFingerprint(target, fingerprintTarget(project)); err != nil {
		fmt.Printf("%v\n", err)
		return 1
	}
	fmt.Printf("已安装定时任务 → %s\n", target)
	printTriggers(triggers)
	fmt.Printf("  运行目录: %s\n", project)
	b.removeLegacyJobs(home, project)
	return 0
}

// Uninstall 卸载 launchd 任务并删除 plist。
func (b *launchdBackend) Uninstall() int {
	home := homeDir()
	if home == "" {
		fmt.Println("取不到用户目录")
		return 1
	}
	target := launchdPlistPath(home)
	pid := b.runningPID()
	if pid > 0 && !b.force {
		fmt.Printf("定时任务正在运行（PID %d），没有卸载；等这次跑完后再执行一次 qmc schedule uninstall，或加 --force 立刻卸载（会打断当前这次运行）\n", pid)
		return 0
	}
	if pid > 0 {
		fmt.Printf("定时任务正在运行（PID %d），按 --force 立刻卸载，会打断当前这次运行\n", pid)
	}
	uid := os.Getuid()
	b.runner()("bootout", fmt.Sprintf("gui/%d/%s", uid, taskLabel))
	b.removeLegacyJobs(home, b.cfg.ProjectDir)
	if !fileExists(target) {
		fmt.Println("本来就没有安装")
		return 0
	}
	if err := os.Remove(target); err != nil {
		fmt.Printf("移除失败: %v\n", err)
		return 1
	}
	if err := RemoveBinaryFingerprint(target); err != nil {
		fmt.Printf("%v\n", err)
		return 1
	}
	fmt.Printf("已移除 %s\n", target)
	return 0
}

// reportDeferredLegacyJobs 提示还有旧标识任务没清：
// 任务正在运行时跳过了重载，顺手清理旧任务也一并跳过——
// 清理要 bootout 旧任务，同样可能打断正在跑的签到进程。
func reportDeferredLegacyJobs(home, project string) {
	dirs := []string{filepath.Join(home, "Library", "LaunchAgents")}
	if project != "" {
		dirs = append(dirs, project)
	}
	seen := map[string]bool{}
	var labels []string
	for _, dir := range dirs {
		for _, label := range findLegacyPlistLabels(dir) {
			if seen[label] {
				continue
			}
			seen[label] = true
			labels = append(labels, label)
		}
	}
	if len(labels) > 0 {
		fmt.Printf("提示：还有旧标识任务（%s）没清理，等这次跑完后的重装会顺手清掉\n", strings.Join(labels, "、"))
	}
}

// removeLegacyJobs 卸载并删掉改名前留下的旧任务。
// 不清掉的话 launchd 里会同时挂着新旧两个任务，一天打两次卡。
// 标识后缀只是候选：删之前还要核对 plist 的命令确实指向本工具，
// 证据不足（别的程序、没有命令、读不出内容）就保留并报告。
func (b *launchdBackend) removeLegacyJobs(home, project string) {
	uid := os.Getuid()
	dirs := []string{filepath.Join(home, "Library", "LaunchAgents")}
	if project != "" {
		dirs = append(dirs, project)
	}
	for _, dir := range dirs {
		for _, label := range findLegacyPlistLabels(dir) {
			path := filepath.Join(dir, label+".plist")
			if !launchdClaimsLegacyTask(path) {
				fmt.Printf("跳过疑似旧任务（命令不是本工具，未删除）：%s\n", path)
				continue
			}
			b.runner()("bootout", fmt.Sprintf("gui/%d/%s", uid, label))
			if err := os.Remove(path); err != nil {
				fmt.Printf("清理旧任务 %s 失败: %v\n", path, err)
				continue
			}
			fmt.Printf("已清理旧任务: %s\n", path)
		}
	}
}

// Status 打印安装与加载状态，并体检任务指向的二进制还在不在。
func (b *launchdBackend) Status() int {
	project := b.cfg.ProjectDir
	target := launchdPlistPath(homeDir())
	installed := fileExists(target)
	code, output := b.runner()("list", taskLabel)
	fmt.Printf("运行目录: %s\n", project)
	fmt.Printf("定时任务配置: %s（%s）\n", target, installedText(installed))
	if code == 0 {
		fmt.Println("加载状态: 已加载")
	} else {
		fmt.Println("加载状态: 未加载")
	}
	pid := 0
	if code == 0 {
		pid = parseLaunchdPID(output)
	}
	printRunningStatus(pid)
	printTriggers(triggerTimes(b.cfg, readLaunchdTriggers(project, target)))
	return b.checkInstalledBinary(target, installed)
}

// checkInstalledBinary 体检已装任务指向的二进制还在不在。
// 「装了但跑不起来」最容易悄悄发生：升级后版本目录被换掉，
// 任务还挂着，但到点执行会失败。这种情况必须显眼，退出码也要非零。
func (b *launchdBackend) checkInstalledBinary(target string, installed bool) int {
	if !installed {
		return 0
	}
	binary := launchdPlistBinary(target)
	if binary == "" {
		return 0
	}
	exitCode := 0
	if !executableFile(binary) {
		fmt.Printf("定时任务指向的二进制不存在（升级后路径可能已变化）：%s\n", binary)
		fmt.Println("请重新安装：qmc schedule install")
		exitCode = 1
	}
	if executableFile(binary) && isCellarVersionPath(binary) {
		fmt.Println("提示：定时任务指向 Homebrew 版本目录，升级后可能失效；重新安装一次即可换成稳定路径：qmc schedule install")
		exitCode = 0
	}
	if executableFile(binary) && (binary == "/opt/homebrew/bin/qmc" || binary == "/usr/local/bin/qmc") {
		fmt.Println("提示：任务指向 Homebrew 稳定链接，升级后仍执行新版二进制")
	}
	return exitCode
}

// Print 打印定时任务的配置内容，不动系统。
func (b *launchdBackend) Print() int {
	project := b.cfg.ProjectDir
	triggers := triggerTimes(b.cfg, readLaunchdTriggers(project, launchdPlistPath(homeDir())))
	blob, err := buildLaunchdPlist(project, b.cfg.LogDir, triggers)
	if err != nil {
		fmt.Printf("%v\n", err)
		return 1
	}
	fmt.Print(blob)
	return 0
}

// readLaunchdTriggers 读回已装任务的触发时刻：
// 先看运行目录里的副本，再看 LaunchAgents 里生效的那份。
func readLaunchdTriggers(project, target string) []clock.Clock {
	for _, path := range []string{filepath.Join(project, taskLabel+".plist"), target} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if triggers := parseLaunchdTriggers(data); len(triggers) > 0 {
			return triggers
		}
	}
	return nil
}

// writeLaunchdPlist 把 plist 写进运行目录和 LaunchAgents 目录。
func writeLaunchdPlist(blob, project, target string) error {
	// 项目目录里留一份副本，方便对着看触发时刻。
	// Homebrew 装的二进制在 /opt/homebrew/bin，那儿用户写不了 ——
	// 写不进去就提醒一句，别把安装整个卡住：生效的是 LaunchAgents 那份。
	if err := os.WriteFile(filepath.Join(project, taskLabel+".plist"), []byte(blob), 0o644); err != nil {
		fmt.Printf("提示：运行目录 %s 里写不了 %s（%v），生效的是 %s 那份\n",
			project, taskLabel+".plist", err, target)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("创建 LaunchAgents 目录失败: %w", err)
	}
	if err := os.WriteFile(target, []byte(blob), 0o644); err != nil {
		return fmt.Errorf("安装 plist 失败: %w", err)
	}
	return nil
}
