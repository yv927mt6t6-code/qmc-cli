package cli

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"strings"
	"testing"
	"time"
)

// reapplySentinels 是这份虚构表单里的全部「敏感」值：
// 表单名、表单 id、组件 id、标题与事由。输出里一个都不许出现。
var reapplySentinels = []string{
	"SENTINEL-FORM-NAME",
	"SENTINEL-FORM-DEF-ID",
	"SENTINEL-FORM-ID",
	"SENTINEL-FIELD-DATE",
	"SENTINEL-FIELD-REASON",
	"SENTINEL-LABEL-DATE",
	"SENTINEL-LABEL-REASON",
	"SENTINEL-REASON",
}

// reapplyModelJSON 是一份虚构的补卡表单定义，形状照真机核对到的那份：
// formType=PROC、两个必填组件（日期 + 多行文本）、colName 为 null。
// 标识全是假的，不写死任何真实表单或组件标识。
const reapplyModelJSON = `{
  "formDefId": "SENTINEL-FORM-DEF-ID:7",
  "formId": "SENTINEL-FORM-ID",
  "formType": "PROC",
  "name": "SENTINEL-FORM-NAME",
  "assemblyList": [
    {"id": "SENTINEL-FIELD-DATE", "type": "date", "colName": null,
     "props": {"label": "SENTINEL-LABEL-DATE", "radio": "YYYY-MM-DD HH:mm", "required": true, "maxLength": 100}},
    {"id": "SENTINEL-FIELD-REASON", "type": "textarea", "colName": null,
     "props": {"label": "SENTINEL-LABEL-REASON", "required": true, "maxLength": 1000}}
  ]
}`

// writeReapplyModel 把表单定义写到临时文件里。
func writeReapplyModel(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "form-model.json")
	if err := os.WriteFile(path, []byte(reapplyModelJSON), 0o600); err != nil {
		t.Fatalf("写表单定义失败: %v", err)
	}
	return path
}

// reapplyFakeToken 造一枚本地可判定未过期的假 JWT（不联网、不写真实凭据）。
func reapplyFakeToken(expiry int64) string {
	payload := fmt.Sprintf(`{"exp":%d,"client_id":"kqdk_app","userName":"SENTINEL-PHONE","companyId":"SENTINEL-ORG"}`, expiry)
	return "header." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".signature"
}

// reapplyConfig 造一份配置：token 是假的，只用来拼请求头。
func reapplyConfig() *config.Config {
	return &config.Config{Referer: "https://example.test/oa-att-app/iworkClock", Token: "fake-token"}
}

// reapplyLoggedInConfig 造一份本地判定为「已登录」的配置。
func reapplyLoggedInConfig() *config.Config {
	cfg := reapplyConfig()
	cfg.Token = reapplyFakeToken(time.Now().Add(24 * time.Hour).Unix())
	return cfg
}

// assertNoLeak 检查输出里没有哨兵值。
func assertNoLeak(t *testing.T, output string) {
	t.Helper()
	for _, sentinel := range reapplySentinels {
		if strings.Contains(output, sentinel) {
			t.Errorf("输出里漏了 %s：\n%s", sentinel, output)
		}
	}
}

// assertNoLeakSecrets 检查输出里没有凭据、加密前明文与 URL 参数：
// 文本输出、JSON 输出与报错都要过这一关。
func assertNoLeakSecrets(t *testing.T, output string) {
	t.Helper()
	words := []string{
		"明文", "Authorization", "X-Encrypt-AES-Key", "X-Sign", "X-TIMESTAMP",
		"bukaTime", "fake-token",
	}
	for _, word := range words {
		if strings.Contains(output, word) {
			t.Errorf("输出里出现了 %q：\n%s", word, output)
		}
	}
}

