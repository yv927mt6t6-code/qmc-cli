package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ReapplyShift 是要补的那张卡属于哪个场次。
// 场次代码与服务端一致：1 = 上班卡，2 = 下班卡。
type ReapplyShift int

const (
	ReapplyOnDuty  ReapplyShift = ShiftOnDuty
	ReapplyOffDuty ReapplyShift = ShiftOffDuty
)

// Label 返回场次的中文说法。
func (s ReapplyShift) Label() string {
	switch s {
	case ReapplyOnDuty:
		return "上班卡"
	case ReapplyOffDuty:
		return "下班卡"
	default:
		return "未知场次"
	}
}

// ParseReapplyShift 解析用户给的场次写法。
// 接受中文（上班 / 下班）、英文（on / off）与服务端代码（1 / 2）。
func ParseReapplyShift(text string) (ReapplyShift, error) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "上班", "上班卡", "on", "onduty", "1":
		return ReapplyOnDuty, nil
	case "下班", "下班卡", "off", "offduty", "2":
		return ReapplyOffDuty, nil
	default:
		return 0, errors.New("场次只能是「上班」或「下班」")
	}
}

// ReapplyTarget 是一次补卡申请的目标：哪一天、哪个场次、补卡时间。
type ReapplyTarget struct {
	// Date 是补卡日期，格式 YYYY-MM-DD。
	Date string
	// Shift 是场次。
	Shift ReapplyShift
	// Time 是补卡时间，格式 HH:MM，即当天这个场次的正常时间。
	Time string
}

// ReapplyBukaTime 返回考勤 H5 跳转补卡表单时带的 bukaTime。
//
// H5 的算法是：把「日期 + 正常时间」拼成本地时间，用 Date 解析（不带时区，
// 按本地时区算），再转成 UTC 的 ISO8601（毫秒 + Z）。
// 例：2026-01-15 的上班卡正常时间 08:30，在 UTC+8 下得到 2026-01-15T00:30:00.000Z。
func ReapplyBukaTime(target ReapplyTarget, loc *time.Location) (string, error) {
	if loc == nil {
		loc = time.Local
	}
	date, err := time.ParseInLocation("2006-01-02", target.Date, loc)
	if err != nil {
		return "", errors.New("日期格式应为 YYYY-MM-DD（例如 2026-01-15）")
	}
	hour, minute, err := parseHourMinute(target.Time)
	if err != nil {
		return "", err
	}
	local := time.Date(date.Year(), date.Month(), date.Day(), hour, minute, 0, 0, loc)
	return local.UTC().Format("2006-01-02T15:04:05.000Z"), nil
}

// parseHourMinute 解析「时:分」。
func parseHourMinute(text string) (int, int, error) {
	parts := strings.Split(strings.TrimSpace(text), ":")
	if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 2 {
		return 0, 0, errors.New("时间格式应为 HH:MM（例如 08:30）")
	}
	hour, hourErr := strconv.Atoi(parts[0])
	minute, minuteErr := strconv.Atoi(parts[1])
	if hourErr != nil || hour < 0 || hour > 23 {
		return 0, 0, errors.New("时间格式应为 HH:MM（例如 08:30）")
	}
	if minuteErr != nil || minute < 0 || minute > 59 {
		return 0, 0, errors.New("时间格式应为 HH:MM（例如 08:30）")
	}
	return hour, minute, nil
}

// ReapplyPageURL 返回补卡表单页的完整地址（含 bukaTime）。
func ReapplyPageURL(bukaTime string) string {
	return fmt.Sprintf("%s?code=%s&bukaTime=%s", ReapplyFormPage, ReapplyFormCode, url.QueryEscape(bukaTime))
}

// ReapplyFormModel 是 formModel/v2/getForm 的 result。
//
// 表单定义是服务端按 code 下发的，客户端没有固定的一份；
// 可以用 `qmc att request --fetch-form` 只读拉一次，也可以把补卡表单页 localStorage 的
// oaData 导出成 JSON，用 `qmc att request --form-model <文件>` 交给本程序。
type ReapplyFormModel struct {
	FormDefID    string            `json:"formDefId"`
	FormID       string            `json:"formId"`
	FormType     string            `json:"formType"`
	Name         string            `json:"name"`
	AssemblyList []ReapplyFormNode `json:"assemblyList"`
}

