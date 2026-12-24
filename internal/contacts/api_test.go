package contacts

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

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
	return io.ReadAll(response.Body)
}

func TestFetchContactsUsesListEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":"200","data":[{"contactId":"demo-contact","userName":"李四"}]}`))
	}))
	defer server.Close()
	getter := &fakeGetter{server: server}
	contacts, err := FetchContacts(getter)
	if err != nil {
		t.Fatalf("fetch contacts: %v", err)
	}
	if getter.path != ListPath || len(contacts) != 1 || contacts[0].ContactID != "demo-contact" {
		t.Fatalf("unexpected contact fetch: path=%q contacts=%+v", getter.path, contacts)
	}
}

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

func TestParseContactsAcceptsStringCodeWrapper(t *testing.T) {
	data := []byte(`{"code":"200","data":[{"contactId":"demo-contact","userName":"李四","contactName":"朋友李四","phoneNumber":"13900000000","relation":1,"source":2,"mute":false,"pinned":0,"encryptFlag":true}]}`)
	result, err := parseContacts(data)
	if err != nil {
		t.Fatalf("联系人解析失败: %v", err)
	}
	if len(result) != 1 {
		t.Fatalf("应解析 1 条联系人，实际 %d", len(result))
	}
	if result[0].ContactID != "demo-contact" || result[0].ContactName != "朋友李四" {
		t.Fatalf("联系人字段不符合: %+v", result[0])
	}
}

func TestFetchContactsRejectsIncompletePagination(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":"200","data":{"departmentList":[{"departId":"demo-child","departmentName":"示例子部门"}],"departUserList":{"userList":[],"hasNext":true}}}`))
	}))
	defer server.Close()
	poster := &fakePoster{server: server}
	_, _, err := FetchChildDepartments(poster, "demo-parent")
	if err == nil || err.Error() != "部门接口返回未完成的用户分页" {
		t.Fatalf("应识别未完成的用户分页，实际 %v", err)
	}
}

func TestParseContactsRejectsNonSuccessCode(t *testing.T) {
	if _, err := parseContacts([]byte(`{"code":500,"data":[]}`)); err == nil {
		t.Fatal("非成功 code 应报错")
	}
}
