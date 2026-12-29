package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"qmc-attendance/internal/api"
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

func phoneServer(t *testing.T) *Server {
	t.Helper()
	cfg := testConfig(t, "QMC_PHONE=13800000000\nQMC_OWN_CONTACT_ID=self\nQMC_ORG_ID=org\n")
	store, err := contacts.OpenStore(cfg.ContactPath())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	people := []contacts.Contact{
		{ContactID: "self", UserName: "张三", PhoneNumber: cfg.Phone},
		{ContactID: "known", UserName: "李四", PhoneNumber: "13800000012"},
		{ContactID: "new", UserName: "王五"},
		{ContactID: "hidden", UserName: "示例甲"},
		{ContactID: "empty", UserName: "示例乙"},
		{ContactID: "retry", UserName: "示例丙"},
		{ContactID: "outside"},
		{ContactID: "protected", EncryptFlag: true},
		{ContactID: "masked", PhoneNumber: "138****0012"},
	}
	departments := []contacts.Department{{DepartmentID: "org", DepartmentName: "示例公司"}, {DepartmentID: "team", ParentID: "org", DepartmentName: "示例小组"}}
	members := map[string][]contacts.Membership{}
	for _, person := range people {
		if person.ContactID != "outside" {
			members[person.ContactID] = []contacts.Membership{{DepartmentID: "team"}}
		}
	}
	members["self"] = []contacts.Membership{{DepartmentID: "org"}}
	if err := store.ReplaceAll(people, departments, members); err != nil {
		t.Fatal(err)
	}
	return NewServer(cfg, "test")
}

func directoryKey(t *testing.T, s *Server) string {
	t.Helper()
	response := getContacts(t, s)
	var result struct{ Scope string }
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Scope == "" || strings.Contains(response.Body.String(), "138000000") {
		t.Fatal("列表必须绑定账号并始终脱敏")
	}
	return result.Scope
}

func phoneAction(t *testing.T, s *Server, key, id, action string, status int) string {
	t.Helper()
	body, _ := json.Marshal(phoneRequest{Scope: key, ID: id, Action: action})
	req := httptest.NewRequest(http.MethodPost, "/api/contacts/phone", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if res.Code != status || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s %s 状态码 %d，期望 %d 或响应允许缓存", id, action, res.Code, status)
	}
	if (status != 200 || action != "reveal") && strings.Contains(res.Body.String(), "138000000") {
		t.Fatal("未授权操作泄露号码")
	}
	return res.Body.String()
}

func TestWebPhoneOnDemand(t *testing.T) {
	s := phoneServer(t)
	calls := 0
	s.prepareDetails = func(_ context.Context, cfg *config.Config) (contacts.FetchUserDetailFunc, error) {
		calls++
		return func(id string) (*contacts.UserDetail, error) {
			if id != "new" {
				t.Fatal("只允许获取选中联系人")
			}
			return &contacts.UserDetail{UserID: id, OrgID: "org", PhoneNumber: "13800000011"}, nil
		}, nil
	}
	key := directoryKey(t, s)
	for _, id := range []string{"outside", "unknown", "protected"} {
		for _, action := range []string{"fetch", "reveal"} {
			checkPhoneError(t, phoneAction(t, s, key, id, action, 403), "本地身份或通讯录校验未通过")
		}
	}
	for _, id := range []string{"new", "masked"} {
		checkPhoneError(t, phoneAction(t, s, key, id, "reveal", 403), "本地缓存中没有完整手机号")
	}
	phoneAction(t, s, key, "known", "fetch", 200)
	if calls != 0 {
		t.Fatal("不应自动获取")
	}
	for range 2 {
		if !strings.Contains(phoneAction(t, s, key, "new", "fetch", 200), "138****0011") || calls != 1 {
			t.Fatal("单人获取应脱敏并复用缓存")
		}
	}
	if !strings.Contains(getContacts(t, s).Body.String(), "138****0011") {
		t.Fatal("缓存未生效")
	}
	body := phoneAction(t, s, key, "new", "reveal", 200)
	if !strings.Contains(body, "13800000011") || strings.Contains(body, "13800000012") {
		t.Fatal("只能显示选中号码")
	}
	for _, body := range []string{`{}`, `{"action":"fetch","id":"new","org":"org"}`, `{"action":"all","id":"new"}`} {
		if code, _ := postJSONToMux(t, s.Handler(), "/api/contacts/phone", body); code != 400 {
			t.Fatal("应拒绝无效请求")
		}
	}
	cfg := s.cfg.Load().Clone()
	cfg.OwnContactID = "known"
	s.cfg.Store(cfg)
	checkPhoneError(t, phoneAction(t, s, directoryKey(t, s), "known", "reveal", 403), "本地身份或通讯录校验未通过")
	cfg = cfg.Clone()
	cfg.OwnContactID = ""
	s.cfg.Store(cfg)
	phoneAction(t, s, key, "known", "reveal", 409)
	phoneAction(t, s, directoryKey(t, s), "known", "reveal", 403)
	cfg = cfg.Clone()
	cfg.OwnContactID = "self"
	cfg.OrgID = "other"
	s.cfg.Store(cfg)
	phoneAction(t, s, directoryKey(t, s), "known", "reveal", 403)
}