// FormDefVersion 返回 formDefId 里冒号后面的版本号，没有就返回空串。
//
// 真机核对到 formDefId 带版本后缀（形如 `<id>:<版本>`），formId 不带。
func (m ReapplyFormModel) FormDefVersion() string {
	index := strings.LastIndex(m.FormDefID, ":")
	if index < 0 || index == len(m.FormDefID)-1 {
		return ""
	}
	return m.FormDefID[index+1:]
}

// ReapplyFormNode 是表单里的一个组件。
type ReapplyFormNode struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	TableName string `json:"tableName"`
	// ColName 是组件自己的列名。表单定义里它可能是 null，
	// 用指针才能分清「没有这一项」和「空字符串」。
	ColName *string           `json:"colName"`
	Value   json.RawMessage   `json:"value"`
	Props   ReapplyFormProps  `json:"props"`
	Slots   []ReapplyFormNode `json:"slots"`
}

// ReapplyFormProps 是组件的属性。
type ReapplyFormProps struct {
	Label   string `json:"label"`
	ColName string `json:"colName"`
	Radio   string `json:"radio"`
	Unit    string `json:"unit"`
	Default string `json:"defaultval"`
	// Required 表示这个组件必填。
	Required bool `json:"required"`
	// MaxLength 是文本组件允许的最大字符数；0 表示没给上限。
	MaxLength int             `json:"maxLength"`
	Options   []ReapplyOption `json:"options"`
	Store     json.RawMessage `json:"storeval"`
}

// ReapplyOption 是下拉选项。
type ReapplyOption struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Text  string `json:"text"`
}

// ParseReapplyFormModel 解析本地导出的表单定义。
func ParseReapplyFormModel(data []byte) (ReapplyFormModel, error) {
	var model ReapplyFormModel
	if err := json.Unmarshal(data, &model); err != nil {
		return ReapplyFormModel{}, errors.New("表单定义不是合法 JSON 或字段类型不符")
	}
	if model.FormDefID == "" {
		return ReapplyFormModel{}, fmt.Errorf("表单定义里没有 formDefId")
	}
	if len(model.AssemblyList) == 0 {
		return ReapplyFormModel{}, fmt.Errorf("表单定义里没有 assemblyList（组件列表）")
	}
	if model.FormID == "" {
		return ReapplyFormModel{}, fmt.Errorf("表单定义里没有 formId")
	}
	return model, nil
}

// ReapplyField 是提交体 formData 数组里的一项。
// 字段名与顺序跟 OA 前端一致：column、componentType、fieldId、label、
// tableName（子表才有）、format（日期类才有）、fieldData。
//
// column 只在表单定义里给了列名时才出现：定义里 colName 是 null 时不编一个出来。
type ReapplyField struct {
	Column        string         `json:"column,omitempty"`
	ComponentType string         `json:"componentType"`
	FieldID       string         `json:"fieldId"`
	Label         string         `json:"label"`
	TableName     string         `json:"tableName,omitempty"`
	Format        string         `json:"format,omitempty"`
	FieldData     map[string]any `json:"fieldData"`
}

// ReapplyPreviewPayload 是 formData/preview 的请求体。
// value 就是待提交的字段数组：预览与提交用的是同一份字段。
type ReapplyPreviewPayload struct {
	FormDefID string         `json:"formDefId"`
	Value     []ReapplyField `json:"value"`
}

// ReapplyProcessData 是提交体里的流程信息。
// processCode 与 nodeDtos 来自 formData/preview 的返回。
type ReapplyProcessData struct {
	ProcessCode string           `json:"processCode"`
	FormID      string           `json:"formId"`
	NodeDtos    []map[string]any `json:"nodeDtos"`
}

// ReapplySubmitPayload 是 formData/submit 的请求体。
type ReapplySubmitPayload struct {
	FormDefID   string             `json:"formDefId"`
	FormData    []ReapplyField     `json:"formData"`
	ProcessData ReapplyProcessData `json:"processData"`
}

// ReapplyBuild 是一次字段生成的结果。
type ReapplyBuild struct {
	// Fields 是要放进 value / formData 的字段。
	Fields []ReapplyField
	// SkippedTypes 是没能生成字段的可选组件类型（去重、升序）：
	// 这些组件该怎么填没有可靠资料，程序不猜，直接跳过。
	SkippedTypes []string
	// ColumnsOmitted 是省掉 column 键的字段数：
	// 表单定义里 colName 是 null，程序不编一个列名出来。
	ColumnsOmitted int
}