// assertNoLeakWords 在凭据检查之外，再查请求体的字段名：
// 出现了就说明加密前的结构漏出去了。
func assertNoLeakWords(t *testing.T, output string) {
	t.Helper()
	assertNoLeakSecrets(t, output)
	// 注意别把 "formData" 列进来：接口路径 /formData/preview 里本来就有这个词。
	words := []string{"formDefId", "fieldData", "componentType", "fieldId"}
	for _, word := range words {
		if strings.Contains(output, word) {
			t.Errorf("输出里出现了 %q：\n%s", word, output)
		}
	}
}

// reapplyNoNetwork 把默认传输器换成只记账的假实现：任何请求都会被记下来并失败。
func reapplyNoNetwork(t *testing.T) *int {
	t.Helper()
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	requests := 0
	http.DefaultTransport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requests++
		return nil, os.ErrPermission
	})
	return &requests
}

// reapplyFakeFetcher 把读取表单定义的入口换成假的，记下调用次数。
func reapplyFakeFetcher(t *testing.T, model api.ReapplyFormModel, err error) *int {
	t.Helper()
	original := reapplyFormFetcher
	t.Cleanup(func() { reapplyFormFetcher = original })
	calls := 0
	reapplyFormFetcher = func(cfg *config.Config, token string) (api.ReapplyFormModel, error) {
		calls++
		return model, err
	}
	return &calls
}

// reapplyParsedModel 用现有解析代码读 fixture，保证测试里的模型与实现一致。
func reapplyParsedModel(t *testing.T) api.ReapplyFormModel {
	t.Helper()
	model, err := api.ParseReapplyFormModel([]byte(reapplyModelJSON))
	if err != nil {
		t.Fatalf("解析 fixture 失败: %v", err)
	}
	return model
}

func TestRunReapplyPreviewHidesFormContent(t *testing.T) {
	requests := reapplyNoNetwork(t)
	options := Options{
		Date:      "2026-01-15",
		Shift:     "上班",
		ShiftTime: "08:30",
		Reason:    "SENTINEL-REASON",
		FormModel: writeReapplyModel(t),
	}
	output := captureStdout(t, func() {
		if code := RunReapply(reapplyConfig(), options); code != 0 {
			t.Errorf("退出码 = %d，应为 0", code)
		}
	})
	wants := []string{
		"补卡申请（只组装，不发送）",
		"目标日期：2026-01-15",
		"场次：上班卡",
		"补卡时间：08:30",
		"表单组件：2 个",
		"生成字段：2 个",
		"表单：已填好",
		"审批与抄送：未核实",
		"不能直接提交",
		"本地 --form-model（离线）",
		"0 次网络请求",
		api.ReapplyPreviewPath,
		api.ReapplySubmitPath,
		"未发送任何补卡申请（sent=false）",
	}
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("输出里没有 %q：\n%s", want, output)
		}
	}
	assertNoLeak(t, output)
	assertNoLeakWords(t, output)
	if *requests != 0 {
		t.Fatalf("离线模式发出了 %d 个请求，应为 0", *requests)
	}
}

// TestRunReapplyConfirmShowsOnlyCiphertext 加 --confirm 只打印密文与未发送提示，
// 不回显明文、表单内容、密钥、认证与可复用请求头；仍然一个包都不发。
func TestRunReapplyConfirmShowsOnlyCiphertext(t *testing.T) {
	requests := reapplyNoNetwork(t)
	options := Options{
		Date:      "2026-01-15",
		Shift:     "下班",
		ShiftTime: "17:30",
		Reason:    "SENTINEL-REASON",
		FormModel: writeReapplyModel(t),
		Confirm:   true,
	}
	output := captureStdout(t, func() {
		if code := RunReapply(reapplyConfig(), options); code != 0 {
			t.Errorf("退出码 = %d，应为 0", code)
		}
	})
	wants := []string{
		"加密后的请求体（已组装，未发送）",
		"bodyData：",
		"密文长度：",
		"审批人与抄送人未核实",
		"未发送任何补卡申请（sent=false）",
		api.ReapplyPreviewPath,
		api.ReapplySubmitPath,
	}
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("输出里没有 %q：\n%s", want, output)
		}
	}
	assertNoLeak(t, output)
	assertNoLeakWords(t, output)
	if strings.Contains(output, options.Date) || strings.Contains(output, options.ShiftTime) {
		t.Fatal("密文输出不应包含表单时间")
	}
	if *requests != 0 {
		t.Fatalf("--confirm 也不该发请求，实际 %d 个", *requests)
	}
}

