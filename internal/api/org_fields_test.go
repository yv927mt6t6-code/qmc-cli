package api

import "testing"

func TestParseOrgInfoPrefersShortDeptFields(t *testing.T) {
	plain := []byte(`{"data":[{"deptId":"9001","deptName":"研发部","departmentId":"8001","departmentName":"技术部"}]}`)
	list, err := parseOrgInfo(plain)
	if err != nil {
		t.Fatalf("解析组织列表失败: %v", err)
	}
	if len(list) != 1 || list[0].DepartmentID != "9001" || list[0].DepartmentName != "研发部" {
		t.Fatalf("deptId/deptName 应当优先: %+v", list)
	}
}

func TestParseOrgInfoFallsBackToLongDeptFields(t *testing.T) {
	plain := []byte(`{"data":[{"departmentId":"8001","departmentName":"技术部"}]}`)
	list, err := parseOrgInfo(plain)
	if err != nil {
		t.Fatalf("解析组织列表失败: %v", err)
	}
	if len(list) != 1 || list[0].DepartmentID != "8001" || list[0].DepartmentName != "技术部" {
		t.Fatalf("应当退回 departmentId/departmentName: %+v", list)
	}
}
