package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"qmc-attendance/internal/config"
	"strings"
	"testing"
)

// newTestServer 造一个带临时 .env 的服务。
func newTestServer(t *testing.T, content string) *Server {
	t.Helper()
	envFile := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(envFile, []byte(content), 0o600); err != nil {
		t.Fatalf("写入测试 .env 失败: %v", err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("loadConfigFrom: %v", err)
	}
	return NewServer(cfg, "qmc", "test", false)
}

// run 喂给服务几行请求，返回解析好的响应。
func run(t *testing.T, server *Server, lines ...string) []map[string]any {
	t.Helper()
	input := strings.Join(lines, "\n") + "\n"
	var output strings.Builder
	if err := server.Serve(strings.NewReader(input), &output); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	results := []map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		if line == "" {
			continue
		}
		item := map[string]any{}
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			t.Fatalf("响应该是合法 JSON：%v（%q）", err, line)
		}
		results = append(results, item)
	}
	return results
}

// 老客户端走 initialize 握手：要回协议版本、能力与身份。
func TestInitializeHandshake(t *testing.T) {
	server := newTestServer(t, "")
	results := run(t, server, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	if len(results) != 1 {
		t.Fatalf("该回一条响应，实际 %d 条", len(results))
	}
	result, ok := results[0]["result"].(map[string]any)
	if !ok {
		t.Fatalf("该有 result：%v", results[0])
	}
	if result["protocolVersion"] != "2025-06-18" {
		t.Errorf("该回客户端要的版本，实际 %v", result["protocolVersion"])
	}
	if _, ok := result["capabilities"]; !ok {
		t.Error("该回 capabilities")
	}
	info, ok := result["serverInfo"].(map[string]any)
	if !ok || info["name"] != "qmc" {
		t.Errorf("该回 serverInfo，实际 %v", result["serverInfo"])
	}
}

func TestConcurrentNegotiation(t *testing.T) {
	server := newTestServer(t, "")
	for _, version := range supportedVersions {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			item := &request{Meta: &metaField{ProtocolVersion: version}}
			if got, ok := server.negotiate(item); !ok || got != version {
				t.Fatalf("请求指定版本 %s，实际协商为 %s", version, got)
			}
			if got, ok := server.negotiate(&request{}); !ok || !isSupported(got) {
				t.Fatalf("未指定版本时应沿用已协商的版本，实际为 %s", got)
			}
		})
	}
}

// 新客户端走 server/discover：要列出支持的协议版本。
func TestServerDiscover(t *testing.T) {
	server := newTestServer(t, "")
	results := run(t, server, `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`)
	result, ok := results[0]["result"].(map[string]any)
	if !ok {
		t.Fatalf("该有 result：%v", results[0])
	}
	versions, ok := result["supportedVersions"].([]any)
	if !ok || len(versions) == 0 {
		t.Fatalf("该列出支持的版本，实际 %v", result["supportedVersions"])
	}
	if result["resultType"] != "complete" {
		t.Errorf("新版协议该带 resultType，实际 %v", result["resultType"])
	}
}

