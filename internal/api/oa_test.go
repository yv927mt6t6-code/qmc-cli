package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// NewOAClientForBase 用指定的 API 根地址造 OA 客户端；测试里把域名指到 httptest。
func NewOAClientForBase(base, referer, token string, timeout time.Duration) *OAClient {
	client := NewOAClient(referer, token, timeout)
	client.base = base
	return client
}

// oaServer 起一个本地服务端：把请求解出来、把响应加密回去。
func oaServer(t *testing.T, handler func(path string, payload map[string]any) map[string]any) (*httptest.Server, *string, *map[string]any) {
	t.Helper()
	stubAESKey(t)
	gotPath := ""
	gotPayload := map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		aesKey, payload, err := readEncryptedRequest(request)
		if err != nil {
			t.Errorf("解密请求失败：%v", err)
			http.Error(writer, "bad", 400)
			return
		}
		gotPath = request.URL.Path
		gotPayload = payload
		body := encryptedResponse(aesKey, handler(request.URL.Path, payload))
		_, _ = writer.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server, &gotPath, &gotPayload
}

// 列表请求的路径、口径与分页参数都要对。
func TestOAListTasksRoundTrip(t *testing.T) {
	server, gotPath, gotPayload := oaServer(t, func(string, map[string]any) map[string]any {
		return map[string]any{
			"success": true,
			"result": map[string]any{
				"records": []any{map[string]any{
					"title":             "请假申请",
					"launchTime":        "2026-12-30 09:12:00",
					"initiatorRealName": "张三",
					"approveResult":     "running",
					"approveResultDesc": "审批中",
					"formModelCode":     "qingjia_new",
					"businessKey":       json.Number("1234567890123456789"),
					"procInstId":        json.Number("9876543210987654321"),
					"taskId":            json.Number("5555555555555555555"),
					"content":           map[string]any{"请假类型": "年假"},
				}},
			},
		}
	})
	client := NewOAClientForBase(server.URL, "", "token", time.Second)
	items, err := client.ListTasks(t.Context(), OAListPending, 2, 20, "请假")
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if *gotPath != OAPlatformTaskListPath {
		t.Errorf("待我审批该走 %q，实际 %q", OAPlatformTaskListPath, *gotPath)
	}
	if (*gotPayload)["queryType"] != "penDing" {
		t.Errorf("queryType = %v", (*gotPayload)["queryType"])
	}
	if (*gotPayload)["pageNo"] != float64(2) || (*gotPayload)["pageSize"] != float64(20) {
		t.Errorf("分页参数不对：%v", *gotPayload)
	}
	if (*gotPayload)["title"] != "请假" || (*gotPayload)["bizCode"] != "default" {
		t.Errorf("筛选参数不对：%v", *gotPayload)
	}
	if len(items) != 1 {
		t.Fatalf("该解析出 1 条，实际 %d", len(items))
	}
	item := items[0]
	if item.Title != "请假申请" || item.InitiatorRealName != "张*" {
		t.Errorf("字段解析不对：%+v", item)
	}
	// 19 位 id 不能被 float64 截断。
	if item.FormInstID != "1234567890123456789" {
		t.Errorf("表单实例 id 精度不对：%q", item.FormInstID)
	}
	if item.ProcessInstanceID != "9876543210987654321" {
		t.Errorf("流程实例 id 精度不对：%q", item.ProcessInstanceID)
	}
	if item.TaskID != "5555555555555555555" {
		t.Errorf("任务 id 精度不对：%q", item.TaskID)
	}
	if item.FormModelCode != "qingjia_new" {
		t.Errorf("表单模型编码不对：%q", item.FormModelCode)
	}
	if len(item.Summary) != 1 || item.Summary[0].Value != "年假" {
		t.Errorf("摘要解析不对：%+v", item.Summary)
	}
}

