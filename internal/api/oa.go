package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// OAListKind 是 OA 单据列表的四种口径。
//
// 这四个值就是服务端 queryType 的取值，不能自造：
// 待我审批（penDing）走 taskNeedToExecute，其余三种走 procInstList。
type OAListKind string

const (
	// OAListPending 是待我审批。
	OAListPending OAListKind = "penDing"
	// OAListCreatedByMe 是我发起的。
	OAListCreatedByMe OAListKind = "createOfMine"
	// OAListApproved 是已审批。
	OAListApproved OAListKind = "alreadyExecute"
	// OAListNotified 是我收到的。
	OAListNotified OAListKind = "noticeMe"
)

// Label 返回口径的中文说法。
func (k OAListKind) Label() string {
	switch k {
	case OAListPending:
		return "待我审批"
	case OAListCreatedByMe:
		return "我发起的"
	case OAListApproved:
		return "已审批"
	case OAListNotified:
		return "我收到的"
	default:
		return "未知口径"
	}
}

// ParseOAListKind 解析用户给的列表口径。
// 接受服务端原值、中文说法与常见英文别名。
func ParseOAListKind(text string) (OAListKind, bool) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "pending", "待我审批", "待审批":
		return OAListPending, true
	case "mine", "created", "createofmine", "我发起的", "我发起":
		return OAListCreatedByMe, true
	case "approved", "alreadyexecute", "已审批", "已处理":
		return OAListApproved, true
	case "notice", "noticeme", "我收到的", "我收到":
		return OAListNotified, true
	}
	return "", false
}

// OA 分页的上限：页码太多、服务端也会拖垮，所以两头都卡住。
const (
	OAMaxPage     = 100
	OAMaxPageSize = 50
	// OADefaultPageSize 与前端一致（前端固定用 30）。
	OADefaultPageSize = 30
	// OAMaxTitleLength 是标题筛选的长度上限。
	OAMaxTitleLength = 100
)

func ValidOAIdentifier(value string) bool {
	if len(value) == 0 || len(value) > 64 || strings.Trim(value, "0") == "" ||
		strings.EqualFold(value, "null") || strings.EqualFold(value, "undefined") {
		return false
	}
	for index, char := range value {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' {
			continue
		}
		if index == 0 || char != '-' && char != '_' {
			return false
		}
	}
	return true
}

func ValidOATitle(title string) bool {
	return utf8.ValidString(title) && utf8.RuneCountInString(title) <= OAMaxTitleLength &&
		!strings.HasPrefix(strings.TrimSpace(title), "-") && (title == "" || strings.TrimSpace(title) != "") &&
		strings.IndexFunc(title, func(char rune) bool { return !unicode.IsPrint(char) }) == -1
}

// OAClient 是 OA 平台（iwork-oa-platform）的只读客户端。
//
// 与考勤客户端的区别只有两处：token 换成了 OA 子应用那枚，
// Referer 换成了 OA H5 的入口页。网关与加密方式完全一样。
type OAClient struct {
	token   string
	http    *HTTPClient
	referer string
	// base 是 API 根地址；空时用 OAAPIBase，测试里指到本地服务。
	base string
}

// NewOAClient 造一个 OA 客户端。token 可以带不带 "Bearer " 前缀。
func NewOAClient(referer, token string, timeout time.Duration) *OAClient {
	normalized := token
	if token != "" && !strings.HasPrefix(strings.ToLower(token), "bearer ") {
		normalized = "Bearer " + token
	}
	return &OAClient{token: normalized, http: NewHTTPClient(timeout), referer: referer}
}

// oaReadOnlyPaths 是这个客户端允许调用的接口全集。
//
// 白名单是硬约束：提交、审批、撤回、标已读、附件下载这些写接口
// 一个都不在里面，客户端连拼都不拼。
var oaReadOnlyPaths = map[string]bool{
	OAPlatformCountPath:         true,
	OAPlatformTaskListPath:      true,
	OAPlatformProcInstListPath:  true,
	OAPlatformFormDataPath:      true,
	OAPlatformActionRecordsPath: true,
}

// post 调一个 OA 只读接口，失败时返回业务错误。
func (c *OAClient) post(ctx context.Context, path string, payload map[string]any) (map[string]any, error) {
	if !oaReadOnlyPaths[path] {
		return nil, fmt.Errorf("接口不在只读白名单里，已拒绝")
	}
	referer := c.referer
	if referer == "" {
		referer = OAReferer
	}
	return c.send(ctx, path, payload, referer, c.token)
}