// TestRunReapplyJSONHidesFormContent JSON 输出同样不能带明文与表单内容。
func TestRunReapplyJSONHidesFormContent(t *testing.T) {
	requests := reapplyNoNetwork(t)
	for _, confirm := range []bool{false, true} {
		options := Options{
			Date:      "2026-01-15",
			Shift:     "上班",
			Reason:    "SENTINEL-REASON",
			FormModel: writeReapplyModel(t),
			JSONOut:   true,
			Confirm:   confirm,
		}
		output := captureStdout(t, func() {
			if code := RunReapply(reapplyConfig(), options); code != 0 {
				t.Errorf("退出码 = %d，应为 0", code)
			}
		})
		var report map[string]any
		if err := json.Unmarshal([]byte(output), &report); err != nil {
			t.Fatalf("输出不是合法 JSON: %v\n%s", err, output)
		}
		if report["sent"] != false {
			t.Errorf("sent 应该是 false: %v", report["sent"])
		}
		assertNoLeak(t, output)
		assertNoLeakWords(t, output)
		if confirm {
			requests, ok := report["requests"].([]any)
			if !ok || len(requests) != 2 || len(report) != 3 || report["note"] == nil {
				t.Fatal("组装时仅输出密文请求摘要和未提交提示")
			}
			continue
		}
		if report["formFilled"] != true {
			t.Errorf("formFilled 应该是 true: %v", report["formFilled"])
		}
		if report["approvalReady"] != false || report["approversVerified"] != false || report["ccVerified"] != false {
			t.Errorf("审批与抄送都不该是已核实: %v", report)
		}
		if report["submitReady"] != false {
			t.Errorf("submitReady 应该是 false: %v", report["submitReady"])
		}
		if report["processInfoSource"] != "none" {
			t.Errorf("processInfoSource 不对: %v", report["processInfoSource"])
		}
		if report["formSource"] != "local" || report["formReadRequests"] != float64(0) {
			t.Errorf("离线模式应记为 local / 0 次读取: %v", report)
		}
	}
	if *requests != 0 {
		t.Fatalf("JSON 模式发出了 %d 个请求，应为 0", *requests)
	}
}

func TestRunReapplyRejectsBadInput(t *testing.T) {
	requests := reapplyNoNetwork(t)
	model := writeReapplyModel(t)
	cases := []struct {
		name    string
		options Options
		want    string
	}{
		{"缺日期", Options{Shift: "上班", FormModel: model}, "缺少 --date"},
		{"场次不对", Options{Date: "2026-01-15", Shift: "中午", FormModel: model}, "场次只能是"},
		{"无效场次脱敏", Options{Date: "2026-01-15", Shift: "SENTINEL-FIELD-REASON", FetchForm: true}, "场次只能是"},
		{"无效日期脱敏", Options{Date: "SENTINEL-REASON", Shift: "上班", FetchForm: true}, "日期格式"},
		{"无效时刻脱敏", Options{Date: "2026-01-15", Shift: "上班", ShiftTime: "SENTINEL-FIELD-DATE", FetchForm: true}, "时间格式"},
		{"缺表单来源", Options{Date: "2026-01-15", Shift: "上班"}, "缺少表单定义"},
		{"两个来源都给了", Options{Date: "2026-01-15", Shift: "上班", FormModel: model, FetchForm: true}, "只能选一个"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			output := captureStdout(t, func() {
				if code := RunReapply(reapplyConfig(), item.options); code != 2 {
					t.Errorf("退出码 = %d，应为 2", code)
				}
			})
			if !strings.Contains(output, item.want) {
				t.Errorf("输出里没有 %q：\n%s", item.want, output)
			}
			assertNoLeak(t, output)
			assertNoLeakSecrets(t, output)
		})
	}
	if *requests != 0 {
		t.Fatalf("参数错误时不该发请求，实际 %d 个", *requests)
	}
}