// 其余三种口径走 procInstList。
func TestOAListTasksUsesProcInstListForOtherKinds(t *testing.T) {
	server, gotPath, gotPayload := oaServer(t, func(string, map[string]any) map[string]any {
		return map[string]any{"success": true, "result": map[string]any{"records": []any{}}}
	})
	client := NewOAClientForBase(server.URL, "", "token", time.Second)
	for _, kind := range []OAListKind{OAListCreatedByMe, OAListApproved, OAListNotified} {
		items, err := client.ListTasks(t.Context(), kind, 1, 30, "")
		if err != nil {
			t.Fatalf("ListTasks(%s): %v", kind, err)
		}
		if *gotPath != OAPlatformProcInstListPath {
			t.Errorf("%s 该走 %q，实际 %q", kind, OAPlatformProcInstListPath, *gotPath)
		}
		if (*gotPayload)["queryType"] != string(kind) {
			t.Errorf("queryType = %v", (*gotPayload)["queryType"])
		}
		if len(items) != 0 {
			t.Errorf("空列表该是空的：%+v", items)
		}
	}
}

// 列表里带手机号时要打码。
func TestOAListTasksMasksPhoneNumber(t *testing.T) {
	server, _, _ := oaServer(t, func(string, map[string]any) map[string]any {
		return map[string]any{
			"success": true,
			"result": map[string]any{"records": []any{map[string]any{
				"title":   "请假申请",
				"content": map[string]any{"联系电话": "13800001111"},
			}}},
		}
	})
	client := NewOAClientForBase(server.URL, "", "token", time.Second)
	items, err := client.ListTasks(t.Context(), OAListPending, 1, 30, "")
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if len(items) != 1 || len(items[0].Summary) != 1 {
		t.Fatalf("该解析出一条摘要：%+v", items)
	}
	if items[0].Summary[0].Value != "138****1111" {
		t.Errorf("手机号该打码，实际 %q", items[0].Summary[0].Value)
	}
}

// 分页与标题筛选都有上限。
func TestOAListTasksRejectsOutOfRangePaging(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		writer.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	client := NewOAClientForBase(server.URL, "", "token", time.Second)
	if _, err := client.ListTasks(t.Context(), OAListPending, 0, 30, ""); err == nil {
		t.Error("页码 0 该被拒绝")
	}
	if _, err := client.ListTasks(t.Context(), OAListPending, OAMaxPage+1, 30, ""); err == nil {
		t.Error("超上限的页码该被拒绝")
	}
	if _, err := client.ListTasks(t.Context(), OAListPending, 1, OAMaxPageSize+1, ""); err == nil {
		t.Error("超上限的每页条数该被拒绝")
	}
	if _, err := client.ListTasks(t.Context(), OAListPending, 1, 30, strings.Repeat("字", OAMaxTitleLength+1)); err == nil {
		t.Error("超长的标题筛选该被拒绝")
	}
	if calls.Load() != 0 {
		t.Error("列表参数不合法时不能发请求")
	}
}

// 待审批数量：直接给数字与再套一层都要认。
func TestOAPendingCount(t *testing.T) {
	server, gotPath, _ := oaServer(t, func(string, map[string]any) map[string]any {
		return map[string]any{"success": true, "result": 7}
	})
	client := NewOAClientForBase(server.URL, "", "token", time.Second)
	count, err := client.PendingCount(t.Context())
	if err != nil {
		t.Fatalf("PendingCount: %v", err)
	}
	if count != 7 {
		t.Errorf("待审批数量 = %d", count)
	}
	if *gotPath != OAPlatformCountPath {
		t.Errorf("路径 = %q", *gotPath)
	}

	nested, _, _ := oaServer(t, func(string, map[string]any) map[string]any {
		return map[string]any{"success": true, "result": map[string]any{"result": 3}}
	})
	nestedClient := NewOAClientForBase(nested.URL, "", "token", time.Second)
	count, err = nestedClient.PendingCount(t.Context())
	if err != nil {
		t.Fatalf("PendingCount(嵌套): %v", err)
	}
	if count != 3 {
		t.Errorf("嵌套形态的数量 = %d", count)
	}
}

