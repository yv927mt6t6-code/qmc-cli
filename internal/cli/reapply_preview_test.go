package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

// reapplyPreviewSummaryFixture 造一份假的 preview 摘要：
// 角色名、人数与字段形状齐全，人名、手机号、编号一概没有。
func reapplyPreviewSummaryFixture() api.ReapplyPreviewSummary {
	return api.ReapplyPreviewSummary{
		ProcessCode: "process_code_example:1:2",
		FormID:      "form_def_example:7",
		Nodes: []api.ReapplyPreviewNode{
			{Role: "发起人", Type: "START", Kind: "initiator", OperatorCount: 1,
				Fields: []string{"nodeName", "nodeType", "operatorList", "selectUsers"}},
			{Role: "审批人", Type: "APPROVER", Kind: "approval", OperatorCount: 1,
				ApproverCount: 2, RuleApprovalCount: 2, SelectUserCount: 0,
				UserFields: []string{"id", "realName"},
				Fields:     []string{"nodeName", "nodeType", "operatorList", "properties", "selectUsers"}},
		},
		ErrorCount: 0,
	}
}

// reapplyFakePreview 把 preview 的入口换成假的，记下调用次数。
func reapplyFakePreview(t *testing.T, summary api.ReapplyPreviewSummary, err error) *int {
	t.Helper()
	original := reapplyPreviewFetcher
	t.Cleanup(func() { reapplyPreviewFetcher = original })
	calls := 0
	reapplyPreviewFetcher = func(cfg *config.Config, token string, formDefID string,
		fields []api.ReapplyField, referer string) (api.ReapplyPreviewSummary, error) {
		calls++
		return summary, err
	}
	return &calls
}

// TestRunReapplyPreviewCallsOnce 显式 --preview 时恰好发一次 preview：
// 输出只给角色名与人数，流程编码与人名都不出现。
func TestRunReapplyPreviewCallsOnce(t *testing.T) {
	requests := reapplyNoNetwork(t)
	calls := reapplyFakePreview(t, reapplyPreviewSummaryFixture(), nil)
	options := Options{
		Date:      "2026-01-15",
		Shift:     "上班",
		ShiftTime: "08:30",
		Reason:    "SENTINEL-REASON",
		FormModel: writeReapplyModel(t),
		Preview:   true,
	}
	output := captureStdout(t, func() {
		if code := RunReapply(reapplyLoggedInConfig(), options); code != 0 {
			t.Errorf("退出码 = %d，应为 0", code)
		}
	})
	if *calls != 1 {
		t.Fatalf("preview 的调用次数 = %d，应恰好 1 次", *calls)
	}
	if *requests != 0 {
		t.Fatalf("preview 之外不该有别的请求，实际 %d 个", *requests)
	}
	wants := []string{
		"preview 取到了节点",
		"发起人（START，initiator）",
		"审批人（APPROVER，approval）",
		"候选人 2 人",
		"未发送任何补卡申请（sent=false）",
		"本地组装，未发送",
	}
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("输出里没有 %q：\n%s", want, output)
		}
	}
	// 流程编码是记录标识，输出里只报存在与长度。
	if strings.Contains(output, "process_code_example") {
		t.Errorf("输出里不该出现流程编码：\n%s", output)
	}
	assertNoLeak(t, output)
	assertNoLeakWords(t, output)
}

func TestRunReapplyConfirmAfterPreview(t *testing.T) {
	requests := reapplyNoNetwork(t)
	summary := reapplyPreviewSummaryFixture()
	summary.RawNodes = []map[string]any{{"nodeId": "SENTINEL-PERSON-ID"}}
	calls := reapplyFakePreview(t, summary, nil)
	options := Options{
		Date: "2026-01-15", Shift: "上班", Reason: "SENTINEL-REASON",
		FormModel: writeReapplyModel(t), Preview: true, Confirm: true, JSONOut: true,
	}
	output := captureStdout(t, func() {
		if RunReapply(reapplyLoggedInConfig(), options) != 0 {
			t.Fatal("只读预检后应允许本地组装")
		}
	})
	var report map[string]any
	if json.Unmarshal([]byte(output), &report) != nil || report["sent"] != false || len(report) != 3 ||
		!strings.Contains(output, "已调用 preview") || !strings.Contains(output, "bodyData") ||
		strings.Contains(output, "SENTINEL") || strings.Contains(output, summary.ProcessCode) ||
		*calls != 1 || *requests != 0 {
		t.Fatal("只允许一次预检，只输出密文摘要和未提交提示")
	}
}

