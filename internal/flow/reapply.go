package flow

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"qmc-attendance/internal/api"
)

type MonthlyClient interface {
	MonthlyMissing(ctx context.Context, month string, now time.Time) ([]api.MissingSlot, error)
	FetchReapplyFormModel(ctx context.Context, referer string) (api.ReapplyFormModel, error)
	FetchReapplyPreview(ctx context.Context, formDefID string, fields []api.ReapplyField, referer string) (api.ReapplyPreviewSummary, error)
	SubmitMonthlyReapply(ctx context.Context, month string, application api.MonthlyApplication) api.MonthlyResult
}

type MonthlyOptions struct {
	History MonthlyHistory
	Month   string
	Reason  string
	Submit  bool
	DryRun  bool
	Now     time.Time
	wait    func(context.Context, time.Duration) error
}

func (options MonthlyOptions) Validate() error {
	first, err := time.ParseInLocation("2006-01", options.Month, options.Now.Location())
	if err != nil || first.Year() == 0 || first.Format("2006-01") != options.Month ||
		options.Month > options.Now.Format("2006-01") {
		return errors.New("补卡月份应为不晚于本月的 YYYY-MM")
	}
	reason := strings.TrimSpace(options.Reason)
	if reason == "" || strings.HasPrefix(reason, "-") || !utf8.ValidString(options.Reason) ||
		utf8.RuneCountInString(options.Reason) > 1000 || strings.IndexFunc(options.Reason, unicode.IsControl) >= 0 {
		return errors.New("--reason 应为非空单行理由，最多 1000 字")
	}
	return nil
}

type MonthlyRow struct {
	Local     LocalApplication   `json:"local_status"`
	Date      string             `json:"date"`
	Shift     string             `json:"shift"`
	Time      string             `json:"time"`
	Reason    string             `json:"reason"`
	Approval  api.ApprovalPeople `json:"approval"`
	CC        api.ApprovalPeople `json:"cc"`
	Status    string             `json:"status"`
	Detail    string             `json:"detail"`
	Attempted bool               `json:"attempted"`
}

type MonthlyReport struct {
	Month       string       `json:"month"`
	Submit      bool         `json:"submit"`
	Rows        []MonthlyRow `json:"rows"`
	Ready       int          `json:"ready"`
	Succeeded   int          `json:"succeeded"`
	Skipped     int          `json:"skipped"`
	Failed      int          `json:"failed"`
	Unconfirmed int          `json:"unconfirmed"`
	Stopped     bool         `json:"stopped"`
}

