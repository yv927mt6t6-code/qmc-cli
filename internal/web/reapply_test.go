package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/flow"
)

type monthlyMock struct {
	writes  int
	missing int
}

const reapplyToken = "header.eyJleHAiOjE3OTk5OTk5OTl9.signature"
const reapplyEnv = "QMC_PHONE=13800000000\n"

func reapplyTokenConfig(t *testing.T) *config.Config {
	return configAt(t, "QMC_ATTENDANCE_TOKEN="+reapplyToken+"\n"+reapplyEnv)
}

func configAt(t *testing.T, initial string) *config.Config {
	path := filepath.Join(t.TempDir(), "accounts", reapplyEnv, ".env")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func (mock *monthlyMock) MonthlyMissing(context.Context, string, time.Time) ([]api.MissingSlot, error) {
	mock.missing++
	return []api.MissingSlot{
		{NodeID: "example-node", Target: api.ReapplyTarget{Date: "2026-11-05", Shift: api.ReapplyOnDuty, Time: "07:50"}},
	}, nil
}

func (mock *monthlyMock) FetchReapplyFormModel(context.Context, string) (api.ReapplyFormModel, error) {
	return api.ReapplyFormModel{
		FormDefID: "example-form:7",
		FormID:    "example-form",
		FormType:  "PROC",
		AssemblyList: []api.ReapplyFormNode{
			{ID: "date-component", Type: "date", Props: api.ReapplyFormProps{Label: "补卡时间", Required: true, Radio: "YYYY-MM-DD HH:mm"}},
			{ID: "text-component", Type: "textarea", Props: api.ReapplyFormProps{Label: "补卡理由", Required: true, MaxLength: 1000}},
		},
	}, nil
}

func (mock *monthlyMock) FetchReapplyPreview(context.Context, string, []api.ReapplyField, string) (api.ReapplyPreviewSummary, error) {
	summary := api.ParseReapplyPreview(map[string]any{
		"processCode": "example-process", "formId": "example-form",
		"nodeDtos": []any{
			map[string]any{"nodeId": "node-approval", "nodeType": "APPROVER",
				"operatorList": []any{map[string]any{"realName": "张三", "userId": "user-1"}}},
			map[string]any{"nodeId": "node-cc", "nodeType": "NOTIFIER",
				"operatorList": []any{map[string]any{"realName": "李四"}}},
		},
	})
	return summary, nil
}

func (mock *monthlyMock) SubmitMonthlyReapply(context.Context, string, api.MonthlyApplication) api.MonthlyResult {
	mock.writes++
	return api.MonthlyAccepted
}

func TestReapplyPreviewRequiresExistingValidToken(t *testing.T) {
	created := false
	server := NewServer(testConfig(t, "QMC_ATTENDANCE_TOKEN=header.eyJleHAiOjF9.signature\nQMC_PHONE=13800000000\n"), "test")
	server.now = func() time.Time { return time.Date(2026, 12, 23, 8, 20, 0, 0, time.Local) }
	server.monthlyClient = func(*config.Config, string) flow.MonthlyClient {
		created = true
		return &monthlyMock{}
	}
	code, body := postJSONToMux(t, server.Handler(), "/api/reapply-preview", `{"month":"2026-11","reason":"示例理由"}`)
	if code != http.StatusUnauthorized || !strings.Contains(body, "未登录") {
		t.Fatalf("未登录应返回 401，实际 %d：%s", code, body)
	}
	if created {
		t.Fatal("未登录时不应创建月度客户端")
	}
}

func TestReapplyPreviewUsesLocalHistory(t *testing.T) {
	cfg := reapplyTokenConfig(t)
	cfg.OrgID = "example-org"
	history := flow.NewMonthlyHistory(cfg)
	database := history.HistoryPathForTest()
	slot := api.MissingSlot{NodeID: "example-node", Target: api.ReapplyTarget{Date: "2026-11-05", Shift: api.ReapplyOnDuty}}
	reserved, err := history.ReserveForTest(flow.HistoryKeyForTest(slot))
	if err != nil || !reserved {
		t.Fatalf("准备本机占位失败：%v reserved=%v", err, reserved)
	}
	if err := history.FinishForTest(flow.HistoryKeyForTest(slot), flow.LocalSubmittedForTest); err != nil {
		t.Fatalf("准备本机已提交历史失败：%v", err)
	}
	server := NewServer(cfg, "test")
	server.now = func() time.Time { return time.Date(2026, 11, 20, 8, 20, 0, 0, time.Local) }
	server.monthlyClient = func(*config.Config, string) flow.MonthlyClient { return &monthlyMock{} }
	code, body := postJSONToMux(t, server.Handler(), "/api/reapply-preview", `{"month":"2026-11","reason":"示例理由"}`)
	if code != http.StatusOK {
		t.Fatalf("预检应成功，实际 %d：%s", code, body)
	}
	if !strings.Contains(body, "本机已提交") || !strings.Contains(body, "本机已提交，不代表审批通过") {
		t.Fatalf("预检应展示本机历史：%s", body)
	}
	if database != history.HistoryPathForTest() {
		t.Fatal("预检不应切换或另建账号历史库")
	}
}

func TestReapplyPreviewDoesNotRenewToken(t *testing.T) {
	cfg := reapplyTokenConfig(t)
	cfg.Token = "expired"
	server := NewServer(cfg, "test")
	server.now = func() time.Time { return time.Date(2026, 12, 23, 8, 20, 0, 0, time.Local) }
	server.monthlyClient = func(*config.Config, string) flow.MonthlyClient {
		t.Fatal("token 失效时不应创建月度客户端")
		return nil
	}
	server.loginForToken = func(context.Context, *config.Config) (string, string, error) {
		t.Fatal("月度预检不应自动登录或续期")
		return "", "", nil
	}
	code, body := postJSONToMux(t, server.Handler(), "/api/reapply-preview", `{"month":"2026-11","reason":"示例理由"}`)
	if code != http.StatusUnauthorized || !strings.Contains(body, "未登录") {
		t.Fatalf("token 失效应返回 401，实际 %d：%s", code, body)
	}
}

func TestReapplyPreviewUsesMonthlyDryRun(t *testing.T) {
	mock := &monthlyMock{}
	server := NewServer(reapplyTokenConfig(t), "test")
	server.now = func() time.Time { return time.Date(2026, 12, 23, 8, 20, 0, 0, time.Local) }
	server.monthlyClient = func(*config.Config, string) flow.MonthlyClient { return mock }
	code, body := postJSONToMux(t, server.Handler(), "/api/reapply-preview", `{"month":"2026-11","reason":"示例理由"}`)
	if code != http.StatusOK {
		t.Fatalf("月度预检应成功，实际 %d：%s", code, body)
	}
	var payload struct {
		Report flow.MonthlyReport `json:"report"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Report.Submit || payload.Report.Month != "2026-11" || mock.missing != 1 ||
		len(payload.Report.Rows) != 1 || payload.Report.Rows[0].Status != "跳过" ||
		payload.Report.Rows[0].Reason != "示例理由" ||
		payload.Report.Rows[0].Approval.Operators[0] != "张三" ||
		payload.Report.Rows[0].CC.Operators[0] != "李四" {
		t.Fatalf("应为 dry-run 月度预检：%+v", payload.Report)
	}
	if mock.writes != 0 {
		t.Fatal("网页预检不应提交补卡申请")
	}
	if strings.Contains(body, "example-process") || strings.Contains(body, "example-form") || strings.Contains(body, "example-node") {
		t.Fatal("响应不应泄漏流程或表单标识")
	}
}

func TestReapplyPreviewValidatesMonthAndReason(t *testing.T) {
	for _, item := range []struct {
		body string
		want string
	}{
		{`{"month":"2026-11-01","reason":"示例"}`, "YYYY-MM"},
		{`{"month":"2027-01","reason":"示例"}`, "不晚于本月"},
		{`{"month":"2026-11","reason":"--dry-run"}`, "理由"},
	} {
		server := NewServer(reapplyTokenConfig(t), "test")
		server.now = func() time.Time { return time.Date(2026, 12, 23, 8, 20, 0, 0, time.Local) }
		clientCreated := false
		server.monthlyClient = func(*config.Config, string) flow.MonthlyClient {
			clientCreated = true
			return &monthlyMock{}
		}
		code, body := postJSONToMux(t, server.Handler(), "/api/reapply-preview", item.body)
		if code != http.StatusBadRequest || !strings.Contains(body, item.want) {
			t.Fatalf("无效参数应返回 400：%d：%s", code, body)
		}
		if clientCreated {
			t.Fatal("参数无效时不应创建月度客户端")
		}
	}
}

func TestReapplyPreviewRejectsSubmit(t *testing.T) {
	server := NewServer(reapplyTokenConfig(t), "test")
	server.now = func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local) }
	handler := server.Handler()
	for _, item := range []struct {
		target string
		body   string
	}{
		{"/api/reapply-preview?submit=true", "month=2026-11&reason=%E7%A4%BA%E4%BE%8B"},
		{"/api/reapply-preview", "month=2026-11&reason=%E7%A4%BA%E4%BE%8B&submit=true"},
	} {
		request, err := http.NewRequest(http.MethodPost, "http://127.0.0.1"+item.target, strings.NewReader(item.body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "不支持提交参数") {
			t.Fatalf("应拒绝提交参数，实际 %d %s", recorder.Code, recorder.Body.String())
		}
	}
}