func (client *OAClient) send(ctx context.Context, path string, payload map[string]any, referer, token string) (map[string]any, error) {
	return queryEnvelope(ctx, client.http, client.base, path, payload, referer, token, true)
}

var ErrOAResponse = errors.New("OA 响应格式错误或数据不完整")

type OAError struct{ code int }

func (failure *OAError) Error() string {
	switch failure.code {
	case 401, 403:
		return fmt.Sprintf("OA 授权失败或没有查询权限（%d）", failure.code)
	case 429:
		return "OA 查询过于频繁（429），请稍后再试"
	case 400, 404, 500, 502, 503, 504:
		return fmt.Sprintf("OA 请求失败（%d）", failure.code)
	default:
		return "OA 请求失败，服务端未确认成功"
	}
}

func oaEnvelopeError(envelope map[string]any) error {
	flag, hasFlag := envelope["success"]
	success, validFlag := flag.(bool)
	rawCode, hasCode := envelope["code"]
	if !hasCode && !hasFlag || hasFlag && !validFlag {
		return ErrOAResponse
	}
	if hasCode {
		if text, ok := rawCode.(string); ok {
			rawCode = json.Number(text)
		}
		code, ok := oaNonNegativeInt(rawCode)
		if !ok {
			return ErrOAResponse
		}
		if code != 0 && code != http.StatusOK {
			return &OAError{code: code}
		}
	}
	if hasFlag && !success {
		return &OAError{}
	}
	return nil
}

func oaObject(envelope map[string]any) (map[string]any, error) {
	if err := oaEnvelopeError(envelope); err != nil {
		return nil, err
	}
	result, ok := envelope["result"].(map[string]any)
	if !ok || len(result) == 0 {
		return nil, ErrOAResponse
	}
	return result, nil
}

// PendingCount 查「待我审批」的数量。
func (c *OAClient) PendingCount(ctx context.Context) (int, error) {
	envelope, err := c.post(ctx, OAPlatformCountPath, map[string]any{})
	if err != nil {
		return 0, err
	}
	return ParseOACount(envelope)
}

// ListTasks 查某一类单据列表。
//
// page 从 1 开始，size 是每页条数；两者都有上限，超了直接报错。
func (c *OAClient) ListTasks(ctx context.Context, kind OAListKind, page, size int, title string) ([]OATaskRecord, error) {
	if page < 1 || page > OAMaxPage {
		return nil, fmt.Errorf("页码应在 1-%d 之间", OAMaxPage)
	}
	if size < 1 || size > OAMaxPageSize {
		return nil, fmt.Errorf("每页条数应在 1-%d 之间", OAMaxPageSize)
	}
	if !ValidOATitle(title) {
		return nil, fmt.Errorf("标题筛选需为单行，最多 %d 个字", OAMaxTitleLength)
	}
	var path string
	switch kind {
	case OAListPending:
		path = OAPlatformTaskListPath
	case OAListCreatedByMe, OAListApproved, OAListNotified:
		path = OAPlatformProcInstListPath
	default:
		return nil, errors.New("未知的 OA 列表口径")
	}
	envelope, err := c.post(ctx, path, map[string]any{
		"pageNo": page, "pageSize": size, "queryType": string(kind),
		"title": strings.TrimSpace(title), "bizCode": "default", "formKeys": "", "groupCodes": "",
	})
	if err != nil {
		return nil, err
	}
	result, err := oaObject(envelope)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{"pageNo", "current", "currentPage", "pageNum"} {
		if v, present := result[key]; present {
			if n, ok := attInt(v); !ok || n != page {
				return nil, ErrOAResponse
			}
		}
	}
	if records, _ := result["records"].([]any); len(records) > size {
		return nil, ErrOAResponse
	}
	return ParseOATaskRecords(envelope)
}

// FormDetail 查单据详情（表单数据）。
// formInstID 是表单实例 id，formKey 是表单模型编码（一般留空）。
func (c *OAClient) FormDetail(ctx context.Context, formInstID, formKey string) (*OADetail, error) {
	if !ValidOAIdentifier(formInstID) || formKey != "" && !ValidOAIdentifier(formKey) {
		return nil, errors.New("表单实例 id 或表单编码不合法")
	}
	envelope, err := c.post(ctx, OAPlatformFormDataPath, map[string]any{
		"formInstId": formInstID, "formKey": formKey,
	})
	if err != nil {
		return nil, err
	}
	detail, err := ParseOADetail(envelope)
	if err != nil {
		return nil, err
	}
	if detail.FormInstID != "" && detail.FormInstID != formInstID {
		return nil, ErrOAResponse
	}
	return detail, nil
}

