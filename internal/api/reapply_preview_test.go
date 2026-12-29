package api

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"strings"
	"testing"
)

// reapplyPreviewFixture 是一份按真机核对到的形状编的假响应：
// 信封 {code, message, result, success, timestamp}，
// result 里 {formId, nodeDtos, processCode}，
// 节点里有 nodeName、nodeType、operatorList、properties、selectUsers。
// 人名、手机号、编号全是假的。
const reapplyPreviewFixture = `{
  "code": 0,
  "message": "操作成功！",
  "result": {
    "formId": "form_def_example:7",
    "processCode": "process_code_example:1:2",
    "nodeDtos": [
      {
        "nodeId": "node_example_1",
        "nodeName": "发起人",
        "nodeType": "START",
        "approvalType": "发起",
        "selectUsers": null,
        "operatorList": [{"userId": "SENTINEL-USER-ID", "realName": "SENTINEL-USER-NAME"}],
        "properties": {"title": "发起人", "allApprovers": [], "actionerRules": [{"type": ""}]}
      },
      {
        "nodeId": "node_example_2",
        "nodeName": "审批人",
        "nodeType": "APPROVER",
        "approvalType": "指定审批人",
        "selectUsers": null,
        "operatorList": [{"userId": "SENTINEL-USER-ID", "realName": "SENTINEL-USER-NAME"}],
        "properties": {
          "title": "审批人",
          "allApprovers": [
            {"id": "SENTINEL-USER-ID", "realName": "SENTINEL-USER-NAME", "username": "SENTINEL-USER-NAME"},
            {"userId": "SENTINEL-USER-ID-2", "realname": "SENTINEL-USER-NAME-2", "userName": "SENTINEL-USER-NAME-2"}
          ],
          "actionerRules": [{"type": "target_approval", "approvals": ["SENTINEL-USER-ID", "SENTINEL-USER-ID-2"]}],
          "approvers": []
        }
      },
      {
        "nodeId": "node_example_3",
        "nodeName": "抄送人",
        "nodeType": "CC",
        "approvalType": "抄送",
        "selectUsers": null,
        "operatorList": [],
        "properties": {"title": "抄送人", "allApprovers": [], "actionerRules": []}
      }
    ]
  },
  "success": true,
  "timestamp": 1
}`

// TestParseReapplyPreviewVerifiedShape 核对脱敏摘要：
// 角色名、人数、字段形状对；姓名、手机号、编号一个都不取。
func TestParseReapplyPreviewVerifiedShape(t *testing.T) {
	var envelope map[string]any
	if err := json.Unmarshal([]byte(reapplyPreviewFixture), &envelope); err != nil {
		t.Fatalf("解析 fixture 失败: %v", err)
	}
	summary := ParseReapplyPreview(envelope)
	if summary.ProcessCode != "process_code_example:1:2" {
		t.Errorf("processCode = %q", summary.ProcessCode)
	}
	if summary.FormID != "form_def_example:7" {
		t.Errorf("formId = %q", summary.FormID)
	}
	if len(summary.Nodes) != 3 {
		t.Fatalf("节点数 = %d，应为 3", len(summary.Nodes))
	}
	first := summary.Nodes[0]
	if first.Role != "发起人" || first.Type != "START" || first.Kind != "initiator" {
		t.Errorf("第一个节点不对: %+v", first)
	}
	approver := summary.Nodes[1]
	if approver.Kind != "approval" || approver.OperatorCount != 1 || approver.ApproverCount != 2 {
		t.Errorf("审批节点的人数不对: %+v", approver)
	}
	if approver.RuleApprovalCount != 2 || approver.SelectUserCount != 0 {
		t.Errorf("审批节点的规则人数不对: %+v", approver)
	}
	if len(approver.UserFields) == 0 {
		t.Error("审批节点应给出人员对象的键名形状")
	}
	if summary.Nodes[2].Kind != "cc" {
		t.Errorf("抄送节点分类不对: %+v", summary.Nodes[2])
	}
	if !summary.ApprovalReady() {
		t.Error("取到流程编码与节点时应算就绪")
	}
	if !summary.HasKind("approval") || !summary.HasKind("cc") {
		t.Errorf("角色判定不对: %+v", summary.Nodes)
	}
	if summary.ErrorCount != 0 {
		t.Errorf("这次没有校验错误，实际 %d 条: %v", summary.ErrorCount, summary.Errors)
	}

	// 摘要里不能出现人名、手机号或编号。
	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("序列化摘要失败: %v", err)
	}
	// 键名（形状）可以有，取值不能有。
	for _, secret := range []string{"SENTINEL-USER-ID", "SENTINEL-USER-NAME"} {
		if strings.Contains(string(encoded), secret) {
			t.Errorf("摘要里漏了 %s：%s", secret, encoded)
		}
	}
}