// 详情：表单字段与组件标签都要能取到。
func TestOAFormDetailParsesFields(t *testing.T) {
	server, gotPath, gotPayload := oaServer(t, func(string, map[string]any) map[string]any {
		return map[string]any{
			"success": true,
			"result": map[string]any{
				"formInstId":        "1234567890123456789",
				"title":             "请假申请",
				"initiationTime":    "2026-12-30 09:12:00",
				"approveResult":     "running",
				"approveResultDesc": "审批中",
				"formData":          map[string]any{"leaveType": "年假", "days": "2"},
				"assemblyList": []any{map[string]any{
					"colName": "leaveType",
					"props":   map[string]any{"label": "请假类型"},
				}},
			},
		}
	})
	client := NewOAClientForBase(server.URL, "", "token", time.Second)
	detail, err := client.FormDetail(t.Context(), "1234567890123456789", "")
	if err != nil {
		t.Fatalf("FormDetail: %v", err)
	}
	if *gotPath != OAPlatformFormDataPath {
		t.Errorf("路径 = %q", *gotPath)
	}
	if (*gotPayload)["formInstId"] != "1234567890123456789" {
		t.Errorf("表单实例 id 不对：%v", (*gotPayload)["formInstId"])
	}
	if detail.FormInstID != "1234567890123456789" {
		t.Errorf("详情里的表单实例 id 精度不对：%q", detail.FormInstID)
	}
	if detail.Title != "请假申请" || detail.ApproveResultDesc != "审批中" {
		t.Errorf("详情字段不对：%+v", detail)
	}
	if len(detail.Fields) != 2 {
		t.Fatalf("该有两个表单字段：%+v", detail.Fields)
	}
	if detail.Fields[0].Key != "days" || detail.Fields[0].Value != "2" {
		t.Errorf("字段顺序或取值不对：%+v", detail.Fields)
	}
	if detail.Fields[1].Key != "leaveType" || detail.Fields[1].Label != "请假类型" {
		t.Errorf("字段标签没对上：%+v", detail.Fields)
	}
}

// 流转记录：节点、处理人、意见都要能取到。
func TestOAActionRecordsParsesNodes(t *testing.T) {
	server, gotPath, gotPayload := oaServer(t, func(string, map[string]any) map[string]any {
		return map[string]any{
			"success": true,
			"result": map[string]any{
				"processCode":     "qingjia_new",
				"processResult":   "running",
				"approvedNodeNum": 1,
				"nodeDtos": []any{map[string]any{
					"nodeName":       "部门经理审批",
					"nodeType":       "APPROVER",
					"nodeStauts":     "agree",
					"nodeStautsDesc": "同意",
					"opinion":        "同意",
					"approvalTime":   "2026-12-30 10:00:00",
					"operatorList":   []any{map[string]any{"realName": "李四"}},
				}},
			},
		}
	})
	client := NewOAClientForBase(server.URL, "", "token", time.Second)
	records, err := client.ActionRecords(t.Context(), "9876543210987654321")
	if err != nil {
		t.Fatalf("ActionRecords: %v", err)
	}
	if *gotPath != OAPlatformActionRecordsPath {
		t.Errorf("路径 = %q", *gotPath)
	}
	if (*gotPayload)["processInstanceId"] != "9876543210987654321" {
		t.Errorf("流程实例 id 不对：%v", (*gotPayload)["processInstanceId"])
	}
	if records.ProcessCode != "qingjia_new" || records.ApprovedNodeNum != "1" {
		t.Errorf("流转头部解析不对：%+v", records)
	}
	if len(records.Nodes) != 1 {
		t.Fatalf("该有一个节点：%+v", records.Nodes)
	}
	node := records.Nodes[0]
	if node.NodeName != "部门经理审批" || node.Status != "agree" || node.StatusDesc != "同意" {
		t.Errorf("节点字段不对：%+v", node)
	}
	if len(node.Operators) != 1 || node.Operators[0] != "李*" {
		t.Errorf("处理人不对：%+v", node.Operators)
	}
}

func TestOABusinessFailure(t *testing.T) {
	server, _, _ := oaServer(t, func(string, map[string]any) map[string]any {
		return map[string]any{"success": false, "code": 403, "message": "Bearer private-test-secret", "result": 7}
	})
	client := NewOAClientForBase(server.URL, "", "token", time.Second)
	_, err := client.ListTasks(t.Context(), OAListPending, 1, 30, "")
	if err == nil || !strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "private-test-secret") {
		t.Error("业务失败只能报告受控的错误码，不能回显 message")
	}
	if _, err := client.ExchangeCodeForToken(t.Context(), "example", "state", "sample", "13000000000", "app", ""); err == nil || strings.Contains(err.Error(), "private-test-secret") {
		t.Error("换票也应拒绝业务失败，且不能回显 message")
	}
}