// 不支持的协议版本要报错，不能装作没事。
func TestUnsupportedVersionIsRejected(t *testing.T) {
	server := newTestServer(t, "")
	results := run(t, server, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"1999-01-01"}}}`)
	if _, ok := results[0]["error"]; !ok {
		t.Errorf("该回错误，实际 %v", results[0])
	}
}

// tools/list 要列出全部工具，每个都得有描述与入参 schema。
func TestToolsList(t *testing.T) {
	server := newTestServer(t, "")
	results := run(t, server, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	result, ok := results[0]["result"].(map[string]any)
	if !ok {
		t.Fatalf("该有 result：%v", results[0])
	}
	tools, ok := result["tools"].([]any)
	if !ok || len(tools) == 0 {
		t.Fatalf("该列出工具，实际 %v", result["tools"])
	}
	names := map[string]bool{}
	for _, item := range tools {
		tool, ok := item.(map[string]any)
		if !ok {
			continue
		}
		names[tool["name"].(string)] = true
		if tool["description"] == "" {
			t.Errorf("%v 该有说明", tool["name"])
		}
		if _, ok := tool["inputSchema"]; !ok {
			t.Errorf("%v 该有 inputSchema", tool["name"])
		}
	}
	for _, want := range []string{
		"qmc_login", "qmc_att_status", "qmc_att_checkin",
		"qmc_att_list", "qmc_configs", "qmc_contacts",
		"qmc_att_history",
	} {
		if !names[want] {
			t.Errorf("工具清单里少了 %s", want)
		}
	}
	for _, retired := range []string{
		"qmc_locations", "qmc_status",
		"qmc_checkin_status", "qmc_checkin", "qmc_checkin_list",
		"qmc_configs_get", "qmc_configs_set",
	} {
		if names[retired] {
			t.Errorf("工具清单里不该再有 %s", retired)
		}
	}
}

// 工具名是对模型的契约，不能随手改：
// CLI 的 `qmc att status` / `qmc att list` 与 MCP 工具名是两套，这里锁住 MCP 这套。
func TestToolNamesContract(t *testing.T) {
	want := []string{
		"qmc_login",
		"qmc_att_status",
		"qmc_att_checkin",
		"qmc_att_list",
		"qmc_att_history",
		"qmc_configs",
		"qmc_contacts",
	}
	got := make([]string, 0, len(want))
	for _, item := range toolDefinitions(false) {
		got = append(got, item["name"].(string))
	}
	if len(got) != len(want) {
		t.Fatalf("工具数量变了：应为 %v，实际 %v", want, got)
	}
	for index, name := range got {
		if name != want[index] {
			t.Fatalf("工具清单顺序或名字变了：应为 %v，实际 %v", want, got)
		}
	}
}

// 只读模式只暴露三个只读工具，写工具直接不注册。
func TestToolDefinitionsReadOnlyMode(t *testing.T) {
	want := []string{
		"qmc_att_status",
		"qmc_att_list",
		"qmc_att_history",
		"qmc_contacts",
	}
	items := toolDefinitions(true)
	got := make([]string, 0, len(want))
	for _, item := range items {
		got = append(got, item["name"].(string))
	}
	if len(got) != len(want) {
		t.Fatalf("只读工具数量变了：应为 %v，实际 %v", want, got)
	}
	for index, name := range got {
		if name != want[index] {
			t.Fatalf("只读工具清单顺序或名字变了：应为 %v，实际 %v", want, got)
		}
	}
}

// annotations 的 readOnlyHint 是给客户端的读写提示，必须跟工具分类一致。
func TestToolDefinitionsIncludeReadOnlyAnnotations(t *testing.T) {
	want := map[string]bool{
		"qmc_login":       false,
		"qmc_att_status":  true,
		"qmc_att_checkin": false,
		"qmc_att_list":    true,
		"qmc_att_history": true,
		"qmc_configs":     false,
		"qmc_contacts":    true,
	}
	for _, readOnly := range []bool{false, true} {
		want["qmc_contacts"] = readOnly
		for _, item := range toolDefinitions(readOnly) {
			name := item["name"].(string)
			annotations, ok := item["annotations"].(map[string]any)
			if !ok {
				t.Fatalf("%s 缺 annotations", name)
			}
			hint, ok := annotations["readOnlyHint"].(bool)
			if !ok {
				t.Fatalf("%s 的 annotations 缺 readOnlyHint", name)
			}
			if hint != want[name] {
				t.Fatalf("%s 的 readOnlyHint 应为 %v，实际 %v", name, want[name], hint)
			}
		}
	}
}

// 只读模式下调写工具要明确拒绝，而不是让调用方猜。
func TestReadOnlyModeRejectsWriteTools(t *testing.T) {
	server := newTestServer(t, "")
	server.readOnly = true
	for _, name := range []string{"qmc_login", "qmc_att_checkin", "qmc_configs"} {
		text, isError := server.callTool(name, map[string]any{})
		if !isError {
			t.Fatalf("只读模式调 %s 该是错误", name)
		}
		want := fmt.Sprintf("只读模式下不支持工具 %s，服务以 --read-only 启动。", name)
		if text != want {
			t.Fatalf("只读拒写文案应为 %q，实际 %q", want, text)
		}
	}
}

// qmc_contacts 在只读模式下仍可用，但 refresh=true 是写操作，要拒绝。
func TestReadOnlyModeRejectsContactRefresh(t *testing.T) {
	server := newTestServer(t, "")
	server.readOnly = true
	text, isError := server.callTool("qmc_contacts", map[string]any{"refresh": true})
	if !isError {
		t.Fatal("只读模式带 refresh 该是错误")
	}
	want := "只读模式不支持刷新联系人（refresh），请不带 refresh 重试。"
	if text != want {
		t.Fatalf("refresh 拒绝文案应为 %q，实际 %q", want, text)
	}
}

func TestToolStatusIncludesProfileAndTodaySummary(t *testing.T) {
	server := newTestServer(t, "QMC_ATTENDANCE_TOKEN=header.eyJleHAiOjQxMDI0NDQ4MDAsImNsaWVudF9pZCI6ImtxZGtfYXBwIiwidXNlck5hbWUiOiIxMzgwMDAwMDAwMCIsImNvbXBhbnlJZCI6Im9yZy0wMDAxIn0.signature\nQMC_ORG_ID=org-0001\nQMC_ORG_NAME=示例科技\nQMC_OWN_CONTACT_ID=contact-self\n")
	server.readOnly = true
	server.stateFor = func(string) (map[string]any, error) {
		return map[string]any{
			"userInfo": map[string]any{"realname": "张三", "companyId": "org-0001", "departName": "接口技术部"},
			"attCensusNodes": []any{
				map[string]any{"shiftType": float64(1), "shiftTypeText": "上班", "clockTime": "08:20:00"},
				map[string]any{"shiftType": float64(2), "shiftTypeText": "下班"},
			},
		}, nil
	}
	result, failure := server.toolStatus()
	if failure {
		t.Fatalf("toolStatus 不该失败: %s", result)
	}
	for _, want := range []string{
		"用户：张三（单位：示例科技，部门：接口技术部<->",
		"接口技术部",
		"今日还需要签到（下班未签）。",
	} {
		if !strings.Contains(result, want) {
			t.Fatalf("状态输出应包含 %q：%q", want, result)
		}
	}
}

// 不认识的方法要回 Method not found。
func TestUnknownMethod(t *testing.T) {
	server := newTestServer(t, "")
	results := run(t, server, `{"jsonrpc":"2.0","id":1,"method":"nope"}`)
	failure, ok := results[0]["error"].(map[string]any)
	if !ok {
		t.Fatalf("该回错误，实际 %v", results[0])
	}
	if failure["code"].(float64) != float64(codeMethodNotFound) {
		t.Errorf("该是 Method not found，实际 %v", failure["code"])
	}
}

// 通知没有 id，不该回响应。
func TestNotificationGetsNoResponse(t *testing.T) {
	server := newTestServer(t, "")
	results := run(t, server, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if len(results) != 0 {
		t.Errorf("通知不该有响应，实际 %d 条", len(results))
	}
}

// 解析不了的 JSON 要回错误，但服务要接着跑下一条。
func TestParseErrorDoesNotStopServer(t *testing.T) {
	server := newTestServer(t, "")
	results := run(t, server,
		`{"jsonrpc":"2.0",`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
	)
	if len(results) != 2 {
		t.Fatalf("该回两条，实际 %d 条", len(results))
	}
	if _, ok := results[0]["error"]; !ok {
		t.Errorf("第一条该是解析错误，实际 %v", results[0])
	}
	if _, ok := results[1]["result"]; !ok {
		t.Errorf("第二条该正常，实际 %v", results[1])
	}
}

// 工具调用失败要在结果里标 isError，让模型看得见。
func TestUnknownToolIsReportedAsError(t *testing.T) {
	server := newTestServer(t, "")
	results := run(t, server, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"qmc_nope","arguments":{}}}`)
	result, ok := results[0]["result"].(map[string]any)
	if !ok {
		t.Fatalf("该有 result：%v", results[0])
	}
	if result["isError"] != true {
		t.Errorf("该标 isError，实际 %v", result["isError"])
	}
}