// reapplySupportedTypes 是已核实能填的组件类型：日期填时间，文本填事由或默认值。
// 没在表里的类型一律不填：必填就报错，可选就跳过并记进 SkippedTypes。
var reapplySupportedTypes = map[string]bool{"date": true, "textarea": true}

// BuildReapplyFields 按表单定义生成要提交的字段列表。
//
// 规则只覆盖真机核对过的形状：
//   - 第一个 date 组件填补卡时间（毫秒时间戳），format 取组件的 radio；
//   - 标题里带「原因 / 事由 / 理由 / 说明」的 textarea 组件填补卡事由；
//   - 必填组件没内容、文本超过 maxLength 都直接报错；
//   - 没核实过的组件类型不猜：必填报错，可选跳过。
func BuildReapplyFields(model ReapplyFormModel, target ReapplyTarget, reason string) (ReapplyBuild, error) {
	millis, err := reapplyTimestamp(target)
	if err != nil {
		return ReapplyBuild{}, err
	}
	build := ReapplyBuild{}
	dateFilled := false
	skipped := map[string]bool{}
	for _, node := range model.AssemblyList {
		if !reapplySupportedTypes[node.Type] {
			kind := node.Type
			if kind != "linkman" && kind != "select" {
				kind = "unknown"
			}
			if node.Props.Required {
				return ReapplyBuild{}, fmt.Errorf(
					"表单里有未支持的必填组件（type=%s），没有可靠资料说明该填什么", kind)
			}
			skipped[kind] = true
			continue
		}
		column := nodeColumn(node)
		if column == "" {
			build.ColumnsOmitted++
		}
		field := ReapplyField{
			Column:        column,
			ComponentType: node.Type,
			FieldID:       node.ID,
			Label:         node.Props.Label,
			FieldData:     map[string]any{},
		}
		var value any
		switch node.Type {
		case "date":
			field.Format = node.Props.Radio
			if !dateFilled {
				value = millis
				dateFilled = true
			} else {
				value = node.Props.Default
			}
		case "textarea":
			text := node.Props.Default
			if isReasonLabel(node.Props.Label) {
				text = reason
			}
			if err := checkReapplyText(node.Props, text); err != nil {
				return ReapplyBuild{}, err
			}
			value = text
		}
		if node.Props.Required && isBlankReapplyValue(value) {
			return ReapplyBuild{}, requiredFieldError(node)
		}
		field.FieldData["value"] = value
		build.Fields = append(build.Fields, field)
	}
	if len(build.Fields) == 0 {
		return ReapplyBuild{}, fmt.Errorf("表单定义里没有可提交的组件")
	}
	for name := range skipped {
		build.SkippedTypes = append(build.SkippedTypes, name)
	}
	sort.Strings(build.SkippedTypes)
	return build, nil
}

// nodeColumn 取组件的列名：先看 props.colName，再看组件自己的 colName。
// 两处都没有（真机核对到的是 null）就返回空串，调用方据此省掉 column 键。
func nodeColumn(node ReapplyFormNode) string {
	if node.Props.ColName != "" {
		return node.Props.ColName
	}
	if node.ColName != nil {
		return *node.ColName
	}
	return ""
}

// checkReapplyText 校验文本组件的长度上限。
func checkReapplyText(props ReapplyFormProps, text string) error {
	if props.MaxLength > 0 && utf8.RuneCountInString(text) > props.MaxLength {
		return fmt.Errorf("填进表单的文本超过允许长度（最多 %d 个字符）", props.MaxLength)
	}
	return nil
}

// isBlankReapplyValue 判断一个字段值算不算「没填」。
func isBlankReapplyValue(value any) bool {
	if value == nil {
		return true
	}
	text, ok := value.(string)
	if !ok {
		return false
	}
	return strings.TrimSpace(text) == ""
}

// requiredFieldError 说明哪个必填组件没填。
// 报错里不带组件 id 与标题：那些是表单内容，不该出现在输出里。
func requiredFieldError(node ReapplyFormNode) error {
	switch node.Type {
	case "date":
		return fmt.Errorf("表单里有一个必填的日期组件没有可填的时间")
	case "textarea":
		if isReasonLabel(node.Props.Label) {
			return fmt.Errorf("事由字段是必填项：请用 --reason 填上")
		}
		return fmt.Errorf("表单里有一个必填的文本组件没有内容，没有可靠资料说明该填什么")
	}
	return fmt.Errorf("表单里有未支持的必填组件（type=%s）", node.Type)
}

