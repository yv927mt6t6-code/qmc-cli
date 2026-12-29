package api

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// reapplyTestKey 是测试里固定用的会话密钥：本地 mock 服务器要用它加密响应。
const reapplyTestKey = "ABCDEFGHIJKLMNOP"

// reapplyFormModelFixture 造一份虚构的补卡表单定义，形状照真机核对到的那份：
// formType=PROC、两个必填组件（日期 + 多行文本）、colName 为 null。
// 组件 id、表单 id 都是假的，不写死任何真实标识。
func reapplyFormModelFixture() ReapplyFormModel {
	return ReapplyFormModel{
		FormDefID: "form_def_example:7",
		FormID:    "form_def_example",
		FormType:  "PROC",
		Name:      "补卡申请（示例）",
		AssemblyList: []ReapplyFormNode{
			{ID: "date_example", Type: "date", Props: ReapplyFormProps{
				Label: "补卡时间", Radio: "YYYY-MM-DD HH:mm", Required: true, MaxLength: 100}},
			{ID: "textarea_example", Type: "textarea", Props: ReapplyFormProps{
				Label: "补卡理由", Required: true, MaxLength: 1000}},
		},
	}
}

// reapplyModelWith 在 fixture 后面再挂几个组件。
func reapplyModelWith(extra ...ReapplyFormNode) ReapplyFormModel {
	model := reapplyFormModelFixture()
	model.AssemblyList = append(model.AssemblyList, extra...)
	return model
}

func TestParseReapplyShift(t *testing.T) {
	cases := map[string]ReapplyShift{
		"上班": ReapplyOnDuty, "上班卡": ReapplyOnDuty, "on": ReapplyOnDuty, "1": ReapplyOnDuty,
		"下班": ReapplyOffDuty, "下班卡": ReapplyOffDuty, "off": ReapplyOffDuty, "2": ReapplyOffDuty,
	}
	for text, want := range cases {
		got, err := ParseReapplyShift(text)
		if err != nil {
			t.Fatalf("ParseReapplyShift(%q) 报错: %v", text, err)
		}
		if got != want {
			t.Errorf("ParseReapplyShift(%q) = %v，应为 %v", text, got, want)
		}
	}
	if _, err := ParseReapplyShift("中午"); err == nil {
		t.Error("ParseReapplyShift(\"中午\") 应该报错")
	}
}

// TestReapplyBukaTimeUsesLocalTimeToUTC 核对 bukaTime 的算法：
// 本地时间（UTC+8）的 2026-01-15 08:30 → UTC 的 2026-01-15T00:30:00.000Z。
func TestReapplyBukaTimeUsesLocalTimeToUTC(t *testing.T) {
	location := time.FixedZone("UTC+8", 8*60*60)
	got, err := ReapplyBukaTime(ReapplyTarget{Date: "2026-01-15", Shift: ReapplyOnDuty, Time: "08:30"}, location)
	if err != nil {
		t.Fatalf("ReapplyBukaTime 报错: %v", err)
	}
	if got != "2026-01-15T00:30:00.000Z" {
		t.Fatalf("bukaTime = %q，应为 2026-01-15T00:30:00.000Z", got)
	}
	page := ReapplyPageURL(got)
	if !strings.Contains(page, "code=bukashenqing") || !strings.Contains(page, "bukaTime=2026-01-15T00%3A30%3A00.000Z") {
		t.Errorf("表单页地址不对: %s", page)
	}
}

func TestReapplyBukaTimeRejectsBadInput(t *testing.T) {
	if _, err := ReapplyBukaTime(ReapplyTarget{Date: "2026/12/10", Time: "08:30"}, time.Local); err == nil {
		t.Error("日期格式不对时应该报错")
	}
	if _, err := ReapplyBukaTime(ReapplyTarget{Date: "2026-01-15", Time: "8:30"}, time.Local); err == nil {
		t.Error("时间格式不对时应该报错")
	}
}

