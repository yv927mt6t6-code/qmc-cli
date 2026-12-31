package schedule

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/taskid"
	"strconv"
	"strings"
)

// crontab 里本工具自用的块用注释包起来：
// 装的时候整块替换，卸的时候整块删掉，不碰用户自己写的其它任务。
const (
	cronBlockStart       = "# >>> " + cronTaskName + " >>>"
	cronBlockEnd         = "# <<< " + cronTaskName + " <<<"
	cronFingerprintLabel = taskid.Label + ".binary.sha256"
)

// cronFingerprintLine 把二进制指纹作为块内注释保存，
// 这样 crontab 后端不用另建状态文件。
func cronFingerprintLine(projectDir string) string {
	sum, err := BinaryFingerprint(fingerprintTarget(projectDir))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("# %s %s", cronFingerprintLabel, sum)
}

// buildCronEntries 生成 crontab 里的任务行：每天固定两个时刻各跑一次。
func buildCronEntries(triggers []clock.Clock, projectDir, logDir string) []string {
	command := fmt.Sprintf("cd %s && %s att auto >> %s 2>> %s",
		shellQuote(projectDir),
		shellQuote(runtimeBinary(projectDir)),
		shellQuote(filepath.Join(logDir, "cron.out.log")),
		shellQuote(filepath.Join(logDir, "cron.err.log")),
	)
	entries := make([]string, 0, len(triggers))
	for _, item := range triggers {
		entries = append(entries, fmt.Sprintf("%d %d * * * %s", item.Minute, item.Hour, command))
	}
	return entries
}

// buildCronBlock 生成带标记的 crontab 块。
func buildCronBlock(triggers []clock.Clock, projectDir, logDir string) string {
	var builder strings.Builder
	builder.WriteString(cronBlockStart + "\n")
	for _, entry := range buildCronEntries(triggers, projectDir, logDir) {
		builder.WriteString(entry + "\n")
	}
	// 指纹放在块内：装卸与体检都只读这一段，孤行会在卸载后残留。
	if sum := cronFingerprintLine(projectDir); sum != "" {
		builder.WriteString(sum + "\n")
	}
	builder.WriteString(cronBlockEnd + "\n")
	return builder.String()
}

// parseCronFingerprint 从本工具块里读出安装时记录的指纹。
func parseCronFingerprint(content string) string {
	start, end, found := cronBlockBounds(content)
	if !found {
		return ""
	}
	prefix := "# " + cronFingerprintLabel + " "
	for _, line := range strings.Split(content[start:end], "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(line, prefix))
		}
	}
	return ""
}

// cronBlockBoundsNamed 找出指定名字的块在文本里的起止位置；找不到返回 found=false。
func cronBlockBoundsNamed(content, name string) (int, int, bool) {
	markerStart := "# >>> " + name + " >>>"
	markerEnd := "# <<< " + name + " <<<"
	start := strings.Index(content, markerStart)
	if start < 0 {
		return 0, 0, false
	}
	rest := content[start+len(markerStart):]
	offset := strings.Index(rest, markerEnd)
	if offset < 0 {
		return 0, 0, false
	}
	return start, start + len(markerStart) + offset + len(markerEnd), true
}

// cronBlockBounds 找出本工具当前块的起止位置；找不到返回 found=false。
func cronBlockBounds(content string) (int, int, bool) {
	return cronBlockBoundsNamed(content, cronTaskName)
}

// upsertCronBlock 把本工具的块换成新的；原来没有就追加到末尾。
func upsertCronBlock(content, block string) string {
	start, end, found := cronBlockBounds(content)
	if !found {
		if strings.TrimSpace(content) == "" {
			return block
		}
		return strings.TrimRight(content, "\n") + "\n\n" + block
	}
	return strings.TrimRight(content[:start], "\n") + "\n" + block + strings.TrimLeft(content[end:], "\n")
}

// removeCronBlockNamed 把指定名字的块删掉；本来就没有就原样返回。
func removeCronBlockNamed(content, name string) string {
	start, end, found := cronBlockBoundsNamed(content, name)
	if !found {
		return content
	}
	rest := strings.TrimLeft(content[end:], "\n")
	head := strings.TrimRight(content[:start], "\n")
	if rest == "" {
		return head + "\n"
	}
	if head == "" {
		return rest
	}
	return head + "\n\n" + rest
}

// removeLegacyCronBlocks 把改名前留下的旧块从 crontab 内容里删掉。
// 不清掉的话 crontab 里会同时留着新旧两段，一天打两次卡。
// removeOrphanFingerprints 删掉本工具块外的指纹孤行：旧版本把指纹写在块外，
// 升级后会残留并在卸载时漏删。只动带本工具标签的注释行。
func removeOrphanFingerprints(content string) string {
	var builder strings.Builder
	inside := false
	changed := false
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, cronBlockStart):
			inside = true
		case strings.HasPrefix(trimmed, cronBlockEnd):
			inside = false
		case inside:
		case strings.HasPrefix(trimmed, "# "+cronFingerprintLabel+" "):
			// 旧版本把指纹写在块外：升级时迁移进块里，卸载时才不会残留孤行。
			changed = true
			continue
		}
		builder.WriteString(line + "\n")
	}
	if !changed {
		return content
	}
	return strings.TrimRight(builder.String(), "\n")
}

func removeLegacyCronBlocks(content string) string {
	for _, name := range legacyCronTaskNames {
		content = removeCronBlockNamed(content, name)
	}
	return content
}