// 只读白名单：写接口一律拒绝。
func TestOARejectsWriteEndpoints(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		writer.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	client := NewOAClientForBase(server.URL, "", "token", time.Second)
	for _, path := range []string{
		ReapplySubmitPath, ReapplyPreviewPath, ClockSubmitPath, OAuthTokenPath,
		"/iwork-oa-platform/procOperation/agree",
		"/iwork-oa-platform/procOperation/revoke",
		"/iwork-oa-platform/oa/v2/markRead",
		"/iwork-oa-platform/file/download",
		OAPlatformCountPath + "?next=other",
	} {
		if _, err := client.post(t.Context(), path, map[string]any{}); err == nil || !strings.Contains(err.Error(), "白名单") {
			t.Errorf("%s 应由白名单拒绝", path)
		}
	}
	if _, err := client.ListTasks(t.Context(), OAListKind("anything"), 1, 10, ""); err == nil || calls.Load() != 0 {
		t.Error("非法口径及非白名单路径必须零请求")
	}
}

func TestOANoRedirect(test *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		for _, exchange := range []bool{false, true} {
			var first, following atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.Path == ReapplySubmitPath {
					following.Add(1)
					writer.WriteHeader(http.StatusForbidden)
					return
				}
				first.Add(1)
				wantPath := OAPlatformCountPath
				if exchange {
					wantPath = OAuthTokenPath
				}
				if request.URL.Path != wantPath || request.Method != http.MethodPost {
					test.Error("非预期的首跳")
				}
				http.Redirect(writer, request, ReapplySubmitPath, status)
			}))
			client := NewOAClientForBase(server.URL, "", "sample", time.Second)
			var err error
			if exchange {
				_, err = client.ExchangeCodeForToken(test.Context(), "example", "state", "sample", "13000000000", "app", "")
			} else {
				_, err = client.PendingCount(test.Context())
			}
			server.Close()
			if err == nil || first.Load() != 1 || following.Load() != 0 {
				test.Errorf("status=%d 换票=%v 首跳=%d 后续=%d", status, exchange, first.Load(), following.Load())
			}
		}
	}
}

// 打码规则：手机号与身份证。
func TestMaskSensitive(t *testing.T) {
	cases := map[string]string{
		"13800001111":        "138****1111",
		"+8613800001111":     "+86138****1111",
		"+86 13800001111":    "+86 138****1111",
		"+86 138 0000 1111":  "+86 138****1111",
		"+86-138-0000-1111":  "+86-138****1111",
		"11010119900101123X": "110101********123X",
		"11010119900101123x": "110101********123x",
		"110101199001011234": "110101********1234",
		"正常文本":               "正常文本",
		"2026-12-30":         "2026-12-30",
	}
	for input, want := range cases {
		if got := MaskSensitive(input); got != want {
			t.Errorf("MaskSensitive(%q) = %q，应为 %q", input, got, want)
		}
	}
}

// 口径解析：中文、英文与服务端原值都要认。
func TestParseOAListKind(t *testing.T) {
	cases := map[string]OAListKind{
		"pending":  OAListPending,
		"penDing":  OAListPending,
		"待我审批":     OAListPending,
		"mine":     OAListCreatedByMe,
		"我发起的":     OAListCreatedByMe,
		"approved": OAListApproved,
		"已审批":      OAListApproved,
		"notice":   OAListNotified,
		"我收到的":     OAListNotified,
	}
	for input, want := range cases {
		got, ok := ParseOAListKind(input)
		if !ok || got != want {
			t.Errorf("ParseOAListKind(%q) = %v / %v，应为 %v", input, got, ok, want)
		}
	}
	if _, ok := ParseOAListKind("随便写"); ok {
		t.Error("不存在的口径不该被认出来")
	}
}

