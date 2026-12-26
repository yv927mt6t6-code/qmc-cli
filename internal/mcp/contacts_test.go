package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"strings"
	"testing"
)

// contactsFixture 造一份占位联系人数据（走 contacts 包的现有 helper），
// 让测试与 CLI 侧保持同一套样例。
func contactsFixture(t *testing.T) *Server {
	t.Helper()
	envFile := filepath.Join(t.TempDir(), ".env")
	store, err := contacts.OpenStore(envFile)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer store.Close()

	people := []contacts.Contact{
		{ContactID: "u-1", UserName: "张三", ContactName: "同事张三", PhoneNumber: "13800000001"},
		{ContactID: "u-2", UserName: "李四", ContactName: "同事李四", PhoneNumber: "13800000002"},
		{ContactID: "u-3", UserName: "王五", ContactName: "同事王五", PhoneNumber: "13900000003"},
	}
	departments := []contacts.Department{
		{DepartmentID: "d-root", DepartmentName: "示例公司"},
		{DepartmentID: "d-tech", ParentID: "d-root", DepartmentName: "技术部"},
		{DepartmentID: "d-platform", ParentID: "d-tech", DepartmentName: "平台组"},
		{DepartmentID: "d-admin", ParentID: "d-root", DepartmentName: "行政部"},
	}
	memberships := map[string][]contacts.Membership{
		"u-1": {
			{DepartmentID: "d-tech", DepartmentName: "技术部"},
			{DepartmentID: "d-platform", DepartmentName: "平台组"},
		},
		"u-2": {{DepartmentID: "d-platform", DepartmentName: "平台组"}},
		"u-3": {{DepartmentID: "d-admin", DepartmentName: "行政部"}},
	}
	if err := store.ReplaceAll(people, departments, memberships); err != nil {
		t.Fatalf("写入占位数据失败: %v", err)
	}
	server := newTestServer(t, "")
	server.cfg.EnvFile = envFile
	return server
}

// 定义里要有 qmc_contacts：参数是 department / search / lookup_phone / recursive / refresh / show_phone。
func TestContactsToolDefinition(t *testing.T) {
	found := false
	for _, item := range toolDefinitions(false) {
		if item["name"] != "qmc_contacts" {
			continue
		}
		found = true
		schema, _ := item["inputSchema"].(map[string]any)
		properties, _ := schema["properties"].(map[string]any)
		for _, key := range []string{"department", "search", "lookup_phone", "recursive", "refresh", "show_phone"} {
			if _, ok := properties[key]; !ok {
				t.Errorf("qmc_contacts 缺参数 %s：%v", key, properties)
			}
		}
		if required, _ := schema["required"].([]string); len(required) > 0 {
			t.Errorf("qmc_contacts 的参数都可省略，不该有 required：%v", required)
		}
	}
	if !found {
		t.Fatal("tools/list 里该有 qmc_contacts")
	}
}