// reapplyTimestamp 算出补卡时间的毫秒时间戳（按本地时区）。
func reapplyTimestamp(target ReapplyTarget) (int64, error) {
	date, err := time.ParseInLocation("2006-01-02", target.Date, time.Local)
	if err != nil {
		return 0, errors.New("日期格式应为 YYYY-MM-DD（例如 2026-01-15）")
	}
	hour, minute, err := parseHourMinute(target.Time)
	if err != nil {
		return 0, err
	}
	return time.Date(date.Year(), date.Month(), date.Day(), hour, minute, 0, 0, time.Local).UnixMilli(), nil
}

// isReasonLabel 判断组件标题是不是补卡事由。
func isReasonLabel(label string) bool {
	for _, keyword := range []string{"原因", "事由", "理由", "说明", "remark", "reason"} {
		if strings.Contains(strings.ToLower(label), keyword) {
			return true
		}
	}
	return false
}

// ReapplyReadReferer 是读取表单定义时用的 Referer：只有表单页地址与 code，
// 不带日期、场次、事由或任何个人数据。
func ReapplyReadReferer() string {
	return fmt.Sprintf("%s?code=%s", ReapplyFormPage, ReapplyFormCode)
}

// FetchReapplyFormModel 只读获取补卡表单定义：恰好一次 POST，不重试、不跟随重定向。
//
// 请求体只有 {"code":"bukashenqing"}，不带补卡理由、日期、场次或任何个人数据。
// 响应沿用同一套加密方案，用本次请求的会话密钥解开后交给 ParseReapplyFormModel 校验。
func (c *AttendanceClient) FetchReapplyFormModel(ctx context.Context, referer string) (ReapplyFormModel, error) {
	aesKey, body, headers, err := c.encryptedRequest(map[string]any{"code": ReapplyFormCode}, referer)
	if err != nil {
		return ReapplyFormModel{}, err
	}
	base := c.base
	if base == "" {
		base = OAAPIBase
	}
	status, _, data, err := c.http.DoNoRedirect(ctx,
		http.MethodPost, base+ReapplyFormModelPath, headers, nil, body)
	if err != nil {
		return ReapplyFormModel{}, fmt.Errorf("读取补卡表单定义失败：%w", err)
	}
	if status != http.StatusOK {
		return ReapplyFormModel{}, newAPIError(fmt.Sprintf("读取补卡表单定义失败：HTTP %d", status))
	}
	result, err := decryptBody(strings.Trim(strings.TrimSpace(string(data)), `"`), aesKey)
	if err != nil {
		return ReapplyFormModel{}, newAPIError("读取补卡表单定义失败：响应解析失败")
	}
	if result["success"] != true {
		return ReapplyFormModel{}, newAPIError("读取补卡表单定义失败：接口未确认成功")
	}
	form, ok := result["result"].(map[string]any)
	if !ok {
		return ReapplyFormModel{}, newAPIError("读取补卡表单定义失败：响应里没有 result 对象")
	}
	encoded, err := json.Marshal(form)
	if err != nil {
		return ReapplyFormModel{}, newAPIError("读取补卡表单定义失败：result 不是可序列化的对象")
	}
	return ParseReapplyFormModel(encoded)
}

// ReapplyRequest 是组装好但没有发出去的补卡请求。
//
// 字段全都不导出：里面装着认证与加密后的会话密钥，导出就可能被顺手打印或序列化出去。
// 要给人看的东西用 Summary()，要拿密文用 Summary().BodyData。
type ReapplyRequest struct {
	method  string
	path    string
	url     string
	headers map[string]string
	body    string
	aesKey  string
}

// ReapplyRequestSummary 是可以安全展示的请求摘要：
// 只有方法、路径、密文与长度，没有明文、表单内容、密钥、认证与可复用请求头。
type ReapplyRequestSummary struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	// BodyData 是加密后的请求体（密文）。没有会话密钥，它解不开、也发不出去。
	BodyData string `json:"bodyData"`
	// BodyDataLength 是密文长度。
	BodyDataLength int  `json:"bodyDataLength"`
	Sent           bool `json:"sent"`
}