// TestRunReapplyDryRunNeverAssembles --dry-run 永远压过 --confirm：
// 只预览，不组装加密请求体。
func TestRunReapplyDryRunNeverAssembles(t *testing.T) {
	requests := reapplyNoNetwork(t)
	options := Options{
		Date:      "2026-01-15",
		Shift:     "上班",
		Reason:    "SENTINEL-REASON",
		FormModel: writeReapplyModel(t),
		Confirm:   true,
		DryRun:    true,
	}
	output := captureStdout(t, func() {
		if code := RunReapply(reapplyConfig(), options); code != 0 {
			t.Errorf("退出码 = %d，应为 0", code)
		}
	})
	if strings.Contains(output, "bodyData") {
		t.Errorf("--dry-run 下不该打印密文：\n%s", output)
	}
	assertNoLeak(t, output)
	assertNoLeakWords(t, output)
	if *requests != 0 {
		t.Fatalf("--dry-run 也不该发请求，实际 %d 个", *requests)
	}
}

// TestRunReapplyErrorsHideFormContent 报错时也不能把表单里的东西带出来，
// 报错里也不带文件路径（路径里可能有人的名字）。
func TestRunReapplyErrorsHideFormContent(t *testing.T) {
	requests := reapplyNoNetwork(t)
	broken := filepath.Join(t.TempDir(), "broken.json")
	if err := os.WriteFile(broken, []byte(`{"formDefId": "SENTINEL-FORM-DEF-ID:7", "assemblyList": [`), 0o600); err != nil {
		t.Fatalf("写坏表单定义失败: %v", err)
	}
	noDef := filepath.Join(t.TempDir(), "nodef.json")
	content := `{"name": "SENTINEL-FORM-NAME", "formId": "SENTINEL-FORM-ID", "assemblyList": [{"id": "SENTINEL-FIELD-DATE"}]}`
	if err := os.WriteFile(noDef, []byte(content), 0o600); err != nil {
		t.Fatalf("写表单定义失败: %v", err)
	}
	// 文件名的路径里可能有人的名字，报错里不能带出来。
	missing := filepath.Join(t.TempDir(), "SENTINEL-LABEL-DATE", "SENTINEL-FIELD-REASON.json")
	cases := []struct {
		name string
		path string
	}{
		{"JSON 坏了", broken},
		{"缺 formDefId", noDef},
		{"文件不存在", missing},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			output := captureStdout(t, func() {
				options := Options{Date: "2026-01-15", Shift: "上班", FormModel: item.path}
				if code := RunReapply(reapplyConfig(), options); code != 2 {
					t.Errorf("退出码 = %d，应为 2", code)
				}
			})
			assertNoLeak(t, output)
			assertNoLeakSecrets(t, output)
		})
	}
	if *requests != 0 {
		t.Fatalf("报错路径不该发请求，实际 %d 个", *requests)
	}
}

// TestRunReapplyValidatesReason 事由必填、超长都要报错，且报错不回显事由。
func TestRunReapplyValidatesReason(t *testing.T) {
	requests := reapplyNoNetwork(t)
	model := writeReapplyModel(t)
	cases := []struct {
		name   string
		reason string
	}{
		{"没给事由", ""},
		{"事由只有空白", "   "},
		{"事由超过上限", strings.Repeat("理", 1001)},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			output := captureStdout(t, func() {
				options := Options{
					Date: "2026-01-15", Shift: "上班", FormModel: model, Reason: item.reason,
				}
				if code := RunReapply(reapplyConfig(), options); code != 2 {
					t.Errorf("退出码 = %d，应为 2", code)
				}
			})
			assertNoLeak(t, output)
			assertNoLeakSecrets(t, output)
			trimmed := strings.TrimSpace(item.reason)
			if trimmed != "" && strings.Contains(output, trimmed) {
				t.Errorf("报错里回显了事由：\n%s", output)
			}
		})
	}
	if *requests != 0 {
		t.Fatalf("校验失败时不该发请求，实际 %d 个", *requests)
	}
}