// TestRunReapplyPreviewJSONShape JSON 输出把「表单填好」与「审批就绪」分开记。
func TestRunReapplyPreviewJSONShape(t *testing.T) {
	requests := reapplyNoNetwork(t)
	calls := reapplyFakePreview(t, reapplyPreviewSummaryFixture(), nil)
	options := Options{
		Date:      "2026-01-15",
		Shift:     "上班",
		Reason:    "SENTINEL-REASON",
		FormModel: writeReapplyModel(t),
		Preview:   true,
		JSONOut:   true,
	}
	output := captureStdout(t, func() {
		if code := RunReapply(reapplyLoggedInConfig(), options); code != 0 {
			t.Errorf("退出码 = %d，应为 0", code)
		}
	})
	var report map[string]any
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatalf("输出不是合法 JSON: %v\n%s", err, output)
	}
	if report["previewRun"] != true {
		t.Errorf("previewRun 应为 true: %v", report["previewRun"])
	}
	if report["formFilled"] != true || report["approvalReady"] != true {
		t.Errorf("表单与审批状态不对: %v", report)
	}
	if report["approversVerified"] != true {
		t.Errorf("取到了审批节点，approversVerified 应为 true: %v", report["approversVerified"])
	}
	if report["ccVerified"] != false {
		t.Errorf("没有抄送节点，ccVerified 应为 false: %v", report["ccVerified"])
	}
	if report["processCodePresent"] != true || report["processCodeLength"] == float64(0) {
		t.Errorf("流程编码只报存在与长度: %v", report)
	}
	if report["sent"] != false {
		t.Errorf("sent 应该是 false: %v", report["sent"])
	}
	nodes, ok := report["processNodes"].([]any)
	if !ok || len(nodes) != 2 {
		t.Fatalf("processNodes 不对: %v", report["processNodes"])
	}
	if strings.Contains(output, "process_code_example") {
		t.Errorf("JSON 里不该出现流程编码的值：%s", output)
	}
	assertNoLeak(t, output)
	assertNoLeakWords(t, output)
	if *calls != 1 {
		t.Fatalf("preview 的调用次数 = %d，应恰好 1 次", *calls)
	}
	if *requests != 0 {
		t.Fatalf("不该有别的请求，实际 %d 个", *requests)
	}
}

// TestRunReapplyPreviewNeedsLogin 没有可用登录态就不发 preview，只提示先登录。
func TestRunReapplyPreviewNeedsLogin(t *testing.T) {
	requests := reapplyNoNetwork(t)
	calls := reapplyFakePreview(t, reapplyPreviewSummaryFixture(), nil)
	output := captureStdout(t, func() {
		options := Options{
			Date: "2026-01-15", Shift: "上班", Reason: "SENTINEL-REASON",
			FormModel: writeReapplyModel(t), Preview: true,
		}
		if code := RunReapply(reapplyConfig(), options); code != 1 {
			t.Errorf("退出码 = %d，应为 1", code)
		}
	})
	if !strings.Contains(output, "未登录") || !strings.Contains(output, "qmc login") {
		t.Errorf("应提示先登录：\n%s", output)
	}
	if *calls != 0 {
		t.Fatalf("没有登录态时不该发 preview，实际 %d 次", *calls)
	}
	if *requests != 0 {
		t.Fatalf("没有登录态时不该发请求，实际 %d 个", *requests)
	}
	assertNoLeak(t, output)
}

// TestRunReapplyPreviewFailureDoesNotFallBack preview 失败就报错，
// 不回退到本地表单，也不发别的请求。
func TestRunReapplyPreviewFailureDoesNotFallBack(t *testing.T) {
	requests := reapplyNoNetwork(t)
	calls := reapplyFakePreview(t, api.ReapplyPreviewSummary{}, fmt.Errorf("预览补卡申请失败：HTTP 500"))
	output := captureStdout(t, func() {
		options := Options{
			Date: "2026-01-15", Shift: "上班", Reason: "SENTINEL-REASON",
			FormModel: writeReapplyModel(t), Preview: true,
		}
		if code := RunReapply(reapplyLoggedInConfig(), options); code != 1 {
			t.Errorf("退出码 = %d，应为 1", code)
		}
	})
	if !strings.Contains(output, "预览补卡申请失败") {
		t.Errorf("输出里没有失败原因：\n%s", output)
	}
	if *calls != 1 {
		t.Fatalf("失败时也不该重试，实际 %d 次", *calls)
	}
	if *requests != 0 {
		t.Fatalf("失败时不该发别的请求，实际 %d 个", *requests)
	}
	assertNoLeak(t, output)
}

// TestRunReapplyWithoutPreviewNeverCallsPreview 不给 --preview 就一次都不发：
// preview 只在显式要求时才联网。
func TestRunReapplyWithoutPreviewNeverCallsPreview(t *testing.T) {
	requests := reapplyNoNetwork(t)
	calls := reapplyFakePreview(t, reapplyPreviewSummaryFixture(), nil)
	options := Options{
		Date:      "2026-01-15",
		Shift:     "上班",
		Reason:    "SENTINEL-REASON",
		FormModel: writeReapplyModel(t),
		Confirm:   true,
	}
	output := captureStdout(t, func() {
		if code := RunReapply(reapplyLoggedInConfig(), options); code != 0 {
			t.Errorf("退出码 = %d，应为 0", code)
		}
	})
	if *calls != 0 {
		t.Fatalf("没给 --preview 却发了 preview，实际 %d 次", *calls)
	}
	if *requests != 0 {
		t.Fatalf("不该发请求，实际 %d 个", *requests)
	}
	if !strings.Contains(output, "审批人与抄送人未核实") {
		t.Errorf("应说明审批与抄送未核实：\n%s", output)
	}
	assertNoLeak(t, output)
}