// ReapplyPreviewNode 是 formData/preview 返回的一个审批/抄送节点的脱敏摘要。
//
// 只保留角色名、节点类型、人数与字段形状：
// 人的姓名、手机号、编号一概不取，形状也只有键名。
type ReapplyPreviewNode struct {
	// Role 是节点名称（例如「发起人」「审批人」）。
	Role string `json:"role"`
	// Type 是节点类型（例如 START、APPROVER）。
	Type string `json:"type"`
	// Kind 是角色类别：initiator（发起）、approval（审批）、cc（抄送）、unknown（分不清）。
	Kind string `json:"kind"`
	// OperatorCount 是 operatorList 里的条数。
	OperatorCount int `json:"operatorCount"`
	// ApproverCount 是候选人（allApprovers）的条数。
	ApproverCount int `json:"approverCount"`
	// RuleApprovalCount 是规则里点名的审批人条数。
	RuleApprovalCount int `json:"ruleApprovalCount"`
	// SelectUserCount 是 selectUsers 里的条数（真机核对到的是 null，即 0）。
	SelectUserCount int `json:"selectUserCount"`
	// UserFields 是人员对象的键名（形状，不含取值）。
	UserFields []string `json:"-"`
	// Fields 是节点自身的键名（形状，不含取值）。
	Fields []string `json:"-"`
}

// ReapplyPreviewSummary 是 formData/preview 返回的脱敏摘要。
type ReapplyPreviewSummary struct {
	// ProcessCode 是流程编码。
	ProcessCode string `json:"-"`
	// FormID 是 preview 返回的表单标识。
	FormID string `json:"-"`
	// Nodes 是审批与抄送节点的摘要。
	Nodes []ReapplyPreviewNode `json:"nodes"`
	// ErrorCount 是服务端给的校验错误条数。
	ErrorCount int `json:"errorCount"`
	// Errors 是校验错误原文（数字串已打码）。原文可能带人名，展示时只报条数。
	Errors []string `json:"-"`
	// RawNodes 是原始节点，只用于本地组装提交体，不进输出。
	RawNodes []map[string]any `json:"-"`
}

var ErrReapplyPreviewUnknown = errors.New("预览补卡申请失败：无法确认服务端结果")

// FetchReapplyPreview 发一次 formData/preview：提交前的校验与审批流程预览。
//
// 它不产生补卡申请记录。恰好一次请求，不重试、不跟随重定向。
// 返回的是脱敏摘要：流程编码、节点角色与人数、校验错误条数。
func (c *AttendanceClient) FetchReapplyPreview(ctx context.Context, formDefID string, fields []ReapplyField, referer string) (ReapplyPreviewSummary, error) {
	payload := map[string]any{"formDefId": formDefID, "value": fields}
	aesKey, body, headers, err := c.encryptedRequest(payload, referer)
	if err != nil {
		return ReapplyPreviewSummary{}, err
	}
	base := c.base
	if base == "" {
		base = OAAPIBase
	}
	status, _, data, err := c.http.DoNoRedirect(ctx,
		http.MethodPost, base+ReapplyPreviewPath, headers, nil, body)
	if err != nil {
		return ReapplyPreviewSummary{}, fmt.Errorf("%w：%w", ErrReapplyPreviewUnknown, err)
	}
	if status != http.StatusOK {
		return ReapplyPreviewSummary{}, ErrReapplyPreviewUnknown
	}
	result, err := decryptBody(strings.Trim(strings.TrimSpace(string(data)), `"`), aesKey)
	if err != nil {
		return ReapplyPreviewSummary{}, ErrReapplyPreviewUnknown
	}
	if result["success"] == false {
		return ReapplyPreviewSummary{}, newAPIError("预览补卡申请失败：接口未确认成功")
	}
	inner, ok := result["result"].(map[string]any)
	if !ok || result["success"] != true {
		return ReapplyPreviewSummary{}, ErrReapplyPreviewUnknown
	}
	summary := ParseReapplyPreview(result)
	items, _ := inner["nodeDtos"].([]any)
	if len(summary.RawNodes) != len(items) {
		return ReapplyPreviewSummary{}, ErrReapplyPreviewUnknown
	}
	return summary, nil
}