// qmc_configs 给了 key 与 value 时要真的写进 .env。
func TestConfigsWritesEnv(t *testing.T) {
	server := newTestServer(t, "QMC_PLACE_NAME=旧点位\n")
	results := run(t, server, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"qmc_configs","arguments":{"key":"QMC_PLACE_NAME","value":"新园区"}}}`)
	result, ok := results[0]["result"].(map[string]any)
	if !ok {
		t.Fatalf("该有 result：%v", results[0])
	}
	if result["isError"] != false {
		t.Fatalf("不该是错误：%v", result)
	}
	data, err := os.ReadFile(server.cfg.EnvFile)
	if err != nil {
		t.Fatalf("读取 .env 失败: %v", err)
	}
	if !strings.Contains(string(data), "QMC_PLACE_NAME=新园区") {
		t.Errorf(".env 里该写新值：\n%s", data)
	}
}

// 清单外的键要拒绝，不能写进 .env。
func TestConfigsRejectsUnknownKey(t *testing.T) {
	server := newTestServer(t, "QMC_PLACE_NAME=旧点位\n")
	results := run(t, server, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"qmc_configs","arguments":{"key":"QMC_NOPE","value":"1"}}}`)
	result := results[0]["result"].(map[string]any)
	if result["isError"] != true {
		t.Errorf("该报错，实际 %v", result)
	}
	data, _ := os.ReadFile(server.cfg.EnvFile)
	if strings.Contains(string(data), "QMC_NOPE") {
		t.Errorf("不该写进 .env：\n%s", data)
	}
}

// 敏感项要打码，不能明文出现在结果里。
func TestConfigsListMasksSecrets(t *testing.T) {
	server := newTestServer(t, "QMC_PASSWORD=secret-value\n")
	results := run(t, server, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"qmc_configs","arguments":{}}}`)
	result := results[0]["result"].(map[string]any)
	content := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(content, "secret-value") {
		t.Errorf("密码不该明文出现：%q", content)
	}
	if !strings.Contains(content, config.MaskedValue) {
		t.Errorf("该打码：%q", content)
	}
}

// qmc_configs 不给参数时要列出配置项。
func TestConfigsListShowsItems(t *testing.T) {
	server := newTestServer(t, "QMC_PLACE_NAME=示例园区\n")
	results := run(t, server, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"qmc_configs","arguments":{}}}`)
	result := results[0]["result"].(map[string]any)
	if result["isError"] != false {
		t.Fatalf("不该是错误：%v", result)
	}
	content := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(content, "QMC_PLACE_NAME") {
		t.Errorf("该列出配置项：%q", content)
	}
}

