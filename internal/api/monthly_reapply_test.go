package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func missingFixture(id, normal string, shift int) map[string]any {
	node := censusNode(id, 1, ClockMissingCard)
	node["normalTime"], node["shiftType"] = normal, shift
	return node
}

func TestMonthlyMissingSlots(t *testing.T) {
	now := time.Date(2026, 1, 4, 12, 0, 0, 0, time.UTC)
	first := missingFixture("first", "07:45:00", ShiftOnDuty)
	second := missingFixture("second", "19:10", ShiftOffDuty)
	day := censusDay("2026-01-02", second, first, first)
	rest := censusDay("2026-01-01", censusNode("not-required", 0, ClockMissingCard))
	excluded := censusDay("2026-01-03", censusNode("late", 1, ClockLate), censusNode("pending", 1, ClockNotClockedIn),
		censusNode("fixed", 1, ClockCorrection), censusNode("leave", 1, ClockAskForLeave))
	padding := censusDay("2026-01-01", first)
	padding["preOrNext"] = 3
	groups := []any{[]any{day, day, padding, censusDay("2025-12-31", second)}, rest, excluded,
		censusDay("2026-01-04", first), censusDay("2026-01-05", first)}
	slots, ok := ParseMissingSlots(groups, "2026-01", now)
	if !ok || len(slots) != 2 || slots[0].Target != (ReapplyTarget{Date: "2026-01-02", Shift: ReapplyOnDuty, Time: "07:45"}) ||
		slots[1].Target != (ReapplyTarget{Date: "2026-01-02", Shift: ReapplyOffDuty, Time: "19:10"}) ||
		slots[0].Application != ApplicationUnknown {
		t.Fatal("应按日期与节点去重，保留两个真实场次，不能把缺卡当作未申请")
	}
	if _, ok := ParseMissingSlots(groups[:2], "2026-01", now); ok {
		t.Fatal("不完整月报不应通过")
	}
	if _, ok := ParseMissingSlots(append(groups, censusDay("2026-01-02")), "2026-01", now); ok {
		t.Fatal("冲突日期不应通过")
	}
}

func TestMonthlyMissingNoGuess(t *testing.T) {
	now := time.Date(2026, 1, 2, 8, 0, 0, 0, time.UTC)
	for _, node := range []map[string]any{
		missingFixture("id", "", 1), missingFixture("id", "07:00:03", 1),
		missingFixture("id", "07:00", 9), missingFixture("", "07:00", 2),
	} {
		slots, ok := ParseMissingSlots([]any{censusDay("2026-01-01", node)}, "2026-01", now)
		if !ok || len(slots) != 1 || slots[0].Blocked == "" {
			t.Error("不应猜测正常时间、场次或记录标识")
		}
	}
	node := missingFixture("id", "08:00", 1)
	node["clockStateText"] = "补卡申请中"
	slots, ok := ParseMissingSlots([]any{censusDay("2026-01-01", node)}, "2026-01", now)
	if !ok || len(slots) != 1 || slots[0].Application != ApplicationExists {
		t.Fatal("未拦截已有申请")
	}
}