// ParseReapplyPreview 解析 preview 的解密结果，给出脱敏摘要。
//
// 真机核对到的形状：信封是 {code, message, result, success, timestamp}，
// result 里是 {formId, nodeDtos, processCode}；
// 每个节点有 nodeName、nodeType、operatorList、properties、selectUsers 等。
// 形状没核实的地方不猜：分不清角色就标 unknown。
func ParseReapplyPreview(envelope map[string]any) ReapplyPreviewSummary {
	summary := ReapplyPreviewSummary{Nodes: []ReapplyPreviewNode{}}
	result := envelope
	if inner, ok := envelope["result"].(map[string]any); ok {
		result = inner
	}
	summary.ProcessCode = reapplyString(result, "processCode")
	summary.FormID = reapplyString(result, "formId")
	nodes := reapplyNodeList(result)
	summary.RawNodes = nodes
	for _, node := range nodes {
		summary.Nodes = append(summary.Nodes, reapplyNodeSummary(node))
	}
	summary.Errors = reapplyErrors(result)
	summary.ErrorCount = len(summary.Errors)
	return summary
}

// ApprovalReady 报告审批流程是否就绪：取到了流程编码与节点才算。
//
// 注意这只是「取到了」，不代表人员信息被核实过。
func (s ReapplyPreviewSummary) ApprovalReady() bool {
	return s.ProcessCode != "" && s.ErrorCount == 0 && s.HasKind("approval") && !s.HasKind("unknown")
}

// HasKind 报告有没有某一类角色的节点（initiator / approval / cc / unknown）。
func (s ReapplyPreviewSummary) HasKind(kind string) bool {
	for _, node := range s.Nodes {
		if node.Kind == kind {
			return true
		}
	}
	return false
}

// reapplyString 从一层映射里取字符串值。
func reapplyString(source map[string]any, key string) string {
	if value, ok := source[key].(string); ok {
		return value
	}
	return ""
}

// reapplyNodeList 找节点数组：先看顶层，再看 processData 里的一层。
func reapplyNodeList(result map[string]any) []map[string]any {
	candidates := []map[string]any{result}
	if data, ok := result["processData"].(map[string]any); ok {
		candidates = append(candidates, data)
	}
	for _, source := range candidates {
		items, ok := source["nodeDtos"].([]any)
		if !ok {
			continue
		}
		nodes := make([]map[string]any, 0, len(items))
		for _, item := range items {
			if node, ok := item.(map[string]any); ok {
				nodes = append(nodes, node)
			}
		}
		return nodes
	}
	return nil
}

// reapplyNodeSummary 把一个节点压成脱敏摘要。
func reapplyNodeSummary(node map[string]any) ReapplyPreviewNode {
	summary := ReapplyPreviewNode{
		Role: reapplyNodeRole(node),
		Type: reapplyString(node, "nodeType"),
		Kind: reapplyNodeKind(node),
	}
	if summary.Kind == "unknown" {
		summary.Type = "UNKNOWN"
	}
	summary.Fields = sortedKeys(node)
	if items, ok := node["operatorList"].([]any); ok {
		summary.OperatorCount = len(items)
	}
	if items, ok := node["selectUsers"].([]any); ok {
		summary.SelectUserCount = len(items)
		summary.UserFields = unionKeys(items)
	}
	properties, _ := node["properties"].(map[string]any)
	if properties != nil {
		if items, ok := properties["allApprovers"].([]any); ok {
			summary.ApproverCount = len(items)
			if len(summary.UserFields) == 0 {
				summary.UserFields = unionKeys(items)
			}
		}
		if rules, ok := properties["actionerRules"].([]any); ok {
			for _, rule := range rules {
				ruleMap, ok := rule.(map[string]any)
				if !ok {
					continue
				}
				if approvals, ok := ruleMap["approvals"].([]any); ok {
					summary.RuleApprovalCount += len(approvals)
				}
			}
		}
	}
	return summary
}

func reapplyNodeKind(node map[string]any) string {
	switch node["nodeType"] {
	case "START":
		return "initiator"
	case "APPROVER":
		return "approval"
	case "CC", "NOTIFIER":
		return "cc"
	default:
		return "unknown"
	}
}

func reapplyNodeRole(node map[string]any) string {
	switch reapplyNodeKind(node) {
	case "initiator":
		return "发起人"
	case "approval":
		return "审批人"
	case "cc":
		return "抄送人"
	default:
		return "未知节点"
	}
}

