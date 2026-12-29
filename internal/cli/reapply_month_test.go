package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/flow"
)

type monthlyFixture struct {
	model   api.ReapplyFormModel
	calls   int
	forms   int
	checks  int
	writes  int
	reasons []string
}

func (mock *monthlyFixture) MonthlyMissing(ctx context.Context, month string, now time.Time) ([]api.MissingSlot, error) {
	mock.calls++
	return []api.MissingSlot{
		{NodeID: "SENTINEL-START", Target: api.ReapplyTarget{Date: "2026-01-05", Shift: api.ReapplyOnDuty, Time: "07:50"}},
		{NodeID: "SENTINEL-END", Target: api.ReapplyTarget{Date: "2026-01-05", Shift: api.ReapplyOffDuty, Time: "18:12"}},
	}, nil
}

func (mock *monthlyFixture) FetchReapplyFormModel(context.Context, string) (api.ReapplyFormModel, error) {
	mock.forms++
	return mock.model, nil
}

func (mock *monthlyFixture) FetchReapplyPreview(ctx context.Context, formDefID string, fields []api.ReapplyField, _ string) (api.ReapplyPreviewSummary, error) {
	mock.checks++
	for _, field := range fields {
		if field.ComponentType == "textarea" {
			reason, _ := field.FieldData["value"].(string)
			mock.reasons = append(mock.reasons, reason)
		}
	}
	return api.ParseReapplyPreview(map[string]any{
		"processCode": "SENTINEL-PROCESS", "formId": formDefID,
		"nodeDtos": []any{
			map[string]any{"nodeId": "SENTINEL-ID", "nodeType": "APPROVER",
				"operatorList": []any{map[string]any{"realName": "张三", "userId": "SENTINEL-USER"}},
				"properties":   map[string]any{"allApprovers": []any{map[string]any{"realname": "李四"}}}},
			map[string]any{"nodeId": "SENTINEL-CC", "nodeType": "NOTIFIER",
				"operatorList": []any{map[string]any{"realName": "王五", "phone": "SENTINEL-PHONE"}}},
		},
	}), nil
}

func (mock *monthlyFixture) SubmitMonthlyReapply(context.Context, string, api.MonthlyApplication) api.MonthlyResult {
	mock.writes++
	return api.MonthlyAccepted
}

func TestRunReapplyMonthly(t *testing.T) {
	requests := reapplyNoNetwork(t)
	previousClient, previousNow := monthlyClientFor, CensusMonthOf
	t.Cleanup(func() { monthlyClientFor, CensusMonthOf = previousClient, previousNow })
	CensusMonthOf = func() time.Time { return time.Date(2026, 2, 1, 0, 0, 0, 0, time.Local) }
	cfg := reapplyConfig()
	cfg.EnvFile, cfg.Phone, cfg.OrgID = t.TempDir()+"/.env", "SENTINEL-PHONE", "SENTINEL-ORG"
	cfg.Token = reapplyFakeToken(4102444800)
	model := reapplyParsedModel(t)
	model.AssemblyList[0].Props.Label = "补卡时间"
	model.AssemblyList[1].Props.Label = "补卡理由"
	for _, options := range []Options{
		{DryRun: true}, {}, {Submit: true, DryRun: true, JSONOut: true}, {Submit: true, JSONOut: true},
		{Reason: "示例理由", ReasonSet: true}, {Reason: "示例理由", ReasonSet: true, Submit: true, JSONOut: true},
	} {
		mock := &monthlyFixture{model: model}
		monthlyClientFor = func(*config.Config, string) flow.MonthlyClient { return mock }
		options.Date = "2026-01"
		wantReason := "忘打卡"
		if options.ReasonSet {
			wantReason = options.Reason
		}
		output := captureStdout(t, func() {
			code := RunReapply(cfg, options)
			if (code == 1) != (options.Submit && !options.DryRun) || code > 1 {
				t.Fatalf("退出码不正确：%d", code)
			}
		})
		if mock.calls != 1 || mock.forms != 1 || mock.checks != 2 || mock.writes != 0 || *requests != 0 {
			t.Fatal("月度流程查询次数错误或出现意外提交")
		}
		if len(mock.reasons) != 2 || mock.reasons[0] != wantReason || mock.reasons[1] != wantReason || strings.Count(output, wantReason) != 2 {
			t.Fatal("各场次展示与预检表单应使用相同的月度理由")
		}
		for _, expected := range []string{"张三", "李四", "王五", "07:50", "18:12", "上班卡", "下班卡", "已有申请状态未核实", "本机无记录", "审批或抄送选择规则未核实"} {
			if !strings.Contains(output, expected) {
				t.Errorf("缺少月度信息：%s", expected)
			}
		}
		if strings.Contains(output, "SENTINEL") || strings.Contains(output, cfg.Token) {
			t.Fatal("月度输出泄漏标识")
		}
		if options.JSONOut {
			var report flow.MonthlyReport
			if json.Unmarshal([]byte(output), &report) != nil || report.Skipped != 2 || len(report.Rows) != 2 {
				t.Fatal("月度 JSON 统计不符")
			}
		}
	}
}

func TestRunReapplyMonthlyInvalid(t *testing.T) {
	requests := reapplyNoNetwork(t)
	cfg := reapplyConfig()
	cfg.Token = reapplyFakeToken(4102444800)
	original := monthlyClientFor
	t.Cleanup(func() { monthlyClientFor = original })
	monthlyClientFor = func(*config.Config, string) flow.MonthlyClient {
		t.Fatal("参数错误不应创建月度客户端")
		return nil
	}
	for _, options := range []Options{
		{Date: "2026-01-01", Reason: "示例", Shift: "上班"},
		{Date: "2026-13", Reason: "示例"}, {Date: "2026-1", Reason: "示例"},
		{Date: "2026-01", ReasonSet: true}, {Date: "2026-01", Reason: "   "}, {Date: "2026-01", Reason: "--dry-run"},
		{Date: "2026-01", Reason: strings.Repeat("字", 1001)}, {Date: "2026-01", Reason: "SENTINEL\n"},
		{Date: "2026-01", Reason: "示例", Confirm: true}, {Date: "2026-01", Reason: "示例", Shift: "上班"},
		{Date: "2026-01", Reason: "示例", FormModel: "SENTINEL-FILE"},
	} {
		options.Submit = true
		output := captureStdout(t, func() {
			if code := RunReapply(cfg, options); code != 2 {
				t.Errorf("无效参数退出码 %d", code)
			}
		})
		if strings.Contains(output, "SENTINEL") || *requests != 0 {
			t.Fatal("错误泄露参数或出现请求")
		}
	}
}
