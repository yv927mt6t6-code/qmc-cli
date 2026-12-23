package api

import "testing"

// TestParseOrgInfo 检查组织列表的解析：mainOrg 在接口里是 1/0，不是布尔值。
func TestParseOrgInfo(t *testing.T) {
	plain := []byte(`{"success":true,"code":200,"data":[
		{"orgId":"1001","orgName":"示例科技","mainOrg":1,"position":"工程师","isManager":false},
		{"orgId":"1002","orgName":"示例分中心","mainOrg":0,"position":"专员","isManager":true}
	]}`)
	list, err := parseOrgInfo(plain)
	if err != nil {
		t.Fatalf("解析组织列表失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("该解析出 2 条组织，实际 %d 条", len(list))
	}
	if list[0].OrgID != "1001" || list[0].OrgName != "示例科技" {
		t.Fatalf("第一条组织不对: %+v", list[0])
	}
	if !list[0].MainOrg {
		t.Fatal("mainOrg=1 应当认成 true")
	}
	if list[1].MainOrg {
		t.Fatal("mainOrg=0 应当认成 false")
	}
	if !list[1].IsManager {
		t.Fatal("isManager=true 应当认成 true")
	}
	if org, ok := MainOrg(list); !ok || org.OrgID != "1001" || org.OrgName != "示例科技" {
		t.Fatalf("主组织应是 1001/示例科技，实际 %+v/%v", org, ok)
	}
}

func TestMainOrgPrefersFlagAndFallsBackToFirst(t *testing.T) {
	list := []OrgInfo{
		{OrgID: "2001", OrgName: "示例分中心", MainOrg: false},
		{OrgID: "1001", OrgName: "示例科技", MainOrg: true},
	}
	org, ok := MainOrg(list)
	if !ok || org.OrgID != "1001" || org.OrgName != "示例科技" {
		t.Fatalf("该取主组织，实际 %+v/%v", org, ok)
	}
	org, ok = MainOrg([]OrgInfo{{OrgID: "3001", OrgName: "备用组织", MainOrg: false}})
	if !ok || org.OrgID != "3001" || org.OrgName != "备用组织" {
		t.Fatalf("没有主组织时该退回第一条，实际 %+v/%v", org, ok)
	}
	if _, ok := MainOrg(nil); ok {
		t.Fatal("空列表不该返回组织")
	}
}

// TestParseOrgInfoWrapped 检查服务端只给 data 包装对象时也能解析。
func TestParseOrgInfoWrapped(t *testing.T) {
	plain := []byte(`{"data":[{"orgId":"2001","mainOrg":0},{"orgId":"2002","mainOrg":1}]}`)
	list, err := parseOrgInfo(plain)
	if err != nil {
		t.Fatalf("解析组织列表失败: %v", err)
	}
	if org, ok := MainOrg(list); !ok || org.OrgID != "2002" {
		t.Fatalf("主组织 id 应是 2002，实际 %+v/%v", org, ok)
	}
}

// TestMainOrgWithoutMainOrg 检查没有主组织时退回第一条。
func TestMainOrgWithoutMainOrg(t *testing.T) {
	list := []OrgInfo{{OrgID: "3001"}, {OrgID: "3002"}}
	if org, ok := MainOrg(list); !ok || org.OrgID != "3001" {
		t.Fatalf("没有主组织时该取第一条，实际 %+v/%v", org, ok)
	}
	if _, ok := MainOrg(nil); ok {
		t.Fatal("空列表不该返回组织")
	}
}
