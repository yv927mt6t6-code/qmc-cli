package schedule

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/runstore"
)

// automationNow 是自动化管理用的时钟，测试里换成固定时间。
var automationNow = time.Now

// isAutomation 报告子命令是否属于自动化管理（只动本地记录库，不碰系统定时任务）。
func isAutomation(action string) bool {
	switch action {
	case "history", "next", "pause", "resume", "rules":
		return true
	}
	return false
}

// runAutomation 分发自动化管理的五个子命令：先校验参数，再开本地记录库。
func runAutomation(cfg *config.Config, action string, options Options) int {
	if !isAutomation(action) {
		return 2
	}
	if code := validateAutomation(action, options); code != 0 {
		return code
	}
	switch action {
	case "history":
		return runHistory(cfg, options)
	case "pause", "resume":
		return runPause(cfg, action, options)
	case "rules":
		return runRules(cfg, options)
	}
	return runNext(cfg, options)
}

// validateAutomation 提前拒绝非法参数组合；返回 0 表示合法。
func validateAutomation(action string, options Options) int {
	reject := func(message string) int {
		fmt.Println(message)
		fmt.Println(usageOf(action))
		return 2
	}
	usesDates := options.Today || options.Tomorrow || strings.TrimSpace(options.From) != "" || strings.TrimSpace(options.To) != "" ||
		strings.TrimSpace(options.Shift) != "" || strings.TrimSpace(options.Reason) != ""
	switch action {
	case "history":
		if usesDates {
			return reject("qmc schedule history 只接受 --days / --last / --failed / --json")
		}
		if options.Days < 0 || options.DaysSet && options.Days == 0 || options.Days > config.MaxRunHistoryDays {
			return reject("--days 应为 1-90")
		}
	case "next":
		if usesDates || options.Last || options.Failed {
			return reject("qmc schedule next 只接受 --days / --json")
		}
		if options.Days < 0 || options.DaysSet && options.Days == 0 || options.Days > config.MaxNextDays {
			return reject("--days 应为 1-31")
		}
	case "pause", "resume":
		if action == "resume" && strings.TrimSpace(options.Reason) != "" {
			return reject("--reason 只用于 qmc schedule pause")
		}
		if options.DaysSet || options.Days != 0 || options.JSON || options.Last || options.Failed {
			return reject("qmc schedule " + action + " 只接受 --today / --tomorrow / --from / --to / --shift" + map[bool]string{true: " / --reason", false: ""}[action == "pause"])
		}
		if _, err := resolvePauseRange(options); err != nil {
			return reject(err.Error())
		}
	case "rules":
		if usesDates || options.DaysSet || options.Days != 0 || options.Last || options.Failed {
			return reject("qmc schedule rules 只接受 --json")
		}
	}
	return 0
}

func usageOf(action string) string {
	switch action {
	case "history":
		return HistoryUsage
	case "next":
		return NextUsage
	case "pause", "resume":
		return PauseUsage
	}
	return "用法：qmc schedule rules [--json]"
}

// openAutomationStore 打开 .env 旁边的记录库；打不开时打印原因并返回退出码。
func openAutomationStore(cfg *config.Config, options Options) (*runstore.Store, int) {
	store, err := runstore.Open(cfg.EnvFile)
	if err != nil {
		printAutomationProblem(options, "打开本地记录库失败: "+err.Error())
		return nil, 1
	}
	return store, 0
}

// printAutomationProblem 在 JSON 模式写到标准错误，否则写到标准输出。
func printAutomationProblem(options Options, message string) {
	if options.JSON {
		fmt.Fprintln(os.Stderr, message)
		return
	}
	fmt.Println(message)
}

// accountLabel 是输出里显示的账号标识：只取摘要前 12 位，足以区分账号又不暴露信息。
func accountLabel(cfg *config.Config) string {
	key := cfg.AccountKey()
	if len(key) > 12 {
		return key[:12]
	}
	return key
}

// automationJSON 以缩进 JSON 输出结果。
func automationJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	err := encoder.Encode(value)
	if err != nil {
		fmt.Fprintln(os.Stderr, "JSON 写出失败:", err)
	}
	return err
}