func TestWebPhoneDetailPriority(t *testing.T) {
	const want = "13800000011"
	for _, tc := range []struct {
		name   string
		detail contacts.UserDetail
	}{
		{"缺省标记", contacts.UserDetail{Phone: want}},
		{"加密标记且首选号码可用", contacts.UserDetail{EncryptFlag: true, Phone: want, PhoneNumber: "13800000022"}},
		{"加密标记且备用号码可用", contacts.UserDetail{EncryptFlag: true, PhoneNumber: want}},
		{"隐藏标记且有号码", contacts.UserDetail{HidePhone: "1", Phone: want}},
		{"同时提供脱敏和完整号码", contacts.UserDetail{HidePhone: "138****0011", Phone: want}},
		{"两种标记且有备用号码", contacts.UserDetail{EncryptFlag: true, HidePhone: "1", Phone: " ", PhoneNumber: " " + want + " "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := phoneServer(t)
			key := directoryKey(t, s)
			calls := 0
			s.prepareDetails = func(context.Context, *config.Config) (contacts.FetchUserDetailFunc, error) {
				return func(id string) (*contacts.UserDetail, error) {
					calls++
					detail := tc.detail
					detail.UserID, detail.OrgID = id, "org"
					return &detail, nil
				}, nil
			}
			for range 2 {
				body := phoneAction(t, s, key, "new", "fetch", 200)
				if !strings.Contains(body, contacts.MaskPhone(want)) || calls != 1 {
					t.Fatal("应按顺序选取号码、脱敏并复用缓存")
				}
			}
			directoryKey(t, s)
			body := phoneAction(t, s, key, "new", "reveal", 200)
			if !strings.Contains(body, want) || calls != 1 {
				t.Fatal("显式查看应返回已缓存的选中号码")
			}
		})
	}
}

func checkPhoneError(t *testing.T, body, want string) {
	t.Helper()
	var result map[string]string
	if json.Unmarshal([]byte(body), &result) != nil || len(result) != 1 || result["error"] != want {
		t.Errorf("手机号操作应仅返回提示「%s」", want)
	}
}

