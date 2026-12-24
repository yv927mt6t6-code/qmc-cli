package contacts

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakePoster struct {
	path   string
	body   string
	server *httptest.Server
}

func (p *fakePoster) PostSeal(path string, plain string) ([]byte, error) {
	p.path = path
	p.body = plain
	response, err := http.Get(p.server.URL + "/seal")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	buffer := make([]byte, 4096)
	read, _ := response.Body.Read(buffer)
	return buffer[:read], nil
}

type fakeGetter struct {
	path   string
	server *httptest.Server
}

func (g *fakeGetter) GetSeal(path string) ([]byte, error) {
	g.path = path
	response, err := http.Get(g.server.URL + "/seal")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	buffer := make([]byte, 4096)
	read, _ := response.Body.Read(buffer)
	return buffer[:read], nil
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
	departments, members, err := FetchChildDepartments(getter, "demo parent")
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
	if _, _, err := FetchChildDepartments(getter, "demo-parent"); err == nil {
		t.Fatal("应识别未完成的成员分页")
	}
}

func TestParseContactsRejectsNonSuccessCode(t *testing.T) {
	if _, err := parseContacts([]byte(`{"code":500,"data":[]}`)); err == nil {
		t.Fatal("非成功 code 应报错")
	}
}