func TestOAEnvelopeRequiresExplicitConsistentSuccess(test *testing.T) {
	for index, body := range []map[string]any{
		nil, {}, {"code": nil}, {"code": true}, {"code": ""}, {"code": "private-test-secret"},
		{"code": json.Number("0.1")}, {"code": 200.1}, {"code": 403, "success": true},
		{"code": "bad", "success": true}, {"code": 200, "success": false},
		{"success": "true", "code": 0}, {"code": -1}, {"success": nil, "code": 200},
	} {
		if err := oaEnvelopeError(body); err == nil || strings.Contains(err.Error(), "private-test-secret") {
			test.Errorf("非法或矛盾成功标记 #%d 未安全拒绝", index)
		}
	}
	for _, body := range []map[string]any{
		{"success": true}, {"code": json.Number("0")}, {"code": "200"}, {"success": true, "code": 200},
	} {
		if err := oaEnvelopeError(body); err != nil {
			test.Errorf("明确成功不应被拒绝：%v", err)
		}
	}
}

func TestOAStrictResults(test *testing.T) {
	success := func(result any) map[string]any { return map[string]any{"success": true, "result": result} }
	for index, invalid := range []any{nil, json.Number("-1"), json.Number("1.2"), -2.0, 2.5, json.Number("99999999999999999999"), true, "7", map[string]any{"count": 1, "num": 2}} {
		if _, err := ParseOACount(success(invalid)); err == nil {
			test.Errorf("非法数量 #%d", index)
		}
	}
	for index, invalid := range []any{nil, []any{}, map[string]any{}, map[string]any{"records": nil}, map[string]any{"records": "[]"},
		map[string]any{"records": []any{nil}}, map[string]any{"records": []any{map[string]any{}}},
		map[string]any{"records": []any{map[string]any{"title": "示例", "businessKey": false}}},
	} {
		if _, err := ParseOATaskRecords(success(invalid)); err == nil {
			test.Errorf("非法列表 #%d 不能装作空列表", index)
		}
	}
	for index, invalid := range []any{nil, map[string]any{}, map[string]any{"unrelated": 1}, map[string]any{"title": []any{}}, map[string]any{"formInstId": "123", "formData": "bad"}} {
		if _, err := ParseOADetail(success(invalid)); err == nil {
			test.Errorf("非法详情 #%d", index)
		}
	}
	for index, invalid := range []any{nil, "bad", []any{false}, []any{map[string]any{}}, []any{map[string]any{"nodeName": "审批", "operatorList": true}},
		[]any{map[string]any{"nodeName": "审批", "operatorList": []any{nil}}}, []any{map[string]any{"nodeStauts": []any{}}},
		[]any{map[string]any{"nodeName": "审批", "operatorList": []any{map[string]any{"unrelated": true}}}},
		[]any{map[string]any{"nodeName": "审批", "operatorList": []any{map[string]any{"realName": json.Number("1")}}}}} {
		if _, err := ParseOAActionRecords(success(map[string]any{"nodeDtos": invalid})); err == nil {
			test.Errorf("非法节点 #%d", index)
		}
	}
	if _, err := ParseOAActionRecords(success(map[string]any{})); err == nil {
		test.Error("缺少 nodeDtos 不能当作空流程")
	}
	if count, err := ParseOACount(success(json.Number("0"))); err != nil || count != 0 {
		test.Error("应接受明确的零")
	}
	if items, err := ParseOATaskRecords(success(map[string]any{"records": []any{}})); err != nil || items == nil || len(items) != 0 {
		test.Error("空列表应是 []")
	}
	if flow, err := ParseOAActionRecords(success(map[string]any{"nodeDtos": []any{}})); err != nil || flow.Nodes == nil || len(flow.Nodes) != 0 {
		test.Error("空流程应是 []")
	}
}