// TestParseReapplyPreviewWithoutNodes 形状不认识时就说没节点，不猜。
func TestParseReapplyPreviewWithoutNodes(t *testing.T) {
	summary := ParseReapplyPreview(map[string]any{"success": true, "message": "操作成功！"})
	if len(summary.Nodes) != 0 {
		t.Errorf("没有节点时不该有节点: %+v", summary.Nodes)
	}
	if summary.ApprovalReady() {
		t.Error("没有流程编码与节点时不该算就绪")
	}
}

// TestFetchReapplyPreviewSendsOnce 显式预览时恰好一次请求，
// 请求体带的是表单定义 id 与填好的字段。
func TestFetchReapplyPreviewSendsOnce(t *testing.T) {
	mock := &reapplyFetchServer{}
	mock.handler = func(writer http.ResponseWriter) {
		body, err := encryptBody(json.RawMessage(reapplyPreviewFixture), reapplyTestKey)
		if err != nil {
			t.Errorf("加密响应失败: %v", err)
		}
		writer.Header().Set("Content-Type", "application/json")
		writer.Write([]byte(body))
	}
	server := mock.start(t)

	fields := []ReapplyField{{
		ComponentType: "date", FieldID: "date_example", Label: "补卡时间",
		Format: "YYYY-MM-DD HH:mm", FieldData: map[string]any{"value": int64(1)},
	}}
	summary, err := reapplyFetchClient(t, server.URL).FetchReapplyPreview(t.Context(), "form_def_example:7", fields, ReapplyReadReferer())
	if err != nil {
		t.Fatalf("预览失败: %v", err)
	}
	if len(mock.paths) != 1 {
		t.Fatalf("请求数 = %d，应恰好 1 次", len(mock.paths))
	}
	if mock.paths[0] != ReapplyPreviewPath {
		t.Errorf("请求路径 = %s，应为 %s", mock.paths[0], ReapplyPreviewPath)
	}
	plain := mock.plains[0]
	if plain["formDefId"] != "form_def_example:7" {
		t.Errorf("预览请求体的 formDefId 不对: %#v", plain)
	}
	values, _ := plain["value"].([]any)
	if len(values) != 1 {
		t.Errorf("预览请求体的字段数 = %d，应为 1", len(values))
	}
	if len(summary.Nodes) != 3 {
		t.Errorf("解析出的节点数 = %d，应为 3", len(summary.Nodes))
	}
}

// TestFetchReapplyPreviewFailures 失败也不重试、不跟随重定向、不换路径。
func TestFetchReapplyPreviewFailures(t *testing.T) {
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
			body, err := encryptBody(map[string]any{"success": false, "message": "示例失败 " + strings.Repeat("0", 11)}, reapplyTestKey)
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
			fields := []ReapplyField{{
				ComponentType: "date", FieldID: "date_example",
				FieldData: map[string]any{"value": int64(1)},
			}}
			_, err := reapplyFetchClient(t, server.URL).FetchReapplyPreview(t.Context(), "form_def_example:7", fields, ReapplyReadReferer())
			if err == nil {
				t.Fatal("这种情况应该报错，不能当成成功")
			}
			if strings.Contains(err.Error(), strings.Repeat("0", 11)) {
				t.Errorf("错误信息里不该带号码: %v", err)
			}
			if len(mock.paths) != 1 {
				t.Fatalf("请求数 = %d，应恰好 1 次（不重试、不跟随重定向）", len(mock.paths))
			}
			if mock.paths[0] != ReapplyPreviewPath {
				t.Errorf("只该请求 preview，实际 %s", mock.paths[0])
			}
		})
	}
}

func TestReapplySubmitIsNeverSentBySingleDay(t *testing.T) {
	for _, file := range []string{"reapply.go", "monthly_reapply.go", "../cli/reapply.go", "../cli/reapply_month.go", "../flow/reapply.go"} {
		source, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, declaration := range source.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(function.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				method, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch method.Sel.Name {
				case "SubmitMonthlyReapply":
					if function.Name.Name != "ReapplyMonth" {
						t.Errorf("月度流程外出现提交调用：%s", function.Name.Name)
					}
				case "DoJSON", "DoNoRedirect", "Do", "Post":
					switch function.Name.Name {
					case "SubmitMonthlyReapply", "FetchReapplyFormModel", "FetchReapplyPreview":
					default:
						t.Errorf("意外的发送入口：%s", function.Name.Name)
					}
				}
				return true
			})
		}
	}
}
