package schedule

import (
	"encoding/csv"
	"os"
	"strings"
)

// 改名前留下的旧任务要能清掉：新旧两个任务同时挂着的话，一天会打两次卡。
//
// 旧的 launchd 标识要么带个人前缀（形如 com.<用户名>.qmc-sign），
// 要么是上一版统一标识 com.qmc.auto-sign。个人前缀不能写进仓库，
// 所以只记「结尾」这一段，靠模式去认旧任务。

// legacyLabelSuffixes 是旧标识的结尾。
// LaunchAgents 目录里凡是标识以这些结尾的 plist，都当成旧任务清掉。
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

// findLegacyPlistLabels 列出目录里属于旧任务的 plist 名（去掉 .plist 后缀）。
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

// findLegacyTaskNames 从任务计划程序的任务名里挑出旧任务。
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
