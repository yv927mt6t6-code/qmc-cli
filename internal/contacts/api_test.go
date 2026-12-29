package contacts

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakePoster struct {
	path   string
	body   string
	server *httptest.Server
}

func (p *fakePoster) PostSeal(ctx context.Context, path string, plain string) ([]byte, error) {
	p.path = path
	p.body = plain
	response, err := http.Get(p.server.URL + "/seal")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	return io.ReadAll(response.Body)
}

type fakeGetter struct {
	path   string
	server *httptest.Server
}

func (g *fakeGetter) GetSeal(ctx context.Context, path string) ([]byte, error) {
	g.path = path
	response, err := http.Get(g.server.URL + "/seal")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	return io.ReadAll(response.Body)
}

func TestParseContactsAcceptsStringCodeWrapper(t *testing.T) {
	data := []byte(`{"code":"200","data":[{"userId":"demo-contact","userName":"李四","nickname":"朋友李四","headPhoto":"","accountState":1}]}`)
	result, err := parseContacts(data)
	if err != nil {
		t.Fatalf("联系人解析失败: %v", err)
	}
	if len(result) != 1 {
		t.Fatalf("应解析 1 条联系人，实际 %d", len(result))
	}
	if result[0].ContactID != "demo-contact" || result[0].UserName != "李四" {
		t.Fatalf("联系人字段不符合: %+v", result[0])
	}
}

func TestFetchChildDepartmentsUsesIdentifier(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":"200","data":{"departmentList":[{"id":"demo-child","departmentName":"示例子部门"}],"departUserList":{"userList":[{"userId":"demo-user","userName":"成员","departmentName":"示例子部门"}],"hasNext":false}}}`))
	}))
	defer server.Close()
	getter := &fakeGetter{server: server}
	departments, members, err := FetchChildDepartments(t.Context(), getter, "demo parent")
	if err != nil || len(departments) != 1 || departments[0].DepartmentID != "demo-child" || departments[0].ParentID != "demo parent" {
		t.Fatalf("部门解析不符合: %+v err=%v", departments, err)
	}
	if getter.path != ChildDepartPath+"?deptId=demo+parent" {
		t.Fatalf("部门路径不符合: %q", getter.path)
	}
	if len(members) != 1 || members[0].UserID != "demo-user" || members[0].DepartmentID != "demo parent" {
		t.Fatalf("部门成员解析不符合: %+v", members)
	}
}

func TestFetchChildDepartmentsRejectsUnfinishedMemberPage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":"200","data":{"departmentList":[],"departUserList":{"userList":[],"hasNext":true}}}`))
	}))
	defer server.Close()
	getter := &fakeGetter{server: server}
	if _, _, err := FetchChildDepartments(t.Context(), getter, "demo-parent"); err == nil {
		t.Fatal("应识别未完成的成员分页")
	}
}

func TestParseContactsRejectsNonSuccessCode(t *testing.T) {
	if _, err := parseContacts([]byte(`{"code":500,"data":[]}`)); err == nil {
		t.Fatal("非成功 code 应报错")
	}
}

// 19 位纯数字的 contactId 缺 pageType 时服务端直接回 HTTP 500，
// 所以请求明文里必须带 pageType（键名小写驼峰，值固定 "1"）。
func TestFetchUserDetailSendsPageType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"code":200,"data":{"userId":"demo-contact","userName":"张三","phone":"13800000001","phoneNumber":"","loginId":"demo-login"}}`))
	}))
	defer server.Close()
	poster := &fakePoster{server: server}
	detail, err := FetchUserDetail(t.Context(), poster, "1234567890123456789", "demo-org", "demo-self")
	if err != nil {
		t.Fatalf("联系人详情获取失败: %v", err)
	}
	if poster.path != UserDetailPath {
		t.Fatalf("详情路径不符合: %q", poster.path)
	}
	if !strings.Contains(poster.body, `"pageType":"1"`) {
		t.Fatalf("请求明文应带 pageType: %q", poster.body)
	}
	if detail.Phone != "13800000001" {
		t.Fatalf("详情字段解析不符合: %+v", detail)
	}
}

func TestPreserveNumericIDs(test *testing.T) {
	items, err := parseContacts([]byte(`{"code":200,"data":[{"userId":1000000000000000001,"relation":1,"mute":1},{"userId":1000000000000000002}]}`))
	if err != nil || len(items) != 2 || items[0].ContactID != "1000000000000000001" || items[1].ContactID != "1000000000000000002" || items[0].Relation != 1 || !items[0].Mute {
		test.Fatal("长数字用户 ID 必须精确保留")
	}
}
