package schedule

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"

	"howett.net/plist"
)

// 改名前留下的旧任务要能清掉：新旧两个任务同时挂着的话，一天会打两次卡。
//
// 旧的 launchd 标识要么带个人前缀（形如 com.<用户名>.qmc-sign），
// 要么是上一版统一标识 com.qmc.auto-sign。个人前缀不能写进仓库，
// 所以只记「结尾」这一段，靠模式去认旧任务。
// 后缀只是候选：动手删之前还要核对任务内容确实属于本工具，
// 别人起的同后缀任务、只是名字像旧版的任务都不能删。

// legacyLabelSuffixes 是旧标识的结尾。
// LaunchAgents 目录里凡是标识以这些结尾的 plist，都是旧任务候选。
var legacyLabelSuffixes = []string{".qmc-sign", ".auto-sign"}

// legacySystemdUnitNames 是 systemd unit 用过的旧基名。
var legacySystemdUnitNames = []string{"qmc-sign", "qmc-auto-sign"}

// legacyCronTaskNames 是 crontab 块标记用过的旧短名。
var legacyCronTaskNames = []string{"qmc-sign", "qmc-auto-sign"}

// isLegacyLabel 判断一个标识是不是改名前留下的旧标识。
// 当前标识不算：它就是每次装任务都要写的那份。
func isLegacyLabel(label string) bool {
	if label == "" || label == taskLabel {
		return false
	}
	for _, suffix := range legacyLabelSuffixes {
		if strings.HasSuffix(label, suffix) {
			return true
		}
	}
	return false
}

// launchdTaskActions 是 plist 里能装可执行命令的键。
// 本工具只写 ProgramArguments，但读旧任务时把 Program 也算上，
// 有的旧版本可能用单个 Program 字段。
var launchdTaskActions = []string{"Program", "ProgramArguments"}

// quoteSet 是匹配命令串时要先剥掉的引号与空白。
// 旧任务的 cmd 包装把二进制路径包在引号里，直接按空格分段会带出引号。
const quoteSet = "\"' \t"

// parseProgramStrings 从 plist 里取出任务会执行的命令串。
// Program 是单个字符串，ProgramArguments 是字符串数组。
// 解析失败时返回 nil：无法证明归属，就不能当成本工具的任务。
func parseProgramStrings(data []byte) []string {
	var document map[string]any
	if _, err := plist.Unmarshal(data, &document); err != nil {
		return nil
	}
	var items []string
	for _, key := range launchdTaskActions {
		value, ok := document[key]
		if !ok || value == nil {
			continue
		}
		switch typed := value.(type) {
		case string:
			if typed != "" {
				items = append(items, typed)
			}
		case []any:
			for _, element := range typed {
				if text, ok := element.(string); ok && text != "" {
					items = append(items, text)
				}
			}
		}
	}
	return items
}

// launchdClaimsLegacyTask 判断 plist 是否既挂着旧标识、又确实由本工具的
// 二进制执行。旧版本生成的 plist 就是这两条特征；缺任何一条都只当候选，
// 保留文件并提示用户自己确认。
func launchdClaimsLegacyTask(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return legacyTaskActionClaimed(parseProgramStrings(data))
}

// legacyTaskActionClaimed 判断一段任务命令是否指向本工具的二进制。
// 三种历史文件名都算：qmc（现在的名字）、qmc-cli 与 qmc-attendance（曾用名）。
// 参数里混着本工具路径的（比如包装脚本调它）也算。
func legacyTaskActionClaimed(items []string) bool {
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		trimmed = strings.Trim(trimmed, quoteSet)
		for _, segment := range strings.Fields(trimmed) {
			base := strings.Trim(strings.TrimSpace(filepath.Base(strings.TrimSpace(segment))), quoteSet)
			switch base {
			case runtimeBinaryName(), "qmc-cli", "qmc-attendance",
				"qmc.exe", "qmc-cli.exe", "qmc-attendance.exe":
				return true
			}
		}
	}
	return false
}

// findLegacyPlistLabels 列出目录里属于旧任务的 plist 名（去掉 .plist 后缀）。
// 只是「标识像旧任务」的候选清单，删之前还要过内容核对。
func findLegacyPlistLabels(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var labels []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".plist") {
			continue
		}
		label := strings.TrimSuffix(entry.Name(), ".plist")
		if isLegacyLabel(label) {
			labels = append(labels, label)
		}
	}
	return labels
}

// findLegacyTaskNames 从任务计划程序的任务名里挑出旧任务候选。
func findLegacyTaskNames(names []string) []string {
	var legacy []string
	for _, name := range names {
		if isLegacyLabel(name) {
			legacy = append(legacy, name)
		}
	}
	return legacy
}

// parseTaskNames 从 schtasks 的 CSV 输出里读出任务名。
func parseTaskNames(output string) []string {
	reader := csv.NewReader(strings.NewReader(output))
	reader.FieldsPerRecord = -1
	var names []string
	for {
		record, err := reader.Read()
		if err != nil {
			break
		}
		if len(record) == 0 || record[0] == "" {
			continue
		}
		names = append(names, record[0])
	}
	return names
}