func TestOARecursiveProjection(test *testing.T) {
	long := strings.Repeat("示例", 128) + "末尾"
	sensitive := "opaque-canary"
	form := map[string]any{
		"token": sensitive, "employee_id": sensitive, "附件": sensitive, "opaque": sensitive,
		"description": sensitive, "date": map[string]any{"componentType": "img", "value": sensitive},
		"duration":  map[string]any{"label": "附件", "value": sensitive},
		"hours":     map[string]any{"type": "userPicker", "text": sensitive},
		"startDate": map[string]any{"value": "/download/" + sensitive},
		"reason": []any{long, map[string]any{
			"userId": sensitive, "value": sensitive, "password": sensitive, "avatar": sensitive,
			"text": "+8613800001111", "extra": map[string]any{"value": sensitive},
		}},
		"remark": "https://example.invalid/download?ticket=" + sensitive,
	}
	result, err := ParseOADetail(map[string]any{"code": 200, "result": map[string]any{
		"formInstId": json.Number("1234567890123456789"), "formData": form,
		"title": "示例\x1b\n+8613800001111", "approveResultDesc": "Bearer " + sensitive,
		"assemblyList": []any{
			map[string]any{"colName": "reason", "props": map[string]any{"label": "理由\t11010119900101123x"}},
			map[string]any{"colName": "description", "type": "file"},
		},
	}})
	if err != nil {
		test.Fatal(err)
	}
	output, err := json.Marshal(result)
	if err != nil {
		test.Fatal(err)
	}
	for _, wanted := range []string{"末尾", "1234567890123456789", "138****1111", "110101********123x"} {
		if !strings.Contains(string(output), wanted) {
			test.Errorf("详情缺少必要的安全信息 %q", wanted)
		}
	}
	for _, forbidden := range []string{sensitive, "userId", "employee_id", "token", "附件", "http", "13800001111", "19900101", `\n`, `\t`, `\u001b`} {
		if strings.Contains(string(output), forbidden) {
			test.Error("详情暴露了非白名单字段、控制字符或敏感值")
		}
	}
}

func TestOAIdentitiesInDisplayText(test *testing.T) {
	items, err := ParseOATaskRecords(map[string]any{"code": 200, "result": map[string]any{
		"records": []any{map[string]any{
			"initiatorRealName": "张三", "initiatorId": "internal-user-sample",
			"title": "张三发起的请假", "content": map[string]any{"理由": "张三（internal-user-sample）请假"},
		}},
	}})
	if err != nil {
		test.Fatal(err)
	}
	flow, err := ParseOAActionRecords(map[string]any{"code": 200, "result": map[string]any{
		"nodeDtos": []any{map[string]any{
			"nodeName": "李四审批", "opinion": "李四同意", "remark": "internal-user-sample",
			"operatorList": []any{map[string]any{"realName": "李四", "userId": "internal-user-sample"}},
		}},
	}})
	if err != nil {
		test.Fatal(err)
	}
	output, err := json.Marshal([]any{items, flow})
	if err != nil {
		test.Fatal(err)
	}
	for _, forbidden := range []string{"张三", "李四", "internal-user-sample"} {
		if strings.Contains(string(output), forbidden) {
			test.Error("业务文本中出现的已知人员信息也要脱敏")
		}
	}
}

func TestOAExchangeProfileAndEnvelope(test *testing.T) {
	stubAESKey(test)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		key, body, err := readEncryptedRequest(request)
		if err != nil || request.URL.Path != OAuthTokenPath || request.Method != http.MethodPost {
			test.Error("换票未按原协议封装")
			return
		}
		if request.Header.Get("Authorization") != "" || request.Header.Get("Referer") != OAReferer+"?code=example%2B&state=sample" {
			test.Error("OA 换票错误地复用了业务凭据或来源")
		}
		if body["client_id"] != OAClientID || body["clientAppName"] != OAClientAppName || body["orgId"] != "sample-org" {
			test.Error("换票参数不属于 OA 子应用")
		}
		encoded := encryptedResponse(key, map[string]any{"code": 200, "data": map[string]any{"access_token": "example-oa"}})
		writer.Write([]byte(`"` + encoded + `"`))
	}))
	defer server.Close()
	client := NewOAClientForBase(server.URL, "", "example-old", time.Second)
	if _, err := client.ExchangeCodeForToken(test.Context(), "example+", "sample", "fixture", "13000000000", "app", "sample-org"); err != nil {
		test.Fatal(err)
	}
	attendance := oauthTokenPayload("code", "state", "fixture", "13000000000", "app")
	if attendance["client_id"] != OAuthClientID || attendance["clientAppName"] != OAuthClientAppName || attendance["orgId"] != nil {
		test.Error("考勤换票不应受 OA 参数影响")
	}
}