// ActionRecords 查审批流转记录。
func (c *OAClient) ActionRecords(ctx context.Context, processInstanceID string) (*OAActionRecords, error) {
	if !ValidOAIdentifier(processInstanceID) {
		return nil, errors.New("流程实例 id 不合法")
	}
	envelope, err := c.post(ctx, OAPlatformActionRecordsPath, map[string]any{
		"processInstanceId": processInstanceID,
	})
	if err != nil {
		return nil, err
	}
	result, err := oaObject(envelope)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{"processInstanceId", "procInstId"} {
		if v, present := result[key]; present {
			if id, ok := oaID(v); !ok || id != processInstanceID {
				return nil, ErrOAResponse
			}
		}
	}
	return ParseOAActionRecords(envelope)
}

// ExchangeCodeForToken 用授权码 + CAS 票据换 OA token。
//
// OA 与考勤共用同一个 oauth 端点，但 client_id 与 clientAppName 不同：
// 拿考勤那套参数去换，网关会拒。
// orgID 有值才带上：前端是带这个字段的，服务端是否校验没有证据，
// 空着不填比填错更稳。
func (c *OAClient) ExchangeCodeForToken(ctx context.Context, code, state, ticket, phone, appID, orgID string) (map[string]any, error) {
	payload := oauthTokenPayloadFor(code, state, ticket, phone, appID, OAClientID, OAClientAppName)
	if orgID = strings.TrimSpace(orgID); orgID != "" {
		payload["orgId"] = orgID
	}
	referer := OAReferer + "?" + url.Values{"code": {code}, "state": {state}}.Encode()
	result, err := c.send(ctx, OAuthTokenPath, payload, referer, "")
	if err != nil {
		return nil, err
	}
	if err := oaEnvelopeError(result); err != nil {
		return nil, err
	}
	data, _ := result["data"].(map[string]any)
	if token, ok := data["access_token"].(string); !ok || strings.TrimSpace(token) == "" {
		return nil, ErrOAResponse
	}
	return result, nil
}

// OATaskRecord 是列表里的一条单据。
//
// 三个 id 含义完全不同，不能混用：
//   - FormInstID 是表单实例 id（服务端字段 businessKey），查详情用它；
//   - ProcessInstanceID 是流程实例 id（服务端字段 procInstId），查流转用它；
//   - TaskID 是待办任务 id，服务端只在待我审批那类列表里给。
type OATaskRecord struct {
	Title             string           `json:"title"`
	LaunchTime        string           `json:"launchTime"`
	InitiatorRealName string           `json:"initiatorRealName"`
	ApproveResult     string           `json:"approveResult"`
	ApproveResultDesc string           `json:"approveResultDesc"`
	FormModelCode     string           `json:"formModelCode"`
	FormInstID        string           `json:"formInstId"`
	ProcessInstanceID string           `json:"processInstanceId"`
	TaskID            string           `json:"taskId"`
	Summary           []OASummaryField `json:"summary,omitempty"`
}

// OASummaryField 是列表里那条摘要的一个键值。
type OASummaryField struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ParseOATaskRecords 解析列表响应。
func ParseOATaskRecords(envelope map[string]any) ([]OATaskRecord, error) {
	result, err := oaObject(envelope)
	if err != nil {
		return nil, err
	}
	records, ok := result["records"].([]any)
	if !ok || records == nil {
		return nil, ErrOAResponse
	}
	items := make([]OATaskRecord, 0, len(records))
	for _, item := range records {
		record, ok := item.(map[string]any)
		if !ok || !oaScalars(record, "title", "launchTime", "initiatorRealName", "approveResult", "approveResultDesc") {
			return nil, ErrOAResponse
		}
		formID, validForm := oaID(record["businessKey"])
		processID, validProcess := oaID(record["procInstId"])
		taskID, validTask := oaID(record["taskId"])
		modelCode, validModel := oaID(record["formModelCode"])
		if !validForm || !validProcess || !validTask || !validModel {
			return nil, ErrOAResponse
		}
		content, ok := record["content"].(map[string]any)
		if !ok && record["content"] != nil {
			return nil, ErrOAResponse
		}
		display := oaDisplayFor(record)
		title := display(record["title"])
		if title == "" && formID == "" && processID == "" && taskID == "" {
			return nil, ErrOAResponse
		}
		items = append(items, OATaskRecord{
			Title:             title,
			LaunchTime:        oaText(record["launchTime"]),
			InitiatorRealName: oaPerson(record["initiatorRealName"]),
			ApproveResult:     oaText(record["approveResult"]),
			ApproveResultDesc: display(record["approveResultDesc"]),
			FormModelCode:     modelCode,
			FormInstID:        formID,
			ProcessInstanceID: processID,
			TaskID:            taskID,
			Summary:           display.summary(content),
		})
	}
	return items, nil
}

