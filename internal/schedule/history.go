package schedule

import (
	"fmt"
	"time"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/runstore"
)

// HistoryUsage 是 qmc schedule history 的用法。
const HistoryUsage = "用法：qmc schedule history [--days N] [--last] [--failed] [--json]（默认最近 7 天）"

// historyNote 说明记录的边界：只记本机自动签到，不倒推旧数据，不是服务端考勤记录。
const historyNote = "只记录本机 qmc att auto / qmc auto 的执行，保存在 .env 旁的 runs.data；" +
	"升级前的执行不会倒推，没有记录不等于当时未启动。服务端考勤记录请用 qmc att history。"

// runRecord 是一条执行记录的 JSON 形态。
type runRecord struct {
	ID         int64  `json:"id"`
	StartedAt  string `json:"started_at"`
	EndedAt    string `json:"ended_at"`
	Status     string `json:"status"`
	StatusText string `json:"status_text"`
	Version    string `json:"version"`
	PID        int    `json:"pid"`
	Shift      string `json:"shift"`
	Wait       int    `json:"wait_seconds"`
	PlannedAt  string `json:"planned_at"`
	Reason     string `json:"reason"`
	Detail     string `json:"detail"`
	Submit     string `json:"submit"`
	Review     string `json:"review"`
	Notify     string `json:"notify"`
}

// historyReport 是 qmc schedule history 的 JSON 形态。
type historyReport struct {
	AsOf       string      `json:"as_of"`
	Account    string      `json:"account"`
	Days       int         `json:"days"`
	Last       bool        `json:"last"`
	FailedOnly bool        `json:"failed_only"`
	From       string      `json:"from"`
	To         string      `json:"to"`
	Note       string      `json:"note"`
	Runs       []runRecord `json:"runs"`
}

// runHistory 列出本机自动签到的执行记录。
// 退出码：0 正常（包括没有记录）；1 记录库读不出来；2 参数错误（在 validateAutomation 里拦）。
func runHistory(cfg *config.Config, options Options) int {
	days := options.Days
	if days == 0 {
		days = config.DefaultRunHistoryDays
	}
	now := automationNow()
	store, code := openAutomationStore(cfg, options)
	if store == nil {
		return code
	}
	defer store.Close()
	account := cfg.AccountKey()
	// 「最近 N 天」= 今天与之前的 N-1 天，从当天零点算起。
	since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -(days - 1))
	filter := runstore.RunFilter{Since: since, Last: options.Last, Failed: options.Failed}
	runs, err := store.ListRuns(account, filter, now, processAlive)
	if err != nil {
		printAutomationProblem(options, "读取执行记录失败: "+err.Error())
		return 1
	}
	report := historyReport{
		AsOf: now.Format(time.RFC3339), Account: accountLabel(cfg), Days: days,
		Last: options.Last, FailedOnly: options.Failed,
		From: since.Format(time.DateOnly), To: now.Format(time.DateOnly),
		Note: historyNote, Runs: []runRecord{},
	}
	for _, run := range runs {
		status := run.Status(now, processAlive)
		report.Runs = append(report.Runs, runRecord{
			ID: run.ID, StartedAt: formatStamp(run.StartedAt), EndedAt: formatStamp(run.EndedAt),
			Status: status, StatusText: runstore.StatusText(status), Version: run.Version, PID: run.PID,
			Shift: runstore.ShiftText(run.Slot), Wait: run.WaitSeconds, PlannedAt: formatStamp(run.PlannedAt),
			Reason: run.Reason, Detail: run.Detail, Submit: run.Submit, Review: run.Review, Notify: run.Notify,
		})
	}
	if options.JSON {
		if err := automationJSON(report); err != nil {
			return 1
		}
		return 0
	}
	printHistoryText(report)
	return 0
}

// processAlive 报告进程号是否还活着；历史记录靠它区分「运行中」与「未完成」。
var processAlive = runstore.ProcessAlive

func formatStamp(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format(time.RFC3339)
}

func displayStamp(value time.Time) string {
	if value.IsZero() {
		return "-"
	}
	return value.Format("2006-01-02 15:04:05")
}

func orDash(text string) string {
	if text == "" {
		return "-"
	}
	return text
}

// printHistoryText 按人读的格式打印；字段顺序与 JSON 一致。
func printHistoryText(report historyReport) {
	fmt.Printf("自动签到执行记录（最近 %d 天：%s 至 %s；账号 %s）\n", report.Days, report.From, report.To, report.Account)
	if report.Last {
		fmt.Println("筛选：只看最新一条")
	}
	if report.FailedOnly {
		fmt.Println("筛选：只看失败、未确认与未完成的记录")
	}
	fmt.Printf("说明：%s\n", report.Note)
	if len(report.Runs) == 0 {
		fmt.Println("这段时间没有符合条件的自动签到记录。")
		return
	}
	for _, run := range report.Runs {
		fmt.Println()
		fmt.Printf("#%d  %s  %s\n", run.ID, displayStamp(parseStamp(run.StartedAt)), run.StatusText)
		fmt.Printf("     版本 %s · 进程 %d · 场次 %s · 等待 %d 秒", orDash(run.Version), run.PID, orDash(run.Shift), run.Wait)
		if run.PlannedAt != "" {
			fmt.Printf(" · 计划签到时刻 %s", displayStamp(parseStamp(run.PlannedAt)))
		}
		fmt.Println()
		switch run.Status {
		case runstore.StatusSuccess, runstore.StatusUnconfirmed, runstore.StatusFailed:
			if run.Status != runstore.StatusSuccess && run.Reason != "" {
				fmt.Printf("     原因 %s\n", run.Reason)
			}
			fmt.Printf("     提交 %s · 复查 %s · 通知 %s\n", orDash(run.Submit), orDash(run.Review), orDash(run.Notify))
		default:
			fmt.Printf("     原因 %s · 通知 %s\n", orDash(run.Reason), orDash(run.Notify))
		}
		if run.Detail != "" {
			fmt.Printf("     详情 %s\n", run.Detail)
		}
	}
}

// parseStamp 把报告里的 RFC3339 字符串还原成时间，只用于文本展示。
func parseStamp(text string) time.Time {
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}
	}
	return parsed
}