// TestRunReapplyFetchFormReadsOnce 显式 --fetch-form 时恰好读一次表单定义，
// 输出把「读取表单」与「发送申请」分开说，且一个补卡请求都不发。
func TestRunReapplyFetchFormReadsOnce(t *testing.T) {
	requests := reapplyNoNetwork(t)
	calls := reapplyFakeFetcher(t, reapplyParsedModel(t), nil)
	options := Options{
		Date:      "2026-01-15",
		Shift:     "上班",
		ShiftTime: "08:30",
		Reason:    "SENTINEL-REASON",
		FetchForm: true,
		Confirm:   true,
	}
	output := captureStdout(t, func() {
		if code := RunReapply(reapplyLoggedInConfig(), options); code != 0 {
			t.Errorf("退出码 = %d，应为 0", code)
		}
	})
	if *calls != 1 {
		t.Fatalf("读取表单定义的次数 = %d，应恰好 1 次", *calls)
	}
	if *requests != 0 {
		t.Fatalf("--fetch-form 下不该发出补卡请求，实际 %d 个", *requests)
	}
	wants := []string{
		"已只读获取表单",
		"未发送任何补卡申请（sent=false）",
	}
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("输出里没有 %q：\n%s", want, output)
		}
	}
	assertNoLeak(t, output)
	assertNoLeakWords(t, output)
}

// TestRunReapplyFetchFormRejectsLocalModel 两个来源互斥：给了 --form-model 就不再读取。
func TestRunReapplyFetchFormRejectsLocalModel(t *testing.T) {
	requests := reapplyNoNetwork(t)
	calls := reapplyFakeFetcher(t, reapplyParsedModel(t), nil)
	output := captureStdout(t, func() {
		options := Options{
			Date: "2026-01-15", Shift: "上班", Reason: "SENTINEL-REASON",
			FormModel: writeReapplyModel(t), FetchForm: true,
		}
		if code := RunReapply(reapplyLoggedInConfig(), options); code != 2 {
			t.Errorf("退出码 = %d，应为 2", code)
		}
	})
	if !strings.Contains(output, "只能选一个") {
		t.Errorf("输出里没有互斥提示：\n%s", output)
	}
	if *calls != 0 {
		t.Fatalf("互斥时不该读取表单定义，实际 %d 次", *calls)
	}
	if *requests != 0 {
		t.Fatalf("互斥时不该发请求，实际 %d 个", *requests)
	}
	assertNoLeak(t, output)
}

// TestRunReapplyFetchFormNeedsLogin 没有可用登录态就提示先登录：
// 不自动登录、不续期、不探测，一个请求都不发。
func TestRunReapplyFetchFormNeedsLogin(t *testing.T) {
	requests := reapplyNoNetwork(t)
	calls := reapplyFakeFetcher(t, reapplyParsedModel(t), nil)
	configs := map[string]*config.Config{
		"没有 token": reapplyConfig(),
		"token 过期": func() *config.Config {
			cfg := reapplyConfig()
			cfg.Token = reapplyFakeToken(time.Now().Add(-24 * time.Hour).Unix())
			return cfg
		}(),
	}
	for name, cfg := range configs {
		t.Run(name, func(t *testing.T) {
			output := captureStdout(t, func() {
				options := Options{
					Date: "2026-01-15", Shift: "上班", Reason: "SENTINEL-REASON", FetchForm: true,
				}
				if code := RunReapply(cfg, options); code != 1 {
					t.Errorf("退出码 = %d，应为 1", code)
				}
			})
			if !strings.Contains(output, "未登录") || !strings.Contains(output, "qmc login") {
				t.Errorf("应提示先登录：\n%s", output)
			}
			assertNoLeak(t, output)
			assertNoLeakSecrets(t, output)
		})
	}
	if *calls != 0 {
		t.Fatalf("没有登录态时不该读取表单定义，实际 %d 次", *calls)
	}
	if *requests != 0 {
		t.Fatalf("没有登录态时不该发请求，实际 %d 个", *requests)
	}
}

