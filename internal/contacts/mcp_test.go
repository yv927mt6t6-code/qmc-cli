package contacts

import (
	"errors"
	"fmt"
	"path/filepath"
	"qmc-attendance/internal/config"
	"strings"
	"testing"
)

// mcpFixture 用占位数据造一份 contacts.data，返回对应的配置。
func mcpFixture(t *testing.T) *config.Config {
	t.Helper()
	envFile := queryFixture(t)
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	return cfg
}

// QueryMCP 无参数时给部门树：嵌套节点，键名与 CLI 的 --json 一致。
func TestQueryMCPTree(t *testing.T) {
	result, err := QueryMCP(mcpFixture(t), QueryParams{}, nil)
	if err != nil {
		t.Fatalf("QueryMCP: %v", err)
	}
	if result["mode"] != "tree" {
		t.Fatalf("mode 该是 tree: %v", result["mode"])
	}
	counts, _ := result["counts"].(map[string]any)
	if counts["contacts"] != 4 || counts["departments"] != 4 || counts["members"] != 4 {
		t.Fatalf("计数不对: %v", counts)
	}
	tree, _ := result["tree"].([]map[string]any)
	if len(tree) != 1 {
		t.Fatalf("该只有一个根部门: %v", tree)
	}
	root := tree[0]
	if root["name"] != "示例公司" || root["totalCount"] != 3 {
		t.Fatalf("根部门不对: %v", root)
	}
	children, _ := root["children"].([]map[string]any)
	if len(children) != 2 {
		t.Fatalf("根部门该有两个子部门: %v", children)
	}
	tech := children[0]
	if tech["name"] != "技术部" || tech["id"] != "d-tech" || tech["path"] != "示例公司/技术部" {
		t.Fatalf("子部门节点不对: %v", tech)
	}
	if people, _ := result["people"].([]map[string]any); len(people) != 0 {
		t.Fatalf("树模式不该给 people: %v", result["people"])
	}
}

// QueryMCP 按部门取人：recursive 决定带不带子部门，手机号默认打码。
func TestQueryMCPDepartmentPeople(t *testing.T) {
	result, err := QueryMCP(mcpFixture(t), QueryParams{Department: "技术部", Recursive: true}, nil)
	if err != nil {
		t.Fatalf("QueryMCP: %v", err)
	}
	if result["mode"] != "department" {
		t.Fatalf("mode 该是 department: %v", result["mode"])
	}
	department, _ := result["department"].(map[string]any)
	if department["id"] != "d-tech" || department["name"] != "技术部" {
		t.Fatalf("命中的部门不对: %v", department)
	}
	people, _ := result["people"].([]map[string]any)
	if len(people) != 2 {
		t.Fatalf("含子部门该有两个人: %v", people)
	}
	if people[0]["phone"] != "138****0001" {
		t.Fatalf("手机号默认该打码: %v", people[0]["phone"])
	}
	if people[0]["userName"] != "张三" {
		t.Fatalf("人名该在: %v", people[0]["userName"])
	}
	if matches, _ := result["matches"].([]map[string]any); len(matches) != 0 {
		t.Fatalf("精确命中时不该有候选列表: %v", result["matches"])
	}
}

// 模糊匹配到多个部门时不下发人，只给候选列表，让模型问清楚。
func TestQueryMCPDepartmentAmbiguousListsCandidates(t *testing.T) {
	result, err := QueryMCP(mcpFixture(t), QueryParams{Department: "部"}, nil)
	if err == nil {
		t.Fatal("匹配到多个部门该报错，让模型确认")
	}
	if !strings.Contains(err.Error(), "候选部门") {
		t.Fatalf("错误该说明下一步: %v", err)
	}
	matches, _ := result["matches"].([]map[string]any)
	if len(matches) != 2 {
		t.Fatalf("该列出候选部门: %v", matches)
	}
	if people, _ := result["people"].([]map[string]any); len(people) != 0 {
		t.Fatalf("候选模式下不该下发人: %v", result["people"])
	}
}

// 按关键字搜人：手机号默认打码；show_phone 为真才给完整的。
func TestQueryMCPSearchPeople(t *testing.T) {
	cfg := mcpFixture(t)
	result, err := QueryMCP(cfg, QueryParams{Search: "13900000003"}, nil)
	if err != nil {
		t.Fatalf("QueryMCP: %v", err)
	}
	if result["mode"] != "search" {
		t.Fatalf("mode 该是 search: %v", result["mode"])
	}
	people, _ := result["people"].([]map[string]any)
	if len(people) != 1 || people[0]["phone"] != "139****0003" {
		t.Fatalf("该命中一个人且手机号打码: %v", people)
	}

	result, err = QueryMCP(cfg, QueryParams{Search: "13900000003", ShowPhone: true}, nil)
	if err != nil {
		t.Fatalf("QueryMCP: %v", err)
	}
	people, _ = result["people"].([]map[string]any)
	if people[0]["phone"] != "13900000003" {
		t.Fatalf("show_phone 该给完整手机号: %v", people[0]["phone"])
	}
}

// refresh 先走注入的同步函数：成功时带刷新计数，失败时把错误带出来。
func TestQueryMCPRefresh(t *testing.T) {
	cfg := mcpFixture(t)
	sync := func(*config.Config) (SyncResult, error) {
		return SyncResult{ContactCount: 4, DepartmentCount: 4, MemberCount: 4}, nil
	}
	result, err := QueryMCP(cfg, QueryParams{Refresh: true}, sync)
	if err != nil {
		t.Fatalf("QueryMCP: %v", err)
	}
	if result["refreshed"] != true {
		t.Fatalf("该标记刷新过: %v", result["refreshed"])
	}
	refresh, _ := result["refresh"].(map[string]any)
	if refresh["contacts"] != 4 || refresh["departments"] != 4 || refresh["members"] != 4 {
		t.Fatalf("刷新计数不对: %v", refresh)
	}

	failing := func(*config.Config) (SyncResult, error) {
		return SyncResult{}, fmt.Errorf("占位网络错误")
	}
	_, err = QueryMCP(cfg, QueryParams{Refresh: true}, failing)
	if err == nil || !strings.Contains(err.Error(), "刷新联系人失败") || !strings.Contains(err.Error(), "占位网络错误") {
		t.Fatalf("刷新失败该带出错误: %v", err)
	}
}

// 参数互相冲突时直接报错：department 与 search 只能给一个。
func TestQueryMCPRejectsConflictingParams(t *testing.T) {
	if _, err := QueryMCP(mcpFixture(t), QueryParams{Department: "技术部", Search: "张三"}, nil); err == nil || !strings.Contains(err.Error(), "不能一起用") {
		t.Fatalf("参数冲突该报错: %v", err)
	}
}

// 还没有联系人数据时给可执行的提示。
func TestQueryMCPWithoutDataExplains(t *testing.T) {
	cfg, err := config.LoadFrom(filepath.Join(t.TempDir(), ".env"))
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	_, err = QueryMCP(cfg, QueryParams{}, nil)
	if !errors.Is(err, ErrMissingData) || !strings.Contains(err.Error(), "qmc login") {
		t.Fatalf("该提示先去登录或刷新: %v", err)
	}
}
