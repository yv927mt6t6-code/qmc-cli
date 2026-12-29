package flow

import (
	"context"
	"errors"
	"testing"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

type fakeReapplyClient struct {
	slots       []api.MissingSlot
	formCalls   int
	previews    int
	previewErr  map[int]error
	results     []api.MonthlyResult
	submissions []time.Time
	now         time.Time
	onSubmit    func()
}

func fakeMonth() *fakeReapplyClient {
	first := api.MissingSlot{NodeID: "node-start", Target: api.ReapplyTarget{Date: "2026-01-01", Shift: api.ReapplyOnDuty, Time: "07:36"}, Application: api.ApplicationAbsent}
	second := api.MissingSlot{NodeID: "node-end", Target: api.ReapplyTarget{Date: "2026-01-01", Shift: api.ReapplyOffDuty, Time: "18:13"}, Application: api.ApplicationAbsent}
	return &fakeReapplyClient{
		slots: []api.MissingSlot{first, first, second}, now: time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC),
		results: []api.MonthlyResult{api.MonthlyAccepted, api.MonthlyAccepted},
	}
}

func (client *fakeReapplyClient) MonthlyMissing(ctx context.Context, month string, now time.Time) ([]api.MissingSlot, error) {
	return client.slots, nil
}

func (client *fakeReapplyClient) FetchReapplyFormModel(context.Context, string) (api.ReapplyFormModel, error) {
	client.formCalls++
	return api.ReapplyFormModel{
		FormDefID: "fixture:7", FormID: "fixture", FormType: "PROC",
		AssemblyList: []api.ReapplyFormNode{
			{ID: "date_example", Type: "date", Props: api.ReapplyFormProps{Required: true, Label: "补卡时间", Radio: "YYYY-MM-DD HH:mm"}},
			{ID: "text_example", Type: "textarea", Props: api.ReapplyFormProps{Required: true, Label: "补卡理由", MaxLength: 1000}},
		},
	}, nil
}

func (client *fakeReapplyClient) FetchReapplyPreview(ctx context.Context, id string, fields []api.ReapplyField, referer string) (api.ReapplyPreviewSummary, error) {
	client.previews++
	if err := client.previewErr[client.previews]; err != nil {
		return api.ReapplyPreviewSummary{}, err
	}
	if id != "fixture:7" || len(fields) != 2 || fields[1].FieldData["value"] != "示例理由" {
		return api.ReapplyPreviewSummary{}, errors.New("invalid fields")
	}
	return api.ParseReapplyPreview(map[string]any{
		"processCode": "example_process", "formId": id,
		"nodeDtos": []any{map[string]any{
			"nodeType": "APPROVER", "nodeId": "fixture_node",
			"operatorList": []any{map[string]any{"realName": "张三", "userId": "SENTINEL-ID"}},
			"properties":   map[string]any{"allApprovers": []any{}, "actionerRules": []any{}},
		}},
	}), nil
}

func (client *fakeReapplyClient) SubmitMonthlyReapply(ctx context.Context, month string, application api.MonthlyApplication) api.MonthlyResult {
	index := len(client.submissions)
	client.submissions = append(client.submissions, client.now)
	if client.onSubmit != nil {
		client.onSubmit()
	}
	client.now = client.now.Add(3 * time.Second)
	return client.results[index]
}

func monthOptions(t *testing.T, client *fakeReapplyClient) MonthlyOptions {
	return MonthlyOptions{Month: "2026-01", Reason: "示例理由", Submit: true, Now: client.now,
		History: NewMonthlyHistory(&config.Config{EnvFile: t.TempDir() + "/.env", Phone: "example-account", OrgID: "example-org"}),
		wait: func(ctx context.Context, interval time.Duration) error {
			client.now = client.now.Add(interval)
			return ctx.Err()
		}}
}