// 只给 key 不给 value（或反之）要报错，说明两种模式怎么用。
func TestConfigsRequiresBothKeyAndValue(t *testing.T) {
	server := newTestServer(t, "QMC_PLACE_NAME=旧点位\n")
	cases := []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"qmc_configs","arguments":{"key":"QMC_PLACE_NAME"}}}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"qmc_configs","arguments":{"value":"新园区"}}}`,
	}
	for _, line := range cases {
		results := run(t, server, line)
		result := results[0]["result"].(map[string]any)
		if result["isError"] != true {
			t.Errorf("该报错，实际 %v", result)
			continue
		}
		content := result["content"].([]any)[0].(map[string]any)["text"].(string)
		if !strings.Contains(content, "key") || !strings.Contains(content, "value") {
			t.Errorf("该说明 key 与 value 怎么给：%q", content)
		}
	}
	data, _ := os.ReadFile(server.cfg.EnvFile)
	if strings.Contains(string(data), "新园区") {
		t.Errorf("不该写进 .env：\n%s", data)
	}
}

// 旧工具名要给出改名提示，而不是当成没这个工具。
func TestRetiredToolNameSuggestsNewName(t *testing.T) {
	server := newTestServer(t, "")
	cases := map[string]string{
		"qmc_locations":      "qmc_att_list",
		"qmc_status":         "qmc_att_status",
		"qmc_checkin_status": "qmc_att_status",
		"qmc_checkin":        "qmc_att_checkin",
		"qmc_checkin_list":   "qmc_att_list",
		"qmc_configs_get":    "qmc_configs",
		"qmc_configs_set":    "qmc_configs",
	}
	for old, fresh := range cases {
		text, isError := server.callTool(old, map[string]any{})
		if !isError {
			t.Errorf("调 %s 该是错误", old)
		}
		if !strings.Contains(text, fresh) {
			t.Errorf("调 %s 该提示新名字 %s，实际 %q", old, fresh, text)
		}
	}
}

// 参数透传：改名后 place 与 dry_run 照旧送进签到流程，校验行为不变。
func TestCheckinArgumentsPassThrough(t *testing.T) {
	server := newTestServer(t, "")
	for _, args := range []map[string]any{
		{"place": "示例园区"},
		{"dry_run": true},
		{"place": "示例园区", "dry_run": true},
	} {
		text, isError := server.callTool("qmc_att_checkin", args)
		if !isError {
			t.Fatalf("空配置下不该签到成功：%q", text)
		}
		if strings.Contains(text, "签到参数仅支持") {
			t.Errorf("合法参数不该被判为非法：%q", text)
		}
	}
	// 未知参数仍然被挡住（参数集合没有变）。
	text, isError := server.callTool("qmc_att_checkin", map[string]any{"place_name": "示例园区"})
	if !isError || !strings.Contains(text, "签到参数仅支持") {
		t.Errorf("未知参数该被挡住：%q", text)
	}
}

// 旧工具名不再执行业务：调用只得到改名提示，不会走到签到或查询。
func TestRetiredCheckinToolsHaveNoSideEffects(t *testing.T) {
	server := newTestServer(t, "")
	for _, old := range []string{"qmc_checkin", "qmc_checkin_status", "qmc_checkin_list"} {
		text, isError := server.callTool(old, map[string]any{"place": "示例园区", "dry_run": true})
		if !isError {
			t.Errorf("调旧工具 %s 该是错误", old)
		}
		if !strings.Contains(text, "已改名为") {
			t.Errorf("调 %s 该给出改名提示：%q", old, text)
		}
		for _, business := range []string{"签到成功", "今天的签到记录", "可签到的考勤点"} {
			if strings.Contains(text, business) {
				t.Errorf("调 %s 不该执行业务（出现了 %q）：%q", old, business, text)
			}
		}
	}
}

// 登录缺凭据时要说明缺什么，不能真去撞接口。
func TestLoginWithoutCredentialsExplains(t *testing.T) {
	server := newTestServer(t, "")
	text, isError := server.callTool("qmc_login", map[string]any{})
	if !isError {
		t.Error("缺凭据该是错误")
	}
	if !strings.Contains(text, "QMC_PHONE") || !strings.Contains(text, "QMC_PASSWORD") {
		t.Errorf("该说明缺哪两项：%q", text)
	}
}