// 无参数时返回部门树：结构化 JSON，键名稳定。
func TestContactsToolReturnsTree(t *testing.T) {
	server := contactsFixture(t)
	text, isError := server.callTool("qmc_contacts", map[string]any{})
	if isError {
		t.Fatalf("树查询不该报错：%q", text)
	}
	var parsed struct {
		Mode string `json:"mode"`
		Tree []struct {
			Name       string `json:"name"`
			TotalCount int    `json:"totalCount"`
			Children   []struct {
				Name string `json:"name"`
			} `json:"children"`
		} `json:"tree"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("结果该是合法 JSON：%v（%q）", err, text)
	}
	if parsed.Mode != "tree" || len(parsed.Tree) != 1 || parsed.Tree[0].Name != "示例公司" {
		t.Fatalf("树不对：%+v", parsed)
	}
	if len(parsed.Tree[0].Children) != 2 {
		t.Fatalf("根部门该有两个子部门：%+v", parsed.Tree[0])
	}
}

// department 模式返回人：recursive 带上子部门，手机号默认打码。
func TestContactsToolReturnsDepartmentPeople(t *testing.T) {
	server := contactsFixture(t)
	text, isError := server.callTool("qmc_contacts", map[string]any{
		"department": "技术部",
		"recursive":  true,
	})
	if isError {
		t.Fatalf("部门查询不该报错：%q", text)
	}
	var parsed struct {
		Mode       string `json:"mode"`
		Department struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"department"`
		People []struct {
			UserName string `json:"userName"`
			Phone    string `json:"phone"`
		} `json:"people"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("结果该是合法 JSON：%v（%q）", err, text)
	}
	if parsed.Mode != "department" || parsed.Department.ID != "d-tech" {
		t.Fatalf("部门信息不对：%+v", parsed)
	}
	if len(parsed.People) != 2 {
		t.Fatalf("含子部门该有两个人：%+v", parsed)
	}
	if parsed.People[0].Phone != "138****0001" {
		t.Fatalf("手机号默认该打码：%+v", parsed.People[0])
	}
}

// 模糊匹配到多个部门时返回候选列表，不下发人。
func TestContactsToolAmbiguousDepartmentListsCandidates(t *testing.T) {
	server := contactsFixture(t)
	text, isError := server.callTool("qmc_contacts", map[string]any{"department": "部"})
	if !isError {
		t.Fatalf("多个候选该让模型确认：%q", text)
	}
	// MCP 的错误文本是给模型看的自然语言，候选 JSON 跟在下一行；测试取那一段解析。
	_, encoded, _ := strings.Cut(text, "\n")
	var parsed struct {
		Matches []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"matches"`
		People []map[string]any `json:"people"`
	}
	if err := json.Unmarshal([]byte(encoded), &parsed); err != nil {
		t.Fatalf("候选结果该是合法 JSON：%v（%q）", err, text)
	}
	if len(parsed.Matches) != 2 {
		t.Fatalf("该列出候选部门：%+v", parsed)
	}
	if len(parsed.People) != 0 {
		t.Fatalf("候选模式下不该下发人：%v", parsed.People)
	}
}

// search 按手机号搜人，show_phone 为真才给完整的。
func TestContactsToolSearchPeople(t *testing.T) {
	server := contactsFixture(t)
	text, isError := server.callTool("qmc_contacts", map[string]any{"search": "13900000003"})
	if isError {
		t.Fatalf("搜人不该报错：%q", text)
	}
	var parsed struct {
		Mode   string `json:"mode"`
		People []struct {
			UserName string `json:"userName"`
			Phone    string `json:"phone"`
		} `json:"people"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("结果该是合法 JSON：%v（%q）", err, text)
	}
	if parsed.Mode != "search" || len(parsed.People) != 1 || parsed.People[0].Phone != "139****0003" {
		t.Fatalf("搜人结果不对：%+v", parsed)
	}

	text, isError = server.callTool("qmc_contacts", map[string]any{
		"search":     "13900000003",
		"show_phone": true,
	})
	if isError {
		t.Fatalf("搜人不该报错：%q", text)
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("结果该是合法 JSON：%v", err)
	}
	if parsed.People[0].Phone != "13900000003" {
		t.Fatalf("show_phone 该给完整手机号：%+v", parsed.People[0])
	}
}

// refresh 走注入的假同步：不联网，也要把刷新计数带出来。
func TestContactsToolRefreshUsesInjectedSync(t *testing.T) {
	server := contactsFixture(t)
	original := contactSync
	contactSync = func(*config.Config) (contacts.SyncResult, error) {
		return contacts.SyncResult{ContactCount: 3, DepartmentCount: 4, MemberCount: 3}, nil
	}
	t.Cleanup(func() { contactSync = original })

	text, isError := server.callTool("qmc_contacts", map[string]any{"refresh": true})
	if isError {
		t.Fatalf("刷新不该报错：%q", text)
	}
	var parsed struct {
		Refreshed bool `json:"refreshed"`
		Refresh   struct {
			Contacts    int `json:"contacts"`
			Departments int `json:"departments"`
			Members     int `json:"members"`
		} `json:"refresh"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("结果该是合法 JSON：%v（%q）", err, text)
	}
	if !parsed.Refreshed || parsed.Refresh.Contacts != 3 {
		t.Fatalf("刷新计数不对：%+v", parsed)
	}
}