// TestParseReapplyFormModelRequiresIds 缺 formDefId、组件列表或 formId 都要报错：
// 少了哪个都拼不出提交体，不能当成成功。
func TestParseReapplyFormModelRequiresIds(t *testing.T) {
	cases := map[string]string{
		"缺 formDefId": `{"formId":"form_id_example","assemblyList":[{"id":"date_example"}]}`,
		"缺 formId":    `{"formDefId":"form_def_example:7","assemblyList":[{"id":"date_example"}]}`,
		"缺组件列表":       `{"formDefId":"form_def_example:7","formId":"form_id_example"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseReapplyFormModel([]byte(body)); err == nil {
				t.Errorf("%s 应该报错", name)
			}
		})
	}
	if _, err := ParseReapplyFormModel([]byte("{")); err == nil {
		t.Error("不是合法 JSON 时应该报错")
	}
}

// TestFormDefVersion formDefId 带版本后缀，formId 不带：两者不能混用。
func TestFormDefVersion(t *testing.T) {
	model := reapplyFormModelFixture()
	if got := model.FormDefVersion(); got != "7" {
		t.Errorf("版本 = %q，应为 7", got)
	}
	if strings.Contains(model.FormID, ":") {
		t.Errorf("formId 不该带版本后缀: %s", model.FormID)
	}
	plain := ReapplyFormModel{FormDefID: "form_def_example"}
	if got := plain.FormDefVersion(); got != "" {
		t.Errorf("没有版本后缀时应为空，实际 %q", got)
	}
}

// TestBuildReapplyFieldsFillsDateAndReason 两个必填组件都要填上：
// 日期填毫秒时间戳、format 取 radio；理由填 --reason。
// 表单里没有下拉，就不该凭空造一个场次字段。
func TestBuildReapplyFieldsFillsDateAndReason(t *testing.T) {
	target := ReapplyTarget{Date: "2026-01-15", Shift: ReapplyOnDuty, Time: "08:30"}
	build, err := BuildReapplyFields(reapplyFormModelFixture(), target, "示例事由")
	if err != nil {
		t.Fatalf("BuildReapplyFields 报错: %v", err)
	}
	if len(build.Fields) != 2 {
		t.Fatalf("字段数 = %d，应为 2", len(build.Fields))
	}
	if build.SkippedTypes != nil {
		t.Errorf("不该有跳过的组件: %v", build.SkippedTypes)
	}
	date := build.Fields[0]
	if date.ComponentType != "date" || date.FieldID != "date_example" || date.Label != "补卡时间" {
		t.Errorf("第一个字段不对: %+v", date)
	}
	if date.Format != "YYYY-MM-DD HH:mm" {
		t.Errorf("日期字段的 format = %q，应取组件的 radio", date.Format)
	}
	millis, ok := date.FieldData["value"].(int64)
	if !ok {
		t.Fatalf("日期字段的值不是毫秒时间戳: %#v", date.FieldData["value"])
	}
	expected := time.Date(2026, 1, 15, 8, 30, 0, 0, time.Local).UnixMilli()
	if millis != expected {
		t.Errorf("日期字段的值 = %d，应为 %d", millis, expected)
	}
	reason := build.Fields[1]
	if reason.ComponentType != "textarea" || reason.FieldID != "textarea_example" {
		t.Errorf("第二个字段不对: %+v", reason)
	}
	if reason.FieldData["value"] != "示例事由" {
		t.Errorf("理由字段没填上 --reason: %#v", reason.FieldData)
	}
	for _, field := range build.Fields {
		if field.ComponentType == "select" {
			t.Errorf("表单里没有下拉，不该造场次字段: %+v", field)
		}
	}
}

// TestBuildReapplyFieldsOmitsUnknownColumn 定义里 colName 是 null 时不编列名，
// 序列化出来就没有 column 键。
func TestBuildReapplyFieldsOmitsUnknownColumn(t *testing.T) {
	build, err := BuildReapplyFields(reapplyFormModelFixture(),
		ReapplyTarget{Date: "2026-01-15", Shift: ReapplyOnDuty, Time: "08:30"}, "示例事由")
	if err != nil {
		t.Fatalf("BuildReapplyFields 报错: %v", err)
	}
	if build.ColumnsOmitted != 2 {
		t.Errorf("ColumnsOmitted = %d，应为 2", build.ColumnsOmitted)
	}
	for _, field := range build.Fields {
		if field.Column != "" {
			t.Errorf("colName 为 null 时不该有列名: %q", field.Column)
		}
		encoded, err := json.Marshal(field)
		if err != nil {
			t.Fatalf("序列化字段失败: %v", err)
		}
		if strings.Contains(string(encoded), `"column"`) {
			t.Errorf("序列化结果里不该有 column 键: %s", encoded)
		}
	}
}

// TestBuildReapplyFieldsUsesNodeColName 组件自己带 colName 时用它；
// props.colName 优先。
func TestBuildReapplyFieldsUsesNodeColName(t *testing.T) {
	nodeColumn := "col_from_node"
	model := reapplyModelWith(ReapplyFormNode{
		ID: "textarea_extra", Type: "textarea", ColName: &nodeColumn,
		Props: ReapplyFormProps{Label: "备注", MaxLength: 10},
	})
	build, err := BuildReapplyFields(model,
		ReapplyTarget{Date: "2026-01-15", Shift: ReapplyOnDuty, Time: "08:30"}, "示例事由")
	if err != nil {
		t.Fatalf("BuildReapplyFields 报错: %v", err)
	}
	last := build.Fields[len(build.Fields)-1]
	if last.Column != "col_from_node" {
		t.Errorf("column = %q，应取组件自己的 colName", last.Column)
	}
	if build.ColumnsOmitted != 2 {
		t.Errorf("ColumnsOmitted = %d，应为 2（只有 fixture 的两个组件缺列名）", build.ColumnsOmitted)
	}
}

// TestBuildReapplyFieldsRejectsBlankRequiredReason 理由必填，没给就报错；
// 报错里不能带组件 id、标题或事由。
func TestBuildReapplyFieldsRejectsBlankRequiredReason(t *testing.T) {
	for _, reason := range []string{"", "   "} {
		_, err := BuildReapplyFields(reapplyFormModelFixture(),
			ReapplyTarget{Date: "2026-01-15", Shift: ReapplyOnDuty, Time: "08:30"}, reason)
		if err == nil {
			t.Fatalf("理由为空（%q）时应该报错", reason)
		}
		if !strings.Contains(err.Error(), "--reason") {
			t.Errorf("报错应提示用 --reason: %v", err)
		}
		for _, secret := range []string{"textarea_example", "补卡理由", "date_example"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("报错里漏了 %s: %v", secret, err)
			}
		}
	}
}

// TestBuildReapplyFieldsRejectsTooLongReason 文本超过 maxLength 就报错，
// 正好等于上限可以过。
func TestBuildReapplyFieldsRejectsTooLongReason(t *testing.T) {
	target := ReapplyTarget{Date: "2026-01-15", Shift: ReapplyOnDuty, Time: "08:30"}
	ok := strings.Repeat("理", 1000)
	if _, err := BuildReapplyFields(reapplyFormModelFixture(), target, ok); err != nil {
		t.Fatalf("正好 1000 个字符应该通过: %v", err)
	}
	tooLong := strings.Repeat("理", 1001)
	_, err := BuildReapplyFields(reapplyFormModelFixture(), target, tooLong)
	if err == nil {
		t.Fatal("1001 个字符应该报错")
	}
	if strings.Contains(err.Error(), tooLong) {
		t.Errorf("报错里不该回显事由: %v", err)
	}
}

// TestBuildReapplyFieldsRejectsUnsupportedRequired 没核实过的必填组件直接报错，
// 不猜它该填什么。
func TestBuildReapplyFieldsRejectsUnsupportedRequired(t *testing.T) {
	model := reapplyModelWith(ReapplyFormNode{
		ID: "select_example", Type: "select",
		Props: ReapplyFormProps{Label: "班次", Required: true},
	})
	_, err := BuildReapplyFields(model,
		ReapplyTarget{Date: "2026-01-15", Shift: ReapplyOnDuty, Time: "08:30"}, "示例事由")
	if err == nil {
		t.Fatal("未支持的必填组件应该报错")
	}
	if !strings.Contains(err.Error(), "select") {
		t.Errorf("报错里应带上组件类型: %v", err)
	}
}

// TestBuildReapplyFieldsSkipsOptionalUnsupported 可选但没核实过的组件跳过，
// 并把类型记进 SkippedTypes，不当成成功填了值。
func TestBuildReapplyFieldsSkipsOptionalUnsupported(t *testing.T) {
	model := reapplyModelWith(
		ReapplyFormNode{ID: "linkman_example", Type: "linkman", Props: ReapplyFormProps{
			Label: "审批人", Store: json.RawMessage(`{"text":"SENTINEL-PERSON-NAME","value":"SENTINEL-PERSON-ID"}`),
		}},
		ReapplyFormNode{ID: "select_example", Type: "select", Props: ReapplyFormProps{Label: "班次"}},
	)
	build, err := BuildReapplyFields(model,
		ReapplyTarget{Date: "2026-01-15", Shift: ReapplyOnDuty, Time: "08:30"}, "示例事由")
	if err != nil {
		t.Fatalf("可选的未支持组件不该报错: %v", err)
	}
	if len(build.Fields) != 2 {
		t.Fatalf("字段数 = %d，应为 2（未支持的组件不生成字段）", len(build.Fields))
	}
	if len(build.SkippedTypes) != 2 || build.SkippedTypes[0] != "linkman" || build.SkippedTypes[1] != "select" {
		t.Errorf("SkippedTypes = %v，应为 [linkman select]", build.SkippedTypes)
	}
	// 审批人/抄送人组件不能被自动填上：字段里不该出现人员的姓名或编号。
	encoded, err := json.Marshal(build.Fields)
	if err != nil {
		t.Fatalf("序列化字段失败: %v", err)
	}
	for _, secret := range []string{"SENTINEL-PERSON-NAME", "SENTINEL-PERSON-ID", "linkman_example"} {
		if strings.Contains(string(encoded), secret) {
			t.Errorf("字段里出现了 %s：%s", secret, encoded)
		}
	}
}

// TestReapplyPayloadFieldNames 钉死两个请求体的字段名与类型：
func TestReapplyPayloadFieldNames(t *testing.T) {
	fields := []ReapplyField{{
		ComponentType: "date", FieldID: "date_example", Label: "补卡时间",
		Format: "YYYY-MM-DD HH:mm", FieldData: map[string]any{"value": int64(1)},
	}}
	preview, err := json.Marshal(ReapplyPreviewPayload{FormDefID: "form_def_example:7", Value: fields})
	if err != nil {
		t.Fatalf("序列化预览请求体失败: %v", err)
	}
	want := `{"formDefId":"form_def_example:7","value":[{"componentType":"date",` +
		`"fieldId":"date_example","label":"补卡时间","format":"YYYY-MM-DD HH:mm","fieldData":{"value":1}}]}`
	if string(preview) != want {
		t.Errorf("预览请求体 = %s\n应为 %s", preview, want)
	}
	submit, err := json.Marshal(ReapplySubmitPayload{
		FormDefID: "form_def_example:7",
		FormData:  fields,
		ProcessData: ReapplyProcessData{
			ProcessCode: "process_code_example",
			FormID:      "form_def_example:7",
			NodeDtos:    []map[string]any{},
		},
	})
	if err != nil {
		t.Fatalf("序列化提交请求体失败: %v", err)
	}
	wantSubmit := `{"formDefId":"form_def_example:7","formData":[{"componentType":"date",` +
		`"fieldId":"date_example","label":"补卡时间","format":"YYYY-MM-DD HH:mm","fieldData":{"value":1}}],` +
		`"processData":{"processCode":"process_code_example","formId":"form_def_example:7","nodeDtos":[]}}`
	if string(submit) != wantSubmit {
		t.Errorf("提交请求体 = %s\n应为 %s", submit, wantSubmit)
	}
}

// TestEncryptBodyMatchesCapturedLength 用抓包里量到的密文长度反查加密方案：
// getLimitAndRecheckTimes 的明文是 {}，抓到的 bodyData 是 24 个 base64 字符；
// formModel/v2/getForm 的明文是 {"code":"bukashenqing"}，抓到的 bodyData 是 64 个字符。
func TestEncryptBodyMatchesCapturedLength(t *testing.T) {
	limit, err := encryptBody(map[string]any{}, reapplyTestKey)
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	if len(limit) != 24 {
		t.Errorf("空对象的密文长度 = %d，应为 24（抓包实测）", len(limit))
	}
	form, err := encryptBody(map[string]any{"code": ReapplyFormCode}, reapplyTestKey)
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	if len(form) != 64 {
		t.Errorf("表单定义请求的密文长度 = %d，应为 64（抓包实测）", len(form))
	}
}

// TestEncryptBodyMatchesFrontEndScheme 重写一遍前端的加密算法，
// 逐字节比对 encryptBody 的输出。
func TestEncryptBodyMatchesFrontEndScheme(t *testing.T) {
	payload := map[string]any{"formDefId": "form_def_example:7", "value": []any{"示例"}}
	ours, err := encryptBody(payload, reapplyTestKey)
	if err != nil {
		t.Fatalf("encryptBody 报错: %v", err)
	}
	theirs := frontEndEncrypt(t, payload, reapplyTestKey)
	if ours != theirs {
		t.Errorf("密文与前端算法不一致:\n本程序 %s\n前端   %s", ours, theirs)
	}
}

// frontEndEncrypt 按前端 JS 的写法做一遍加密。
func frontEndEncrypt(t *testing.T, payload any, aesKey string) string {
	t.Helper()
	raw, err := CompactJSON(payload)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	escaped := jsEncodeURIComponent(base64.StdEncoding.EncodeToString([]byte(raw)))
	block, err := aes.NewCipher([]byte(aesKey))
	if err != nil {
		t.Fatalf("建 AES 失败: %v", err)
	}
	plain := PKCS7Pad([]byte(escaped), aes.BlockSize)
	cipherText := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, []byte(AESIV)).CryptBlocks(cipherText, plain)
	return base64.StdEncoding.EncodeToString(cipherText)
}

// jsEncodeURIComponent 是前端用的 URL 转义：
// 只留下 A-Za-z0-9 - _ . ! ~ * ' ( ) 不转义。
func jsEncodeURIComponent(text string) string {
	const hexDigits = "0123456789ABCDEF"
	var out strings.Builder
	for index := 0; index < len(text); index++ {
		char := text[index]
		if (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') ||
			strings.IndexByte("-_.!~*'()", char) >= 0 {
			out.WriteByte(char)
			continue
		}
		out.WriteByte('%')
		out.WriteByte(hexDigits[char>>4])
		out.WriteByte(hexDigits[char&0x0f])
	}
	return out.String()
}

// TestPrepareReapplyRequestDoesNotSend 是本阶段最要紧的一条：
// 组装补卡请求时一个包都不能发出去。
func TestPrepareReapplyRequestDoesNotSend(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		hits++
		writer.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	original := newAESKey
	newAESKey = func() (string, error) { return reapplyTestKey, nil }
	t.Cleanup(func() { newAESKey = original })

	client := NewAttendanceClient("", "test-token", time.Second)
	client.base = server.URL
	fields := []ReapplyField{{
		ComponentType: "date", FieldID: "date_example", Label: "补卡时间",
		Format: "YYYY-MM-DD HH:mm", FieldData: map[string]any{"value": int64(1)},
	}}
	request, err := client.PrepareReapplyRequest(ReapplyPreviewPath,
		ReapplyPreviewPayload{FormDefID: "form_def_example:7", Value: fields},
		ReapplyPageURL("2026-01-15T00:30:00.000Z"))
	if err != nil {
		t.Fatalf("组装请求失败: %v", err)
	}
	if hits != 0 {
		t.Fatalf("组装补卡请求时发出了 %d 个请求，本阶段不允许发任何请求", hits)
	}
	if request.method != "POST" || request.path != ReapplyPreviewPath {
		t.Errorf("请求方法/路径不对: %s %s", request.method, request.path)
	}
	for _, name := range []string{"X-Sign", "X-TIMESTAMP", "X-Encrypt-AES-Key", "Content-Type", "Referer"} {
		if request.headers[name] == "" {
			t.Errorf("请求头里少了 %s", name)
		}
	}
	if !strings.Contains(request.headers["Referer"], "code=bukashenqing") {
		t.Errorf("Referer 不对: %s", request.headers["Referer"])
	}

	// 请求体是 {"bodyData":"<密文>"}；用会话密钥解回来，应当是原来的明文。
	var envelope map[string]string
	if err := json.Unmarshal([]byte(request.body), &envelope); err != nil {
		t.Fatalf("请求体不是合法 JSON: %v", err)
	}
	plain, err := decryptBody(envelope["bodyData"], request.aesKey)
	if err != nil {
		t.Fatalf("解密请求体失败: %v", err)
	}
	if plain["formDefId"] != "form_def_example:7" {
		t.Errorf("解密出的明文不对: %#v", plain)
	}
	values, _ := plain["value"].([]any)
	if len(values) != 1 {
		t.Fatalf("明文里的字段数 = %d，应为 1", len(values))
	}
	first, _ := values[0].(map[string]any)
	if first["fieldId"] != "date_example" || first["componentType"] != "date" {
		t.Errorf("明文字段不对: %#v", first)
	}

	// 签名要对得上：MD5(盐 + 时间戳 + {"bodyData":密文})。
	want, err := computeSign(parseTimestamp(t, request.headers["X-TIMESTAMP"]), envelope["bodyData"])
	if err != nil {
		t.Fatalf("算签名失败: %v", err)
	}
	if want != request.headers["X-Sign"] {
		t.Errorf("X-Sign 对不上: %s ≠ %s", request.headers["X-Sign"], want)
	}
}

// parseTimestamp 把毫秒时间戳解析出来。
func parseTimestamp(t *testing.T, text string) int64 {
	t.Helper()
	var value int64
	for index := 0; index < len(text); index++ {
		char := text[index]
		if char < '0' || char > '9' {
			t.Fatalf("时间戳不是数字: %q", text)
		}
		value = value*10 + int64(char-'0')
	}
	return value
}

// TestReapplyRequestSummaryHidesSecrets 摘要里只该有方法、路径与密文：
// 没有明文、没有密钥、没有认证、也没有可复用请求头。
func TestReapplyRequestSummaryHidesSecrets(t *testing.T) {
	original := newAESKey
	newAESKey = func() (string, error) { return reapplyTestKey, nil }
	t.Cleanup(func() { newAESKey = original })

	client := NewAttendanceClient("", "fake-token", time.Second)
	fields := []ReapplyField{{
		ComponentType: "textarea", FieldID: "SENTINEL-FIELD",
		Label: "SENTINEL-LABEL", FieldData: map[string]any{"value": "SENTINEL-REASON"},
	}}
	request, err := client.PrepareReapplyRequest(ReapplySubmitPath,
		ReapplySubmitPayload{FormDefID: "SENTINEL-FORM-DEF-ID", FormData: fields},
		ReapplyPageURL("2026-01-15T00:30:00.000Z"))
	if err != nil {
		t.Fatalf("组装请求失败: %v", err)
	}
	summary := request.Summary()
	if summary.Method != "POST" || summary.Path != ReapplySubmitPath {
		t.Errorf("摘要的方法/路径不对: %+v", summary)
	}
	if summary.Sent {
		t.Error("摘要里的 sent 应该是 false")
	}
	if summary.BodyData == "" || summary.BodyDataLength != len(summary.BodyData) {
		t.Errorf("摘要里的密文不对: %+v", summary)
	}
	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("序列化摘要失败: %v", err)
	}
	text := string(encoded)
	for _, secret := range []string{
		"SENTINEL-FORM-DEF-ID", "SENTINEL-FIELD", "SENTINEL-LABEL", "SENTINEL-REASON",
		"Authorization", "fake-token", "X-Encrypt-AES-Key", "X-Sign",
	} {
		if strings.Contains(text, secret) {
			t.Errorf("摘要里漏了 %s：%s", secret, text)
		}
	}

	// 请求本身的字段全都不导出：直接序列化它只会得到空对象，
	// 谁也不能把认证、密钥、请求头顺手打印出去。
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("序列化请求失败: %v", err)
	}
	if string(raw) != "{}" {
		t.Errorf("请求序列化出来不是空对象：%s", raw)
	}
}

// reapplyResultJSON 把一份虚构表单定义包成真机核对到的响应形状。
func reapplyResultJSON(t *testing.T, result any) string {
	t.Helper()
	encoded, err := json.Marshal(map[string]any{
		"code":      0,
		"result":    result,
		"success":   true,
		"message":   "操作成功",
		"timestamp": int64(1),
	})
	if err != nil {
		t.Fatalf("序列化响应失败: %v", err)
	}
	return string(encoded)
}

// reapplyFetchServer 起一个本地 mock：记下每个请求的路径与解密后的明文，
// 按 handler 决定怎么回。
type reapplyFetchServer struct {
	paths   []string
	plains  []map[string]any
	handler func(writer http.ResponseWriter)
}

func (s *reapplyFetchServer) start(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		s.paths = append(s.paths, request.URL.Path)
		var envelope map[string]string
		if err := json.NewDecoder(request.Body).Decode(&envelope); err != nil {
			t.Errorf("请求体不是 JSON: %v", err)
		}
		plain, err := decryptBody(envelope["bodyData"], reapplyTestKey)
		if err != nil {
			t.Errorf("解密请求体失败: %v", err)
		}
		s.plains = append(s.plains, plain)
		s.handler(writer)
	}))
	t.Cleanup(server.Close)
	return server
}

// reapplyFetchClient 造一个指向本地 mock 的客户端，会话密钥固定。
func reapplyFetchClient(t *testing.T, base string) *AttendanceClient {
	t.Helper()
	original := newAESKey
	newAESKey = func() (string, error) { return reapplyTestKey, nil }
	t.Cleanup(func() { newAESKey = original })
	client := NewAttendanceClient("", "fake-token", time.Second)
	client.base = base
	return client
}

// TestFetchReapplyFormModelReadsOnce 显式读取时恰好一次 getForm：
// 请求体只有 code，不带事由、日期、场次或任何个人数据；响应能被现有解析代码接受。
func TestFetchReapplyFormModelReadsOnce(t *testing.T) {
	form := reapplyFormModelFixture()
	mock := &reapplyFetchServer{}
	mock.handler = func(writer http.ResponseWriter) {
		body, err := encryptBody(json.RawMessage(reapplyResultJSON(t, form)), reapplyTestKey)
		if err != nil {
			t.Errorf("加密响应失败: %v", err)
		}
		writer.Header().Set("Content-Type", "application/json")
		writer.Write([]byte(body))
	}
	server := mock.start(t)

	model, err := reapplyFetchClient(t, server.URL).FetchReapplyFormModel(t.Context(), ReapplyReadReferer())
	if err != nil {
		t.Fatalf("读取表单定义失败: %v", err)
	}
	if len(mock.paths) != 1 {
		t.Fatalf("请求数 = %d，应恰好 1 次", len(mock.paths))
	}
	if mock.paths[0] != ReapplyFormModelPath {
		t.Errorf("请求路径 = %s，应为 %s", mock.paths[0], ReapplyFormModelPath)
	}
	plain := mock.plains[0]
	if len(plain) != 1 || plain["code"] != ReapplyFormCode {
		t.Errorf("读取请求体只能有 code，实际 %#v", plain)
	}
	if model.FormDefID != "form_def_example:7" || model.FormID != "form_def_example" {
		t.Errorf("解析出的 id 不对: %+v", model)
	}
	if len(model.AssemblyList) != 2 || model.FormType != "PROC" {
		t.Errorf("解析出的组件不对: %+v", model)
	}
}

// TestFetchReapplyFormModelFailures 各种失败都只发一次请求、不重试、不跟随重定向，
// 也不去碰别的路径。
func TestFetchReapplyFormModelFailures(t *testing.T) {
	cases := []struct {
		name    string
		handler func(writer http.ResponseWriter)
	}{
		{"HTTP 500", func(writer http.ResponseWriter) {
			writer.WriteHeader(http.StatusInternalServerError)
		}},
		{"重定向", func(writer http.ResponseWriter) {
			writer.Header().Set("Location", "https://example.test/elsewhere")
			writer.WriteHeader(http.StatusFound)
		}},
		{"响应不是密文", func(writer http.ResponseWriter) {
			writer.Write([]byte("not-a-cipher-text"))
		}},
		{"success 为 false", func(writer http.ResponseWriter) {
			body, err := encryptBody(map[string]any{"success": false, "message": "示例失败"}, reapplyTestKey)
			if err != nil {
				t.Errorf("加密响应失败: %v", err)
			}
			writer.Write([]byte(body))
		}},
		{"没有 result", func(writer http.ResponseWriter) {
			body, err := encryptBody(map[string]any{"success": true, "message": "操作成功"}, reapplyTestKey)
			if err != nil {
				t.Errorf("加密响应失败: %v", err)
			}
			writer.Write([]byte(body))
		}},
		{"result 缺 formDefId", func(writer http.ResponseWriter) {
			body, err := encryptBody(json.RawMessage(reapplyResultJSON(t, map[string]any{
				"formId": "form_def_example", "assemblyList": []any{},
			})), reapplyTestKey)
			if err != nil {
				t.Errorf("加密响应失败: %v", err)
			}
			writer.Write([]byte(body))
		}},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			mock := &reapplyFetchServer{handler: item.handler}
			server := mock.start(t)
			if _, err := reapplyFetchClient(t, server.URL).FetchReapplyFormModel(t.Context(), ReapplyReadReferer()); err == nil {
				t.Fatal("这种情况应该报错，不能当成成功")
			}
			if len(mock.paths) != 1 {
				t.Fatalf("请求数 = %d，应恰好 1 次（不重试、不跟随重定向）", len(mock.paths))
			}
			if mock.paths[0] != ReapplyFormModelPath {
				t.Errorf("只该请求 getForm，实际 %s", mock.paths[0])
			}
		})
	}
}

// TestReapplyReadRefererHasNoPersonalData 读取用的 Referer 只有表单页与 code。
func TestReapplyReadRefererHasNoPersonalData(t *testing.T) {
	referer := ReapplyReadReferer()
	if !strings.Contains(referer, "code="+ReapplyFormCode) {
		t.Errorf("Referer 应带 code: %s", referer)
	}
	for _, word := range []string{"bukaTime", "reason", "token"} {
		if strings.Contains(referer, word) {
			t.Errorf("Referer 里不该有 %s: %s", word, referer)
		}
	}
}

// TestReapplyPathsAreNeverPosted 是一道硬保险：
// 补卡的三个路径字面量只允许出现在 protocol.go（声明处），
// 别的文件连常量名都不许提 —— 免得哪天有人在发请求的地方写了补卡路径。
func TestReapplyPathsAreNeverPosted(t *testing.T) {
	literals := []string{
		"/iwork-oa-platform/formModel/v2/getForm",
		"/iwork-oa-platform/formData/preview",
		"/iwork-oa-platform/formData/submit",
	}
	names := []string{"ReapplyFormModelPath", "ReapplyPreviewPath", "ReapplySubmitPath"}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("读目录失败: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		if name == "reapply.go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(".", name))
		if err != nil {
			t.Fatalf("读 %s 失败: %v", name, err)
		}
		content := string(data)
		for _, literal := range literals {
			if name == "protocol.go" {
				continue
			}
			if strings.Contains(content, literal) {
				t.Errorf("%s 里出现了补卡路径 %s：只允许在 protocol.go 里声明", name, literal)
			}
		}
		for _, symbol := range names {
			if name == "protocol.go" {
				continue
			}
			if strings.Contains(content, symbol) {
				t.Errorf("%s 里出现了 %s：补卡路径只允许在 reapply.go 里组装，不许发出去", name, symbol)
			}
		}
	}
}