func TestWebPhonePrivacy(t *testing.T) {
	s := phoneServer(t)
	key := directoryKey(t, s)
	for _, tc := range []struct {
		detail *contacts.UserDetail
		err    error
		status int
		want   string
	}{
		{nil, errors.New("13800000011"), 502, "获取手机号失败，请稍后重试"},
		{nil, contacts.ErrDetailForbidden, 403, "服务端拒绝了手机号查询请求"},
		{nil, api.ErrSealForbidden, 403, "服务端拒绝了手机号查询请求"},
		{&contacts.UserDetail{UserID: "new", OrgID: "org"}, nil, 404, "该联系人未提供手机号"},
		{&contacts.UserDetail{UserID: "new", OrgID: "org", HidePhone: "1"}, nil, 403, "联系人详情带有隐藏标记，无法显示手机号"},
		{&contacts.UserDetail{UserID: "new", OrgID: "org", HidePhone: "138****0011"}, nil, 403, "返回的手机号已脱敏"},
		{&contacts.UserDetail{UserID: "new", OrgID: "org", PhoneNumber: "138****0011"}, nil, 403, "返回的手机号已脱敏"},
		{&contacts.UserDetail{UserID: "new", OrgID: "org", EncryptFlag: true, Phone: "138****0011"}, nil, 403, "返回的手机号已脱敏"},
		{&contacts.UserDetail{UserID: "new", OrgID: "org", EncryptFlag: true}, nil, 403, "详情含加密标记，暂无法确认手机号是否可显示"},
		{&contacts.UserDetail{UserID: "new", OrgID: "org", EncryptFlag: true, Phone: "opaque-value"}, nil, 403, "详情含加密标记，暂无法确认手机号是否可显示"},
		{&contacts.UserDetail{UserID: "new", OrgID: "org", Phone: "opaque-value"}, nil, 403, "返回的手机号格式无法识别"},
		{&contacts.UserDetail{UserID: "new", OrgID: "org", EncryptFlag: true, Phone: "13800000011"}, contacts.ErrDetailForbidden, 403, "服务端拒绝了手机号查询请求"},
		{&contacts.UserDetail{UserID: "new", Phone: "13800000011"}, nil, 403, "联系人详情不完整，无法核对身份"},
		{&contacts.UserDetail{OrgID: "org", Phone: "13800000011"}, nil, 403, "联系人详情不完整，无法核对身份"},
		{&contacts.UserDetail{UserID: "new", OrgID: "other", Phone: "13800000011"}, nil, 403, "联系人详情与当前通讯录不匹配"},
		{&contacts.UserDetail{UserID: "other", OrgID: "org", Phone: "13800000011"}, nil, 403, "联系人详情与当前通讯录不匹配"},
	} {
		s.prepareDetails = func(context.Context, *config.Config) (contacts.FetchUserDetailFunc, error) {
			return func(string) (*contacts.UserDetail, error) { return tc.detail, tc.err }, nil
		}
		checkPhoneError(t, phoneAction(t, s, key, "new", "fetch", tc.status), tc.want)
		phoneAction(t, s, key, "new", "reveal", 403)
	}
	s.prepareDetails = func(context.Context, *config.Config) (contacts.FetchUserDetailFunc, error) {
		return func(string) (*contacts.UserDetail, error) {
			if err := s.cfg.Load().Clone().Apply(map[string]string{"QMC_PHONE": "13800000002"}, nil); err != nil {
				t.Fatal(err)
			}
			return &contacts.UserDetail{UserID: "new", OrgID: "org", Phone: "13800000011"}, nil
		}, nil
	}
	phoneAction(t, s, key, "new", "fetch", 409)
	phoneAction(t, s, key, "known", "reveal", 409)
	if _, err := os.Stat(contacts.DataPath(s.cfg.Load().ContactPath())); !os.IsNotExist(err) {
		t.Fatal("不应写入新账号")
	}
}

func TestWebPhoneRejectsCrossOrigin(t *testing.T) {
	s := phoneServer(t)
	body, _ := json.Marshal(phoneRequest{Scope: directoryKey(t, s), ID: "known", Action: "reveal"})
	req := httptest.NewRequest(http.MethodPost, "/api/contacts/phone", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusForbidden || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("应拒绝跨站显示号码并禁止缓存")
	}
}