// TestRunReapplyFetchFormFailureDoesNotFallBack 读取失败就报错，
// 不偷偷回退到本地文件，也不发任何补卡请求。
func TestRunReapplyFetchFormFailureDoesNotFallBack(t *testing.T) {
	requests := reapplyNoNetwork(t)
	calls := reapplyFakeFetcher(t, api.ReapplyFormModel{}, fmt.Errorf("读取补卡表单定义失败：HTTP 500"))
	output := captureStdout(t, func() {
		options := Options{
			Date: "2026-01-15", Shift: "上班", Reason: "SENTINEL-REASON",
			FetchForm: true,
		}
		if code := RunReapply(reapplyLoggedInConfig(), options); code != 1 {
			t.Errorf("退出码 = %d，应为 1", code)
		}
	})
	if *calls != 1 {
		t.Fatalf("读取次数 = %d，应恰好 1 次（不重试）", *calls)
	}
	if *requests != 0 {
		t.Fatalf("读取失败时不该发补卡请求，实际 %d 个", *requests)
	}
	if !strings.Contains(output, "读取表单定义失败") {
		t.Errorf("输出里没有失败原因：\n%s", output)
	}
	assertNoLeak(t, output)
	assertNoLeakSecrets(t, output)
}

// TestRunReapplySendsNothing 本命令一个包都不该发出去。
func TestRunReapplySendsNothing(t *testing.T) {
	requests := reapplyNoNetwork(t)
	options := Options{
		Date:      "2026-01-15",
		Shift:     "上班",
		Reason:    "SENTINEL-REASON",
		FormModel: writeReapplyModel(t),
		Confirm:   true,
	}
	captureStdout(t, func() {
		if code := RunReapply(reapplyConfig(), options); code != 0 {
			t.Errorf("退出码 = %d，应为 0", code)
		}
	})
	if *requests != 0 {
		t.Fatalf("补卡命令发出了 %d 个请求，本阶段一个都不许发", *requests)
	}
}

// reapplyPeopleModelJSON 是一份虚构表单：除了两个必填组件，还挂了一个
// 审批人/抄送人类组件（linkman），组件里埋着人员的姓名与编号。
const reapplyPeopleModelJSON = `{
  "formDefId": "SENTINEL-FORM-DEF-ID:7",
  "formId": "SENTINEL-FORM-ID",
  "formType": "PROC",
  "name": "SENTINEL-FORM-NAME",
  "assemblyList": [
    {"id": "SENTINEL-FIELD-DATE", "type": "date", "colName": null,
     "props": {"label": "SENTINEL-LABEL-DATE", "radio": "YYYY-MM-DD HH:mm", "required": true, "maxLength": 100}},
    {"id": "SENTINEL-FIELD-REASON", "type": "textarea", "colName": null,
     "props": {"label": "SENTINEL-LABEL-REASON", "required": true, "maxLength": 1000}},
    {"id": "SENTINEL-FIELD-PERSON", "type": "linkman", "colName": null,
     "props": {"label": "SENTINEL-LABEL-PERSON", "storeval": {"text": "SENTINEL-PERSON-NAME", "value": "SENTINEL-PERSON-ID"}}}
  ]
}`

// writeReapplyPeopleModel 把带审批人组件的表单定义写到临时文件里。
func writeReapplyPeopleModel(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "form-model-people.json")
	if err := os.WriteFile(path, []byte(reapplyPeopleModelJSON), 0o600); err != nil {
		t.Fatalf("写表单定义失败: %v", err)
	}
	return path
}

