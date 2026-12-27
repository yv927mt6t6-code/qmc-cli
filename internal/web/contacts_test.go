package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

func getContacts(test *testing.T, server *Server) *httptest.ResponseRecorder {
	test.Helper()
	request, err := http.NewRequest(http.MethodGet, "/api/contacts?show_phone=true&refresh=true", nil)
	if err != nil {
		test.Fatal(err)
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Header().Get("Cache-Control") != "no-store" {
		test.Fatal("通讯录响应不应被缓存")
	}
	return response
}

func TestContactsDirectory(test *testing.T) {
	cfg := testConfig(test, "")
	store, err := contacts.OpenStore(cfg.EnvFile)
	if err != nil {
		test.Fatal(err)
	}
	defer store.Close()
	people := []contacts.Contact{{ContactID: "u-1", UserName: "张三", PhoneNumber: "13800000001"}}
	departments := []contacts.Department{
		{DepartmentID: "d-root", DepartmentName: "示例公司"},
		{DepartmentID: "d-team", ParentID: "d-root", DepartmentName: "示例小组"},
	}
	members := map[string][]contacts.Membership{
		"u-1": {{DepartmentID: "d-root"}, {DepartmentID: "d-team"}},
	}
	if err := store.ReplaceAll(people, departments, members); err != nil {
		test.Fatal(err)
	}
	server := NewServer(cfg, "test")
	response := getContacts(test, server)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), people[0].PhoneNumber) {
		test.Fatal("应成功返回脱敏通讯录")
	}
	type node struct {
		ID          string
		Name        string
		DirectCount int
		TotalCount  int
		Children    []node
	}
	var result struct {
		Counts map[string]int
		Tree   []node
		People []struct {
			ID          string
			UserName    string
			Phone       string
			Departments []node
		}
	}
	if err := json.Unmarshal([]byte(response.Body.String()), &result); err != nil {
		test.Fatal(err)
	}
	if result.Counts["contacts"] != 1 || result.Counts["departments"] != 2 || result.Counts["members"] != 2 {
		test.Fatalf("通讯录计数不对：%v", result.Counts)
	}
	if len(result.Tree) != 1 || len(result.Tree[0].Children) != 1 || len(result.People) != 1 {
		test.Fatal("应返回一棵父子部门树和一名联系人")
	}
	root := result.Tree[0]
	child := root.Children[0]
	if root.ID != "d-root" || root.TotalCount != 1 || child.ID != "d-team" || child.Name != "示例小组" || child.DirectCount != 1 {
		test.Fatalf("部门树或人数不对：%+v", root)
	}
	person := result.People[0]
	if person.ID != "u-1" || person.UserName != "张三" || person.Phone != "138****0001" {
		test.Fatal("联系人字段或手机号打码不对")
	}
	seen := map[string]bool{}
	for _, department := range person.Departments {
		seen[department.ID] = true
	}
	if len(person.Departments) != 2 || !seen[root.ID] || !seen[child.ID] {
		test.Fatal("一个人应保留多个部门归属")
	}
	if code, _ := postJSONToMux(test, server.Handler(), "/api/contacts", "{}"); code != http.StatusMethodNotAllowed {
		test.Fatalf("通讯录不应允许 POST，实际状态码 %d", code)
	}
}

func TestContactsMissingAndInvalidDatabase(test *testing.T) {
	cfg := testConfig(test, "")
	server := NewServer(cfg, "test")
	path := contacts.DataPath(cfg.EnvFile)
	missing := getContacts(test, server)
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), "qmc contacts --refresh") {
		test.Fatal("未同步时应返回 404 并给出同步指引")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		test.Fatal("只读查询不应创建数据库")
	}
	if err := os.WriteFile(path, []byte("invalid database"), 0o600); err != nil {
		test.Fatal(err)
	}
	failure := getContacts(test, server)
	if failure.Code != http.StatusInternalServerError || strings.Contains(failure.Body.String(), "contacts.data") || strings.Contains(failure.Body.String(), "SQL") {
		test.Fatal("数据库不可读时应返回 500，且不暴露内部错误细节")
	}
}

func TestWebPhoneOnDemand(test *testing.T) {
	cfg := testConfig(test, "")
	store, err := contacts.OpenStore(cfg.EnvFile)
	if err != nil {
		test.Fatal(err)
	}
	defer store.Close()
	if err := store.ReplaceAll([]contacts.Contact{{ContactID: "new", UserName: "示例甲"}, {ContactID: "known", PhoneNumber: "13800000012"}}, nil, nil); err != nil {
		test.Fatal(err)
	}
	server := NewServer(cfg, "test")
	prepared, calls := 0, 0
	server.prepareDetails = func(*config.Config) (contacts.FetchUserDetailFunc, error) {
		prepared++
		return func(id string) (*contacts.UserDetail, error) {
			calls++
			if id != "new" {
				test.Fatal("不应查已有号码")
			}
			return &contacts.UserDetail{UserID: id, Phone: "13800000011"}, nil
		}, nil
	}
	getDirectory := func(query string) string {
		request, err := http.NewRequest(http.MethodGet, "/api/contacts"+query, nil)
		if err != nil {
			test.Fatal(err)
		}
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			test.Fatal("目录查询失败")
		}
		return response.Body.String()
	}
	if !strings.Contains(getDirectory("?show_phone=true"), "138****0012") {
		test.Fatal("缺本人 ID 时仍须打码")
	}
	cfg.OwnContactID = "self"
	if !strings.Contains(getDirectory(""), "138****0012") || prepared != 0 {
		test.Fatal("默认查目录不登录")
	}
	for range 2 {
		body := getDirectory("?show_phone=true")
		if !strings.Contains(body, "13800000011") || !strings.Contains(body, "13800000012") || calls != 1 || prepared != 1 {
			test.Fatal("显式显示时仅补缺失号码并缓存")
		}
	}
	if !strings.Contains(getDirectory(""), "138****0011") {
		test.Fatal("缓存号码默认仍打码")
	}
}