// removeCronBlock 把本工具当前的块删掉；本来就没有就原样返回。
func removeCronBlock(content string) string {
	return removeCronBlockNamed(content, cronTaskName)
}

// parseCronTriggers 从 crontab 内容里读回本工具的触发时刻。
func parseCronTriggers(content string) []clock.Clock {
	start, end, found := cronBlockBounds(content)
	if !found {
		return nil
	}
	var triggers []clock.Clock
	for _, line := range strings.Split(content[start:end], "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		minute, errMinute := strconv.Atoi(fields[0])
		hour, errHour := strconv.Atoi(fields[1])
		if errMinute != nil || errHour != nil {
			continue
		}
		triggers = append(triggers, clock.Clock{Hour: hour, Minute: minute})
	}
	return triggers
}

// crontabStore 读写当前用户的 crontab。
type crontabStore interface {
	// List 返回当前 crontab 的内容；一条任务都没有时返回空串。
	List() (string, error)
	// Save 把内容写回当前用户的 crontab。
	Save(content string) error
}

// missingCrontab 是「这台机器上没有 crontab」的占位实现。
type missingCrontab struct{}

// List 返回错误。
func (missingCrontab) List() (string, error) {
	return "", errors.New("当前平台没有 crontab")
}

// Save 返回错误。
func (missingCrontab) Save(string) error {
	return errors.New("当前平台没有 crontab")
}

// cronBackend 用 crontab 管定时任务：
// 自己那段用注释标记包起来，装卸都只动这一段，不碰用户自己写的其它任务。
type cronBackend struct {
	cfg *config.Config
	tab crontabStore
}

// Name 返回后端名。
func (b *cronBackend) Name() string { return "crontab" }

// store 返回读写 crontab 的实现；没注入时返回会报错的占位实现。
func (b *cronBackend) store() crontabStore {
	if b.tab != nil {
		return b.tab
	}
	return missingCrontab{}
}

// Install 把本工具的任务写进 crontab。
func (b *cronBackend) Install() int {
	project := b.cfg.ProjectDir
	if err := checkRuntimeDir(project, b.cfg.EnvFile); err != nil {
		fmt.Printf("%v\n", err)
		return 1
	}
	// 任务命令会把输出重定向到日志目录：先建好（0700），否则 shell 可能
	// 因打不开日志而根本没跑程序。
	if err := os.MkdirAll(b.cfg.LogDir, 0o700); err != nil {
		fmt.Printf("创建日志目录失败: %v\n", err)
		return 1
	}
	current, err := b.store().List()
	if err != nil {
		fmt.Printf("读取 crontab 失败: %v\n", err)
		return 1
	}
	current = removeOrphanFingerprints(removeLegacyCronBlocks(current))
	triggers := triggerTimes(b.cfg, parseCronTriggers(current))
	block := buildCronBlock(triggers, project, b.cfg.LogDir)
	if !strings.Contains(block, cronFingerprintLabel) {
		fmt.Printf("读取二进制指纹失败: %v\n", fingerprintTarget(project))
		return 1
	}
	if err := b.store().Save(upsertCronBlock(current, block)); err != nil {
		fmt.Printf("写入 crontab 失败: %v\n", err)
		return 1
	}
	fmt.Println("已安装定时任务（crontab）")
	printTriggers(triggers)
	fmt.Printf("  运行目录: %s\n", project)
	return 0
}

// Uninstall 把本工具的那段从 crontab 里删掉。
func (b *cronBackend) Uninstall() int {
	current, err := b.store().List()
	if err != nil {
		fmt.Printf("读取 crontab 失败: %v\n", err)
		return 1
	}
	cleaned := removeCronBlock(removeOrphanFingerprints(removeLegacyCronBlocks(current)))
	if cleaned == current {
		fmt.Println("本来就没有安装")
		return 0
	}
	if err := b.store().Save(cleaned); err != nil {
		fmt.Printf("写入 crontab 失败: %v\n", err)
		return 1
	}
	fmt.Println("已移除定时任务（crontab）")
	return 0
}

// Status 打印安装状态。
func (b *cronBackend) Status() int {
	current, err := b.store().List()
	if err != nil {
		fmt.Printf("读取 crontab 失败: %v\n", err)
		return 1
	}
	_, _, found := cronBlockBounds(current)
	project := b.cfg.ProjectDir
	fmt.Printf("运行目录: %s\n", b.cfg.ProjectDir)
	fmt.Printf("定时任务配置: crontab（%s）\n", installedText(found))
	// crontab 后端不做运行中检测：口径与其它后端一致，读不到就显示未运行。
	printRunningStatus(0)
	printTriggers(triggerTimes(b.cfg, parseCronTriggers(current)))
	if found {
		if record := parseCronFingerprint(current); record != "" && executableFile(fingerprintTarget(project)) {
			currentSum, err := BinaryFingerprint(fingerprintTarget(project))
			if err != nil || currentSum != record {
				fmt.Println("二进制指纹不匹配：已升级，请重新安装：qmc schedule install")
				return 1
			}
		}
	}
	return 0
}

// Print 打印定时任务的配置内容，不动系统。
func (b *cronBackend) Print() int {
	project := b.cfg.ProjectDir
	current, err := b.store().List()
	if err != nil {
		current = ""
	}
	triggers := triggerTimes(b.cfg, parseCronTriggers(current))
	fmt.Print(buildCronBlock(triggers, project, b.cfg.LogDir))
	return 0
}