// reapplyErrors 收集校验错误：只取文本，不取任何人员字段。
func reapplyErrors(result map[string]any) []string {
	messages := []string{}
	for _, key := range []string{"errors", "errorList", "errorMessages", "errorMsg", "fieldErrors"} {
		switch value := result[key].(type) {
		case []any:
			for _, item := range value {
				if text, ok := item.(string); ok && text != "" {
					messages = append(messages, redactPreviewText(text))
				}
			}
		case string:
			if value != "" {
				messages = append(messages, redactPreviewText(value))
			}
		}
	}
	return messages
}

// unionKeys 收集一组对象的键名并集（形状，不含取值）。
func unionKeys(items []any) []string {
	seen := map[string]bool{}
	for _, item := range items {
		object, ok := item.(map[string]any)
		if !ok {
			continue
		}
		for key := range object {
			seen[key] = true
		}
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// redactPreviewText 把数字串（手机号、长编号）打码，人名这类没法可靠识别，只能靠不展示原文。
func redactPreviewText(text string) string {
	var out strings.Builder
	runes := []rune(text)
	for index := 0; index < len(runes); {
		char := runes[index]
		if char < '0' || char > '9' {
			out.WriteRune(char)
			index++
			continue
		}
		end := index
		for end < len(runes) && runes[end] >= '0' && runes[end] <= '9' {
			end++
		}
		if end-index >= 4 {
			out.WriteString("***")
		} else {
			out.WriteString(string(runes[index:end]))
		}
		index = end
	}
	return out.String()
}

// sortedKeys 返回映射的键名（升序）。
func sortedKeys(source map[string]any) []string {
	keys := make([]string, 0, len(source))
	for key := range source {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Summary 返回可以安全展示的请求摘要。
func (r ReapplyRequest) Summary() ReapplyRequestSummary {
	summary := ReapplyRequestSummary{Method: r.method, Path: r.path}
	var envelope map[string]string
	if err := json.Unmarshal([]byte(r.body), &envelope); err == nil {
		summary.BodyData = envelope["bodyData"]
		summary.BodyDataLength = len(summary.BodyData)
	}
	return summary
}

// PrepareReapplyRequest 组装一次补卡请求：加密 + 签名，但**不发送**。
func (c *AttendanceClient) PrepareReapplyRequest(path string, payload any, referer string) (ReapplyRequest, error) {
	aesKey, body, headers, err := c.encryptedRequest(payload, referer)
	if err != nil {
		return ReapplyRequest{}, err
	}
	base := c.base
	if base == "" {
		base = OAAPIBase
	}
	return ReapplyRequest{
		method:  "POST",
		path:    path,
		url:     base + path,
		headers: headers,
		body:    body,
		aesKey:  aesKey,
	}, nil
}

func (client *AttendanceClient) SubmitMonthlyReapply(ctx context.Context, month string, application MonthlyApplication) MonthlyResult {
	date, err := time.Parse(time.DateOnly, application.target.Date)
	if err != nil || date.Format("2006-01") != month || application.payload.FormDefID == "" ||
		application.payload.ProcessData.FormID != application.payload.FormDefID ||
		application.payload.ProcessData.ProcessCode == "" || len(application.payload.ProcessData.NodeDtos) == 0 ||
		len(application.payload.FormData) != 2 || strings.TrimSpace(client.token) == "" {
		return MonthlyRejected
	}
	stamp, err := ReapplyBukaTime(application.target, time.Local)
	if err != nil {
		return MonthlyRejected
	}
	request, err := client.PrepareReapplyRequest(ReapplySubmitPath, application.payload, ReapplyPageURL(stamp))
	if err != nil {
		return MonthlyRejected
	}
	status, _, raw, err := client.http.DoNoRedirect(ctx, http.MethodPost, request.url, request.headers, nil, request.body)
	if err != nil || status != http.StatusOK {
		return MonthlyUnconfirmed
	}
	result, err := decryptBody(strings.Trim(strings.TrimSpace(string(raw)), `"`), request.aesKey)
	if err != nil {
		return MonthlyUnconfirmed
	}
	switch result["success"] {
	case true:
		return MonthlyAccepted
	case false:
		return MonthlyRejected
	}
	return MonthlyUnconfirmed
}