// refresh 失败时把服务端错误带出来，不能假装查询成功。
func TestContactsToolRefreshFailureIsError(t *testing.T) {
	server := contactsFixture(t)
	original := contactSync
	contactSync = func(*config.Config) (contacts.SyncResult, error) {
		return contacts.SyncResult{}, errors.New("占位网络错误")
	}
	t.Cleanup(func() { contactSync = original })

	text, isError := server.callTool("qmc_contacts", map[string]any{"refresh": true})
	if !isError || !strings.Contains(text, "刷新联系人失败") || !strings.Contains(text, "占位网络错误") {
		t.Fatalf("刷新失败该报错：%q（isError=%v）", text, isError)
	}
}

// lookup_phone 必须真的传到查询层：命中时 found 为真、people 里就是那个人。
func TestContactsToolLookupPhoneHit(t *testing.T) {
	server := contactsFixture(t)
	text, isError := server.callTool("qmc_contacts", map[string]any{"lookup_phone": "13900000003"})
	if isError {
		t.Fatalf("精确反查不该报错：%q", text)
	}
	var parsed struct {
		Mode      string `json:"mode"`
		MatchKind string `json:"matchKind"`
		Found     bool   `json:"found"`
		People    []struct {
			UserName string `json:"userName"`
			Phone    string `json:"phone"`
		} `json:"people"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("结果该是合法 JSON：%v（%q）", err, text)
	}
	if parsed.Mode != "lookup_phone" || !parsed.Found || len(parsed.People) != 1 {
		t.Fatalf("精确反查结果不对：%+v", parsed)
	}
	if parsed.People[0].UserName != "王五" || parsed.People[0].Phone != "139****0003" {
		t.Fatalf("命中的人不对（手机号默认打码）：%+v", parsed.People[0])
	}
}

// lookup_phone 没命中：found 为假、people 是空数组，并带一句明确提示。
func TestContactsToolLookupPhoneMiss(t *testing.T) {
	server := contactsFixture(t)
	text, isError := server.callTool("qmc_contacts", map[string]any{"lookup_phone": "13700000000"})
	if isError {
		t.Fatalf("没命中不是查询失败：%q", text)
	}
	var parsed struct {
		Mode   string           `json:"mode"`
		Found  bool             `json:"found"`
		Hint   string           `json:"hint"`
		People []map[string]any `json:"people"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("结果该是合法 JSON：%v（%q）", err, text)
	}
	if parsed.Mode != "lookup_phone" || parsed.Found {
		t.Fatalf("没命中时 found 该是 false：%+v", parsed)
	}
	if parsed.People == nil || len(parsed.People) != 0 {
		t.Fatalf("没命中时 people 该是空数组：%v", parsed.People)
	}
	if parsed.Hint == "" {
		t.Fatalf("没命中时该给提示：%+v", parsed)
	}
}

// 精确性：号码片段一律不命中。
func TestContactsToolLookupPhoneRejectsFragments(t *testing.T) {
	server := contactsFixture(t)
	for _, needle := range []string{"1390000000", "1390000"} {
		text, isError := server.callTool("qmc_contacts", map[string]any{"lookup_phone": needle})
		if isError {
			t.Fatalf("片段反查不该报错：%q", text)
		}
		var parsed struct {
			Found  bool             `json:"found"`
			People []map[string]any `json:"people"`
		}
		if err := json.Unmarshal([]byte(text), &parsed); err != nil {
			t.Fatalf("结果该是合法 JSON：%v（%q）", err, text)
		}
		if parsed.Found || len(parsed.People) != 0 {
			t.Errorf("%q 只是片段，不该命中：%+v", needle, parsed)
		}
	}
}