func (display oaDisplay) summary(content map[string]any) []OASummaryField {
	var fields []OASummaryField
	for _, field := range display.fields(content, nil) {
		fields = append(fields, OASummaryField{Key: field.Key, Value: field.Value})
	}
	return fields
}

// OADetail 是单据详情。
type OADetail struct {
	FormInstID        string        `json:"formInstId"`
	Title             string        `json:"title"`
	InitiationTime    string        `json:"initiationTime"`
	ApproveResult     string        `json:"approveResult"`
	ApproveResultDesc string        `json:"approveResultDesc"`
	Fields            []OAFormField `json:"fields"`
}

// OAFormField 是详情里的一个表单字段。
type OAFormField struct {
	Key   string `json:"key"`
	Label string `json:"label,omitempty"`
	Value string `json:"value"`
}

// ParseOADetail 解析详情响应。
func ParseOADetail(envelope map[string]any) (*OADetail, error) {
	result, err := oaObject(envelope)
	if err != nil {
		return nil, err
	}
	formID, ok := oaID(result["formInstId"])
	if !ok || !oaScalars(result, "title", "initiationTime", "approveResult", "approveResultDesc") {
		return nil, ErrOAResponse
	}
	data, ok := result["formData"].(map[string]any)
	if !ok && result["formData"] != nil {
		return nil, ErrOAResponse
	}
	assembly, ok := result["assemblyList"].([]any)
	if !ok && result["assemblyList"] != nil {
		return nil, ErrOAResponse
	}
	display := oaDisplayFor(result)
	detail := &OADetail{
		FormInstID:        formID,
		Title:             display(result["title"]),
		InitiationTime:    oaText(result["initiationTime"]),
		ApproveResult:     oaText(result["approveResult"]),
		ApproveResultDesc: display(result["approveResultDesc"]),
		Fields:            display.fields(data, oaFieldLabels(assembly)),
	}
	if formID == "" && detail.Title == "" && len(detail.Fields) == 0 {
		return nil, ErrOAResponse
	}
	return detail, nil
}

// oaFieldLabels 从 assemblyList 里抽出「列名 → 字段名」的对应关系。
//
// assemblyList 是表单的组件清单，服务端结构里组件的 colName 与 props.label
// 对应。这里只做尽力而为的匹配：匹配不上就只用列名，不猜。
func oaFieldLabels(value any) map[string]string {
	labels := map[string]string{}
	collectOALabels(value, labels, 0)
	return labels
}

// collectOALabels 递归走组件树（组件可以嵌套在 slots 里）。
func collectOALabels(value any, labels map[string]string, depth int) {
	if depth > 8 {
		return
	}
	switch item := value.(type) {
	case []any:
		for _, child := range item {
			collectOALabels(child, labels, depth+1)
		}
	case map[string]any:
		column := oaText(item["colName"])
		label := ""
		props, _ := item["props"].(map[string]any)
		if props != nil {
			label = oaText(props["label"])
			if column == "" {
				column = oaText(props["colName"])
			}
		}
		if label == "" {
			label = oaText(item["label"])
		}
		if column != "" && (oaHiddenComponent(item) || oaHiddenComponent(props)) {
			labels[column] = oaHidden
		} else if column != "" && label != "" {
			if _, exists := labels[column]; !exists {
				labels[column] = label
			}
		}
		collectOALabels(item["slots"], labels, depth+1)
	}
}

// OAActionRecords 是审批流转记录。
type OAActionRecords struct {
	ProcessCode     string   `json:"processCode"`
	ProcessResult   string   `json:"processResult"`
	ApprovedNodeNum string   `json:"approvedNodeNum"`
	Nodes           []OANode `json:"nodes"`
}

// OANode 是流转记录里的一个节点。
type OANode struct {
	NodeName     string   `json:"nodeName"`
	NodeType     string   `json:"nodeType"`
	Status       string   `json:"status"`
	StatusDesc   string   `json:"statusDesc"`
	Operators    []string `json:"operators,omitempty"`
	Opinion      string   `json:"opinion"`
	Remark       string   `json:"remark"`
	ApprovalTime string   `json:"approvalTime"`
}