func TestReapplyMonthSerialSpacing(t *testing.T) {
	client := fakeMonth()
	options := monthOptions(t, client)
	client.results[0] = api.MonthlyRejected
	report, err := ReapplyMonth(context.Background(), client, options)
	if err != nil || client.formCalls != 1 || client.previews != 2 || len(client.submissions) != 2 ||
		report.Succeeded != 1 || report.Failed != 1 || len(report.Rows) != 2 {
		t.Fatal("重复节点应去重，明确拒绝后继续，表单只取一次")
	}
	if client.submissions[0] != options.Now || client.submissions[1].Sub(client.submissions[0]) != 5*time.Second ||
		client.now.Sub(options.Now) != 8*time.Second {
		t.Fatal("仅前一次返回后到下一次提交前等待两秒")
	}
}

func TestReapplyMonthStopsWithoutRetry(t *testing.T) {
	for _, mode := range []string{"cancel", "unknown", "timeout", "preview failed", "existing", "unchecked"} {
		t.Run(mode, func(t *testing.T) {
			client := fakeMonth()
			options := monthOptions(t, client)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			wantSubmits, wantPreviews, wantFailed, wantUnknown := 1, 2, 0, 0
			stop := true
			switch mode {
			case "cancel":
				options.wait = func(ctx context.Context, interval time.Duration) error {
					cancel()
					return waitReapply(ctx, interval)
				}
			case "unknown":
				client.results[0] = api.MonthlyUnconfirmed
				wantPreviews, wantUnknown = 1, 1
			case "timeout":
				client.previewErr = map[int]error{1: context.DeadlineExceeded}
				wantSubmits, wantPreviews, wantFailed = 0, 1, 1
			case "preview failed":
				client.previewErr = map[int]error{1: errors.New("SENTINEL-SERVER-ERROR")}
				wantFailed, stop = 1, false
			case "existing":
				client.slots[0].Application = api.ApplicationExists
				client.slots[1].Application = api.ApplicationExists
				wantPreviews, stop = 1, false
			case "unchecked":
				client.slots[0].Application = api.ApplicationUnknown
				client.slots[1].Application = api.ApplicationUnknown
				stop = false
			}
			report, err := ReapplyMonth(ctx, client, options)
			if err != nil || len(client.submissions) != wantSubmits || client.previews != wantPreviews ||
				report.Failed != wantFailed || report.Unconfirmed != wantUnknown || report.Stopped != stop ||
				report.Failed+report.Unconfirmed+report.Succeeded+report.Skipped != 2 {
				t.Fatal("停止、跳过、失败或重试次数不符合预期")
			}
		})
	}
}

func TestReapplyMonthNeverSubmitsWithoutOptIn(t *testing.T) {
	for _, mode := range []string{"default", "dry", "both"} {
		client := fakeMonth()
		options := monthOptions(t, client)
		options.Submit, options.DryRun = mode == "both", mode != "default"
		options.wait = func(context.Context, time.Duration) error {
			t.Fatal("预检不应等待")
			return nil
		}
		report, err := ReapplyMonth(context.Background(), client, options)
		if err != nil || report.Ready != 2 || report.Submit || len(client.submissions) != 0 || client.previews != 2 {
			t.Fatalf("%s 模式只应预检", mode)
		}
	}
}

type interruptedMonth struct {
	*fakeReapplyClient
	cancel context.CancelFunc
}

func (client *interruptedMonth) SubmitMonthlyReapply(ctx context.Context, month string, app api.MonthlyApplication) api.MonthlyResult {
	client.submissions = append(client.submissions, client.now)
	client.cancel()
	if ctx.Err() != nil {
		return api.MonthlyUnconfirmed
	}
	return api.MonthlyAccepted
}

func TestInterruptedMonthKeepsUnconfirmedReservation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := &interruptedMonth{fakeMonth(), cancel}
	options := monthOptions(t, client.fakeReapplyClient)
	report, err := ReapplyMonth(ctx, client, options)
	if err != nil || !report.Stopped || report.Unconfirmed != 1 || len(client.submissions) != 1 {
		t.Fatalf("提交中断须记为未确认并停止，结果 %+v，错误 %v", report, err)
	}
	client.slots = client.slots[:1]
	report, err = ReapplyMonth(t.Context(), client, options)
	if err != nil || report.Skipped != 1 || report.Rows[0].Local != localUnknown || len(client.submissions) != 1 {
		t.Fatal("重复执行不应重发未确认申请")
	}
}