// lookup_phone 与 search / department 互斥：同时给要报错。
func TestContactsToolLookupPhoneRejectsConflictingParams(t *testing.T) {
	server := contactsFixture(t)
	text, isError := server.callTool("qmc_contacts", map[string]any{
		"lookup_phone": "13900000003",
		"search":       "王五",
	})
	if !isError || !strings.Contains(text, "不能一起用") {
		t.Fatalf("lookup_phone 与 search 同时给该报错：%q（isError=%v）", text, isError)
	}
	text, isError = server.callTool("qmc_contacts", map[string]any{
		"lookup_phone": "13900000003",
		"department":   "技术部",
	})
	if !isError || !strings.Contains(text, "不能一起用") {
		t.Fatalf("lookup_phone 与 department 同时给该报错：%q（isError=%v）", text, isError)
	}
}

func TestMCPPhoneModes(test *testing.T) {
	server := contactsFixture(test)
	store, err := contacts.OpenStore(server.cfg.EnvFile)
	if err != nil {
		test.Fatal(err)
	}
	if err := store.ReplaceAll([]contacts.Contact{{ContactID: "new", UserName: "示例甲"}, {ContactID: "other", UserName: "其他"}}, nil, nil); err != nil {
		test.Fatal(err)
	}
	if err := store.Close(); err != nil {
		test.Fatal(err)
	}
	read := func() []byte {
		data, err := os.ReadFile(contacts.DataPath(server.cfg.EnvFile))
		if err != nil {
			test.Fatal(err)
		}
		return data
	}
	before := read()
	server.loginForToken = func(*config.Config) (string, error) {
		test.Fatal("补号不应触发全量登录同步")
		return "", nil
	}
	original := contactSync
	defer func() { contactSync = original }()
	contactSync = func(*config.Config) (contacts.SyncResult, error) {
		test.Fatal("不应刷新")
		return contacts.SyncResult{}, nil
	}
	prepared, calls := 0, 0
	server.prepareDetails = func(*config.Config) (contacts.FetchUserDetailFunc, error) {
		prepared++
		return func(id string) (*contacts.UserDetail, error) {
			calls++
			if id != "new" {
				test.Fatal("不得扩大查询范围")
			}
			return &contacts.UserDetail{UserID: id, Phone: "13800000011"}, nil
		}, nil
	}
	query := func(args map[string]any) string {
		result, failed := server.callTool("qmc_contacts", args)
		if failed {
			test.Fatal("查询失败")
		}
		return result
	}
	args := map[string]any{"search": "示例甲", "show_phone": true}
	query(args)
	server.cfg.OwnContactID = "self"
	query(map[string]any{"search": "示例甲"})
	query(map[string]any{"show_phone": true})
	query(map[string]any{"lookup_phone": "13800000011", "show_phone": true})
	server.readOnly = true
	if _, failed := server.callTool("qmc_contacts", map[string]any{"refresh": true, "show_phone": true}); !failed {
		test.Fatal("只读必须拒绝刷新")
	}
	if strings.Contains(query(args), "13800000011") || prepared != 0 || !bytes.Equal(before, read()) {
		test.Fatal("本地和只读查询不应登录、补号或写库")
	}
	server.readOnly = false
	if !strings.Contains(query(args), "13800000011") || prepared != 1 || calls != 1 {
		test.Fatal("普通模式应按需补号")
	}
	after := read()
	server.readOnly = true
	if !strings.Contains(query(args), "13800000011") || !strings.Contains(query(map[string]any{"search": "示例甲"}), "138****0011") || prepared != 1 || calls != 1 || !bytes.Equal(after, read()) {
		test.Fatal("只读模式仅可读取缓存，并遵守打码参数")
	}
}