// ParseOAActionRecords 解析流转记录响应。
func ParseOAActionRecords(envelope map[string]any) (*OAActionRecords, error) {
	result, err := oaObject(envelope)
	if err != nil {
		return nil, err
	}
	nodes, ok := result["nodeDtos"].([]any)
	if !ok || nodes == nil || !oaScalars(result, "processCode", "processResult") {
		return nil, ErrOAResponse
	}
	records := &OAActionRecords{
		ProcessCode:   oaText(result["processCode"]),
		ProcessResult: oaText(result["processResult"]),
		Nodes:         make([]OANode, 0, len(nodes)),
	}
	if count := result["approvedNodeNum"]; count != nil {
		if text, ok := count.(string); ok {
			count = json.Number(text)
		}
		number, ok := oaNonNegativeInt(count)
		if !ok {
			return nil, ErrOAResponse
		}
		records.ApprovedNodeNum = strconv.Itoa(number)
	}
	for _, item := range nodes {
		node, ok := item.(map[string]any)
		if !ok || !oaScalars(node, "nodeName", "nodeType", "nodeStauts", "nodeStautsDesc", "opinion", "remark", "approvalTime") {
			return nil, ErrOAResponse
		}
		operators, err := oaOperatorNames(node["operatorList"])
		if err != nil {
			return nil, err
		}
		display := oaDisplayFor(node)
		entry := OANode{
			NodeName:     display(node["nodeName"]),
			NodeType:     display(node["nodeType"]),
			Status:       oaText(node["nodeStauts"]),
			StatusDesc:   display(node["nodeStautsDesc"]),
			Operators:    operators,
			Opinion:      display(node["opinion"]),
			Remark:       display(node["remark"]),
			ApprovalTime: oaText(node["approvalTime"]),
		}
		if entry.NodeName == "" && entry.NodeType == "" && entry.Status == "" && entry.StatusDesc == "" {
			return nil, ErrOAResponse
		}
		records.Nodes = append(records.Nodes, entry)
	}
	return records, nil
}

// oaOperatorNames 取节点上的处理人名字。
func oaOperatorNames(value any) ([]string, error) {
	if value == nil {
		return nil, nil
	}
	operators, ok := value.([]any)
	if !ok {
		return nil, ErrOAResponse
	}
	names := make([]string, 0, len(operators))
	for _, item := range operators {
		operator, ok := item.(map[string]any)
		if !ok || operator["realName"] == nil && operator["realname"] == nil && operator["userId"] == nil {
			return nil, ErrOAResponse
		}
		for _, key := range []string{"realName", "realname"} {
			if _, valid := operator[key].(string); !valid && operator[key] != nil {
				return nil, ErrOAResponse
			}
		}
		name := oaPerson(operator["realName"])
		if name == "" {
			name = oaPerson(operator["realname"])
		}
		if name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// ParseOACount 解析「待我审批」的数量。
//
// 服务端多数时候直接给数字；也有接口会在 result 里再套一层，
// 所以两种形态都认。
func ParseOACount(envelope map[string]any) (int, error) {
	if err := oaEnvelopeError(envelope); err != nil {
		return 0, err
	}
	result := envelope["result"]
	if item, ok := result.(map[string]any); ok {
		found := false
		for _, key := range []string{"result", "count", "num"} {
			if value, ok := item[key]; ok {
				if found {
					return 0, ErrOAResponse
				}
				result, found = value, true
			}
		}
	}
	count, ok := oaNonNegativeInt(result)
	if !ok {
		return 0, ErrOAResponse
	}
	return count, nil
}

func oaNonNegativeInt(value any) (int, bool) {
	switch item := value.(type) {
	case json.Number:
		number, err := strconv.Atoi(item.String())
		return number, err == nil && number >= 0 && strconv.Itoa(number) == item.String()
	case float64:
		return int(item), item >= 0 && item < 1<<53 && float64(int(item)) == item
	case int:
		return item, item >= 0
	default:
		return 0, false
	}
}

func oaID(value any) (string, bool) {
	var identifier string
	switch item := value.(type) {
	case nil:
		return "", true
	case string:
		identifier = item
	case json.Number:
		identifier = item.String()
		if strings.Trim(identifier, "0123456789") != "" {
			return "", false
		}
	default:
		return "", false
	}
	return identifier, identifier == "" || ValidOAIdentifier(identifier)
}

func oaScalars(object map[string]any, keys ...string) bool {
	for _, key := range keys {
		switch object[key].(type) {
		case nil, string, json.Number, int, float64:
		default:
			return false
		}
	}
	return true
}