func TestMonthlyApplicationRequiresVerifiedFieldsAndStatus(t *testing.T) {
	model, err := ParseReapplyFormModel([]byte(`{
		"formId":"example", "formDefId":"example:7", "formType":"PROC",
		"assemblyList":[
			{"id":"a","type":"date","props":{"required":true,"label":"补卡时间","radio":"YYYY-MM-DD HH:mm","colName":"example_date"}},
			{"id":"b","type":"textarea","props":{"required":true,"label":"补卡理由","maxLength":1000,"colName":"example_reason"}}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	slot := MissingSlot{NodeID: "example-node", Application: ApplicationAbsent,
		Target: ReapplyTarget{Date: "2026-01-01", Shift: ReapplyOnDuty, Time: "07:36"}}
	build, err := MonthlyFields(model, slot.Target, "示例理由")
	if err != nil || len(build.Fields) != 2 ||
		build.Fields[0].FieldData["value"] != time.Date(2026, 1, 1, 7, 36, 0, 0, time.Local).UnixMilli() ||
		build.Fields[1].FieldData["value"] != "示例理由" {
		t.Fatal("未使用真实节点时间和理由")
	}
	preview := ReapplyPreviewSummary{FormID: "example:7", ProcessCode: "mock",
		RawNodes: []map[string]any{{
			"nodeType": "APPROVER", "nodeId": "example-approval",
			"operatorList": []any{map[string]any{"userId": "example-user"}},
			"properties":   map[string]any{"allApprovers": []any{}, "actionerRules": []any{}},
		}}}
	if _, issue := PrepareMonthlyApplication(slot, model, build, preview); !strings.Contains(issue, "column") {
		t.Fatal("即使上下文看似齐备也必须阻止未核实合同")
	}
	model.AssemblyList[0].Props.ColName = ""
	model.AssemblyList[1].Props.ColName = ""
	build, err = MonthlyFields(model, slot.Target, "示例理由")
	if err != nil || build.ColumnsOmitted != 2 {
		t.Fatal("没有列名时应省略 column")
	}
	preview.FormID = "example:8"
	if _, issue := PrepareMonthlyApplication(slot, model, build, preview); !strings.Contains(issue, "版本") {
		t.Fatal("不能跨表单版本组装申请")
	}
	preview.FormID = model.FormDefID
	slot.Application = ApplicationUnknown
	if _, issue := PrepareMonthlyApplication(slot, model, build, preview); !strings.Contains(issue, "已有申请状态未核实") {
		t.Fatal("表单和预览不能证明未申请")
	}
	slot.Application = ApplicationAbsent
	application, issue := PrepareMonthlyApplication(slot, model, build, preview)
	if issue != "" || application.payload.ProcessData.FormID != preview.FormID ||
		application.payload.ProcessData.NodeDtos[0]["nodeId"] != preview.RawNodes[0]["nodeId"] {
		t.Fatal("流程表单标识和节点应来自预览")
	}
	preview.RawNodes[0]["operatorList"] = []any{}
	preview.RawNodes[0]["properties"].(map[string]any)["allApprovers"] = []any{map[string]any{"realName": "张三"}}
	if _, issue := PrepareMonthlyApplication(slot, model, build, preview); !strings.Contains(issue, "候选") ||
		preview.People("approval").Status != "仅候选" {
		t.Fatal("不能替用户选择候选人")
	}
	preview.RawNodes[0]["nodeType"] = "UNKNOWN"
	if _, issue := PrepareMonthlyApplication(slot, model, build, preview); !strings.Contains(issue, "未知") {
		t.Fatal("未知流程节点应阻止提交")
	}
	model.AssemblyList[1].Props.Label = "审批人说明"
	if _, err := MonthlyFields(model, slot.Target, "示例理由"); err == nil {
		t.Fatal("不应把理由填入其他说明字段")
	}
}

func TestMonthlyPeople(t *testing.T) {
	var envelope map[string]any
	if err := json.Unmarshal([]byte(reapplyPreviewFixture), &envelope); err != nil {
		t.Fatal(err)
	}
	summary := ParseReapplyPreview(envelope)
	approver := summary.RawNodes[1]
	approver["operatorList"] = []any{map[string]any{"realName": "张三", "userId": "SENTINEL-ID"}}
	approver["properties"].(map[string]any)["allApprovers"] = []any{
		map[string]any{"realname": "李四", "phone": "SENTINEL-PHONE"},
		map[string]any{"realName": strings.Repeat("0", 11)}, map[string]any{"username": "SENTINEL-ACCOUNT"},
	}
	summary.RawNodes[2]["operatorList"] = []any{map[string]any{"realName": "王五"}}
	approval, cc := summary.People("approval"), summary.People("cc")
	if strings.Join(approval.Operators, "") != "张三" || strings.Join(approval.Candidates, "") != "李四" ||
		strings.Join(cc.Operators, "") != "王五" {
		t.Fatal("应分开操作人、候选人和抄送人，不输出账号或手机号")
	}
	encoded, _ := json.Marshal([]ApprovalPeople{approval, cc})
	if strings.Contains(string(encoded), "SENTINEL") {
		t.Fatal("泄漏人员标识")
	}
	summary.RawNodes[2]["nodeType"] = "NOTIFIER"
	notifier := reapplyNodeSummary(summary.RawNodes[2])
	if notifier.Kind != "cc" || notifier.Role != "抄送人" || notifier.Type != "NOTIFIER" ||
		summary.People("cc").Status == "未核实" {
		t.Fatal("NOTIFIER 应按抄送人展示，保留原始节点类型")
	}
	summary.RawNodes[2]["nodeType"] = "SUCCESS"
	if summary.People("cc").Status != "未核实" || reapplyNodeKind(summary.RawNodes[2]) != "unknown" {
		t.Fatal("未知类型不能按子串判断成抄送")
	}
	summary.RawNodes = summary.RawNodes[:2]
	if summary.People("cc").Status != "无节点" {
		t.Fatal("未返回抄送节点应与未核实区分")
	}
}

func TestMonthlyMissingPreservesTimeout(t *testing.T) {
	client := NewAttendanceClientForBase("http://127.0.0.1", "", "example", time.Second)
	client.http.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		return nil, context.DeadlineExceeded
	})
	now := time.Date(2026, 1, 4, 12, 0, 0, 0, time.UTC)
	if _, err := client.MonthlyMissing(t.Context(), "2026-01", now); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("月报查询应保留超时原因，实际 %v", err)
	}
}

func TestMonthlyTransportGuard(t *testing.T) {
	stubAESKey(t)
	client := NewAttendanceClientForBase("http://127.0.0.1", "", "mock", time.Second)
	payload := ReapplySubmitPayload{
		FormDefID: "example:7", FormData: []ReapplyField{{FieldID: "date-example"}, {FieldID: "text-example"}},
		ProcessData: ReapplyProcessData{ProcessCode: "test-process", FormID: "example:7", NodeDtos: []map[string]any{{"nodeId": "node-example"}}},
	}
	application := MonthlyApplication{target: ReapplyTarget{Date: "2026-01-03", Time: "08:22", Shift: ReapplyOnDuty}, payload: payload}
	for _, item := range []struct {
		status int
		result map[string]any
		want   MonthlyResult
	}{
		{200, map[string]any{"success": true}, MonthlyAccepted},
		{200, map[string]any{"success": false}, MonthlyRejected},
		{200, map[string]any{}, MonthlyUnconfirmed},
		{307, nil, MonthlyUnconfirmed},
		{500, nil, MonthlyUnconfirmed},
	} {
		calls := 0
		client.http.client.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
			calls++
			if request.Method != "POST" || request.URL.Path != ReapplySubmitPath || request.URL.Host != "127.0.0.1" {
				t.Fatal("请求目标不符合预期")
			}
			key, body, err := readEncryptedRequest(request)
			if err != nil || body["formDefId"] != "example:7" || body["processData"].(map[string]any)["processCode"] != "test-process" {
				t.Fatal("加密请求体不符合预期")
			}
			header := http.Header{"Location": []string{"http://127.0.0.1/forbidden"}}
			return &http.Response{StatusCode: item.status, Header: header,
				Body: io.NopCloser(strings.NewReader(encryptedResponse(key, item.result)))}, nil
		})
		for _, invalid := range []string{"", "2026-01-03", "2026-02"} {
			if client.SubmitMonthlyReapply(t.Context(), invalid, application) != MonthlyRejected || calls != 0 {
				t.Fatal("月份不符时不能发出请求")
			}
		}
		if got := client.SubmitMonthlyReapply(t.Context(), "2026-01", application); got != item.want || calls != 1 {
			t.Errorf("返回状态 %d，请求次数 %d", got, calls)
		}
	}
}
