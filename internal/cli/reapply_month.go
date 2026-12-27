package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/flow"
)

var monthlyClientFor = func(cfg *config.Config, token string) flow.MonthlyClient {
	return clientFor(cfg, token)
}

func runMonthlyReapply(cfg *config.Config, options Options) int {
	if options.Shift != "" || options.ShiftTime != "" || options.FormModel != "" || options.FetchForm ||
		options.Preview || options.ProcessCode != "" || options.NodeDtos != "" || options.Confirm {
		reportReapplyProblem(options, "月度模式不能混用单日选项，未提交")
		return 2
	}
	if !options.ReasonSet && options.Reason == "" {
		options.Reason = config.DefaultMonthlyReapplyReason
	}
	batch := flow.MonthlyOptions{
		History: flow.NewMonthlyHistory(cfg),
		Month:   options.Date, Reason: options.Reason, Submit: options.Submit, DryRun: options.DryRun, Now: censusMonthOf(),
	}
	if err := batch.Validate(); err != nil {
		reportReapplyProblem(options, err.Error())
		return 2
	}
	token, err := reapplyReadToken(cfg)
	if err != nil {
		reportReapplyLogin(cfg, options, "月度补卡需要有效的登录态，不自动登录或续期。")
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	report, err := flow.ReapplyMonth(ctx, monthlyClientFor(cfg, token), batch)
	if err != nil {
		reportReapplyProblem(options, err.Error())
		return 1
	}
	if options.JSONOut {
		printJSON(report)
	} else {
		printMonthlyReapply(report)
	}
	if report.Failed > 0 || report.Unconfirmed > 0 || report.Stopped || report.Submit && report.Skipped > 0 {
		return 1
	}
	return 0
}

func monthlyPeople(people api.ApprovalPeople) string {
	var parts []string
	if len(people.Operators) != 0 {
		parts = append(parts, "操作人："+strings.Join(people.Operators, "、"))
	}
	if len(people.Candidates) != 0 {
		parts = append(parts, "候选："+strings.Join(people.Candidates, "、"))
	}
	if len(parts) == 0 {
		return people.Status
	}
	return strings.Join(parts, "；")
}

func printMonthlyReapply(report flow.MonthlyReport) {
	mode := "联网预检，不提交"
	if report.Submit {
		mode = "正式申请"
	}
	fmt.Printf("月度补卡 %s（%s）\n", report.Month, mode)
	fmt.Println("日期\t班次\t正常时间\t理由\t审批人\t抄送人\t本机记录\t状态\t说明")
	for _, row := range report.Rows {
		fmt.Printf("%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", row.Date, row.Shift, row.Time, row.Reason,
			monthlyPeople(row.Approval), monthlyPeople(row.CC), row.Local, row.Status, row.Detail)
	}
	fmt.Println("本机已提交不代表审批通过；本机无记录不代表尚未申请。")
	fmt.Printf("可申请 %d，成功 %d，跳过 %d，失败 %d，未确认 %d\n",
		report.Ready, report.Succeeded, report.Skipped, report.Failed, report.Unconfirmed)
	if report.Stopped {
		fmt.Println("本批次已停止，不会自动重试。")
	}
}