func waitReapply(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func ReapplyMonth(ctx context.Context, client MonthlyClient, options MonthlyOptions) (MonthlyReport, error) {
	report := MonthlyReport{Month: options.Month, Submit: options.Submit && !options.DryRun, Rows: []MonthlyRow{}}
	if err := options.Validate(); err != nil {
		return report, err
	}
	if ctx.Err() != nil {
		return report, errors.New("月度补卡已取消")
	}
	if report.Submit && options.History.path != "" {
		release, err := lockCheckin("monthly-reapply", options.History.path, options.Month)
		if err != nil {
			return report, errors.New("无法获取月度补卡锁，请检查是否已有操作在运行")
		}
		defer release()
	}
	slots, err := client.MonthlyMissing(ctx, options.Month, options.Now)
	if err != nil {
		return report, errors.New("月报查询失败或明细不完整，未提交")
	}
	wait := options.wait
	if wait == nil {
		wait = waitReapply
	}
	var model api.ReapplyFormModel
	var formErr error
	fetched, attempted := false, false
	seen := make(map[string]bool)
	for _, slot := range slots {
		target := slot.Target
		key := historyKey(slot)
		if key != "" && seen[key] {
			continue
		}
		seen[key] = true
		unverified := api.ReapplyPreviewSummary{}
		report.Rows = append(report.Rows, MonthlyRow{
			Local: options.History.lookup(key),
			Date:  target.Date, Shift: target.Shift.Label(), Time: target.Time, Reason: options.Reason,
			Approval: unverified.People("approval"), CC: unverified.People("cc"), Status: "跳过",
		})
		row := &report.Rows[len(report.Rows)-1]
		if ctx.Err() != nil {
			report.Stopped = true
		}
		if report.Stopped {
			row.Detail = "批次已停止，未提交"
			continue
		}
		if slot.Blocked != "" {
			row.Detail = slot.Blocked
			continue
		}
		switch row.Local {
		case localSubmitted:
			row.Detail = "本机已提交，不代表审批通过，不重复申请"
			continue
		case localPending, localUnknown, localRejected:
			row.Detail = "已有本机申请记录，请人工核实，不自动重发"
			continue
		}
		if slot.Application == api.ApplicationExists {
			row.Detail = "已有补卡申请"
			continue
		}
		date, err := time.ParseInLocation(time.DateOnly, target.Date, options.Now.Location())
		if err != nil || date.Format("2006-01") != options.Month || target.Date >= options.Now.Format(time.DateOnly) ||
			(target.Shift != api.ReapplyOnDuty && target.Shift != api.ReapplyOffDuty) {
			row.Detail = "日期或班次不符合条件"
			continue
		}
		if !fetched {
			model, formErr = client.FetchReapplyFormModel(ctx, api.ReapplyReadReferer())
			fetched = true
		}
		if formErr != nil {
			row.Status, row.Detail = "失败", "读取表单失败"
			report.Stopped = true
			continue
		}
		build, err := api.MonthlyFields(model, target, options.Reason)
		if err != nil {
			row.Detail = "表单必填项、时间、格式或理由长度不符合要求"
			continue
		}
		if ctx.Err() != nil {
			report.Stopped, row.Detail = true, "已取消，未提交"
			continue
		}
		preview, err := client.FetchReapplyPreview(ctx, model.FormDefID, build.Fields, api.ReapplyReadReferer())
		if err != nil {
			row.Status, row.Detail = "失败", "审批预检失败"
			report.Stopped = ctx.Err() != nil || errors.Is(err, api.ErrReapplyPreviewUnknown) || errors.Is(err, context.DeadlineExceeded)
			continue
		}
		row.Approval, row.CC = preview.People("approval"), preview.People("cc")
		application, issue := api.PrepareMonthlyApplication(slot, model, build, preview)
		if row.Local != localMissing {
			issue = strings.TrimPrefix(issue+"；本机记录未核实", "；")
		}
		if issue != "" {
			row.Detail = issue
			continue
		}
		if !report.Submit {
			row.Status, row.Detail = "可申请", "仅预检，未提交"
			continue
		}
		if (attempted && wait(ctx, 2*time.Second) != nil) || ctx.Err() != nil {
			report.Stopped, row.Detail = true, "已取消，未提交"
			continue
		}
		reserved, err := options.History.reserve(key)
		if err != nil {
			report.Stopped, row.Local = true, localUnavailable
			row.Status, row.Detail = "失败", "无法安全写入本机记录，未提交，请人工核实"
			continue
		}
		if !reserved {
			row.Local = options.History.lookup(key)
			row.Detail = "本机已有占位，未重复提交"
			continue
		}
		result := api.MonthlyUnconfirmed
		if ctx.Err() == nil {
			attempted, row.Attempted = true, true
			result = client.SubmitMonthlyReapply(ctx, options.Month, application)
		}
		switch result {
		case api.MonthlyAccepted:
			row.Local = localSubmitted
			row.Status, row.Detail = "成功", "申请已提交"
		case api.MonthlyRejected:
			row.Local = localRejected
			row.Status, row.Detail = "失败", "提交未通过"
		default:
			row.Local = localUnknown
			row.Status, row.Detail = "未确认", "请先人工核对，不要重发"
			report.Stopped = true
		}
		if err := options.History.finish(key, row.Local); err != nil {
			report.Stopped, row.Local = true, localUnknown
			row.Status, row.Detail = "未确认", "本机记录更新失败：请先人工核对审批结果，不要重发"
		}
	}
	for _, row := range report.Rows {
		switch row.Status {
		case "可申请":
			report.Ready++
		case "成功":
			report.Succeeded++
		case "失败":
			report.Failed++
		case "未确认":
			report.Unconfirmed++
		default:
			report.Skipped++
		}
	}
	return report, nil
}