// TestRunReapplyDoesNotFillPeople 审批人/抄送人类组件没有可靠资料：
// 跳过、不自动填人，也不把人员信息带进输出。
func TestRunReapplyDoesNotFillPeople(t *testing.T) {
	requests := reapplyNoNetwork(t)
	options := Options{
		Date:      "2026-01-15",
		Shift:     "上班",
		Reason:    "SENTINEL-REASON",
		FormModel: writeReapplyPeopleModel(t),
	}
	output := captureStdout(t, func() {
		if code := RunReapply(reapplyConfig(), options); code != 0 {
			t.Errorf("退出码 = %d，应为 0", code)
		}
	})
	if !strings.Contains(output, "跳过的可选组件：linkman") {
		t.Errorf("应说明跳过了人员类组件：\n%s", output)
	}
	if !strings.Contains(output, "不自动填人") {
		t.Errorf("应说明不自动填人：\n%s", output)
	}
	for _, secret := range []string{
		"SENTINEL-PERSON-NAME", "SENTINEL-PERSON-ID", "SENTINEL-FIELD-PERSON", "SENTINEL-LABEL-PERSON",
	} {
		if strings.Contains(output, secret) {
			t.Errorf("输出里漏了 %s：\n%s", secret, output)
		}
	}
	assertNoLeak(t, output)
	assertNoLeakWords(t, output)
	if *requests != 0 {
		t.Fatalf("不该发请求，实际 %d 个", *requests)
	}
}

// TestRunReapplyRejectsRequiredPeopleComponent 必填的人员类组件直接报错，
// 不猜该填谁。
func TestRunReapplyRejectsRequiredPeopleComponent(t *testing.T) {
	requests := reapplyNoNetwork(t)
	path := filepath.Join(t.TempDir(), "form-model-people-required.json")
	content := `{
  "formDefId": "SENTINEL-FORM-DEF-ID:7",
  "formId": "SENTINEL-FORM-ID",
  "formType": "PROC",
  "assemblyList": [
    {"id": "SENTINEL-FIELD-PERSON", "type": "linkman",
     "props": {"label": "SENTINEL-LABEL-PERSON", "required": true}}
  ]
}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写表单定义失败: %v", err)
	}
	output := captureStdout(t, func() {
		options := Options{Date: "2026-01-15", Shift: "上班", FormModel: path}
		if code := RunReapply(reapplyConfig(), options); code != 2 {
			t.Errorf("退出码 = %d，应为 2", code)
		}
	})
	if !strings.Contains(output, "未支持的必填组件") {
		t.Errorf("应报未支持的必填组件：\n%s", output)
	}
	assertNoLeak(t, output)
	assertNoLeakSecrets(t, output)
	if *requests != 0 {
		t.Fatalf("不该发请求，实际 %d 个", *requests)
	}
}

// TestRunReapplyProcessInfoFromCommandLine 命令行给了流程信息时，
// 也只标成「未核实」，不会变成「审批流程已就绪」。
func TestRunReapplyProcessInfoFromCommandLine(t *testing.T) {
	requests := reapplyNoNetwork(t)
	nodes := filepath.Join(t.TempDir(), "nodes.json")
	if err := os.WriteFile(nodes, []byte(`[]`), 0o600); err != nil {
		t.Fatalf("写节点文件失败: %v", err)
	}
	options := Options{
		Date:        "2026-01-15",
		Shift:       "上班",
		Reason:      "SENTINEL-REASON",
		FormModel:   writeReapplyModel(t),
		ProcessCode: "process_code_example",
		NodeDtos:    nodes,
	}
	output := captureStdout(t, func() {
		if code := RunReapply(reapplyConfig(), options); code != 0 {
			t.Errorf("退出码 = %d，应为 0", code)
		}
	})
	if !strings.Contains(output, "流程信息来自命令行输入（未核实）") {
		t.Errorf("命令行给的流程信息也该标成未核实：\n%s", output)
	}
	if strings.Contains(output, "审批流程已就绪") {
		t.Errorf("不该说审批流程已就绪：\n%s", output)
	}
	assertNoLeak(t, output)
	assertNoLeakWords(t, output)
	if *requests != 0 {
		t.Fatalf("不该发请求，实际 %d 个", *requests)
	}
}

// roundTripFunc 把函数当成 http.RoundTripper 用。
type roundTripFunc func(request *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }
