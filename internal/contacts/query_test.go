package contacts

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// queryFixture 用占位数据造一份 contacts.data，返回 .env 的路径。
// 结构：示例公司（根）→ 技术部 → 平台组；示例公司 → 行政部。
// 张三同时挂在技术部与平台组，李四只在平台组，王五只在行政部，赵六没有部门。
func queryFixture(t *testing.T) string {
	t.Helper()
	envFile := filepath.Join(t.TempDir(), ".env")
	store, err := OpenStore(envFile)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer store.Close()

	people := []Contact{
		{ContactID: "u-1", UserName: "张三", ContactName: "同事张三", PhoneNumber: "13800000001"},
		{ContactID: "u-2", UserName: "李四", ContactName: "同事李四", PhoneNumber: "13800000002"},
		{ContactID: "u-3", UserName: "王五", ContactName: "同事王五", PhoneNumber: "13900000003"},
		{ContactID: "u-4", UserName: "赵六", ContactName: "同事赵六", PhoneNumber: "13900000004"},
	}
	departments := []Department{
		{DepartmentID: "d-root", DepartmentName: "示例公司"},
		{DepartmentID: "d-tech", ParentID: "d-root", DepartmentName: "技术部"},
		{DepartmentID: "d-platform", ParentID: "d-tech", DepartmentName: "平台组"},
		{DepartmentID: "d-admin", ParentID: "d-root", DepartmentName: "行政部"},
	}
	memberships := map[string][]Membership{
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
	return envFile
}

func loadFixture(t *testing.T) (*Snapshot, string) {
	t.Helper()
	envFile := queryFixture(t)
	reader, err := OpenReader(envFile)
	if err != nil {
		t.Fatalf("只读打开失败: %v", err)
	}
	defer reader.Close()
	snapshot, err := reader.Load()
	if err != nil {
		t.Fatalf("读快照失败: %v", err)
	}
	return snapshot, envFile
}

// 没有 contacts.data 时必须明确说「没有数据」，不能悄悄给一棵空树。
func TestOpenReaderWithoutDatabaseReportsNoData(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	if _, err := OpenReader(envFile); !errors.Is(err, ErrNoData) {
		t.Fatalf("该报 ErrNoData，实际 %v", err)
	}
}

// 文件在、但里面没有联系人表（空库）时同样按「没有数据」处理。
func TestOpenReaderWithEmptyDatabaseReportsNoData(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(DataPath(envFile), nil, 0o600); err != nil {
		t.Fatalf("造空库失败: %v", err)
	}
	if _, err := OpenReader(envFile); !errors.Is(err, ErrNoData) {
		t.Fatalf("该报 ErrNoData，实际 %v", err)
	}
}

func TestSnapshotCounts(t *testing.T) {
	snapshot, _ := loadFixture(t)
	contacts, departments, members := snapshot.Counts()
	if contacts != 4 || departments != 4 || members != 4 {
		t.Fatalf("计数不对: contacts=%d departments=%d members=%d", contacts, departments, members)
	}
}

// 部门树：直属人数与含子部门人数都按人去重。
func TestSnapshotTreeCountsPeopleOnce(t *testing.T) {
	snapshot, _ := loadFixture(t)
	tree := snapshot.Tree()
	if len(tree) != 1 {
		t.Fatalf("该只有一个根部门，实际 %d 个", len(tree))
	}
	root := tree[0]
	if root.DepartmentName != "示例公司" || root.DirectCount != 0 || root.TotalCount != 3 {
		t.Fatalf("根部门不对: %+v", root)
	}
	if len(root.Children) != 2 {
		t.Fatalf("根部门该有两个子部门，实际 %d 个", len(root.Children))
	}
	tech := root.Children[0]
	admin := root.Children[1]
	if tech.DepartmentName != "技术部" || admin.DepartmentName != "行政部" {
		t.Fatalf("子部门顺序不对: %s / %s", tech.DepartmentName, admin.DepartmentName)
	}
	// 张三既在技术部又在平台组：技术部直属 1 人，含子部门 2 人（张三、李四）。
	if tech.DirectCount != 1 || tech.TotalCount != 2 {
		t.Fatalf("技术部人数不对: 直属 %d / 含子部门 %d", tech.DirectCount, tech.TotalCount)
	}
	if len(tech.Children) != 1 || tech.Children[0].DepartmentName != "平台组" {
		t.Fatalf("技术部下面该是平台组: %+v", tech.Children)
	}
	if tech.Children[0].DirectCount != 2 || tech.Children[0].TotalCount != 2 {
		t.Fatalf("平台组人数不对: %+v", tech.Children[0])
	}
	if tech.Path != "示例公司/技术部" || tech.Children[0].Path != "示例公司/技术部/平台组" {
		t.Fatalf("路径不对: %s / %s", tech.Path, tech.Children[0].Path)
	}
	if admin.DirectCount != 1 || admin.TotalCount != 1 {
		t.Fatalf("行政部人数不对: 直属 %d / 含子部门 %d", admin.DirectCount, admin.TotalCount)
	}
}

// 按部门取人：直属只看本部门，--recursive 才带上子部门。
func TestSnapshotMembersOfDepartment(t *testing.T) {
	snapshot, _ := loadFixture(t)

	direct := snapshot.MembersOf("d-tech", false)
	if len(direct) != 1 || direct[0].ContactID != "u-1" {
		t.Fatalf("技术部直属该只有张三: %+v", direct)
	}
	if len(direct[0].Departments) != 2 {
		t.Fatalf("张三该带着两个部门: %+v", direct[0].Departments)
	}

	recursive := snapshot.MembersOf("d-tech", true)
	if len(recursive) != 2 {
		t.Fatalf("含子部门该有两个人: %+v", recursive)
	}
	ids := map[string]bool{}
	for _, person := range recursive {
		ids[person.ContactID] = true
	}
	if !ids["u-1"] || !ids["u-2"] {
		t.Fatalf("含子部门该带上张三和李四: %+v", recursive)
	}

	if got := snapshot.MembersOf("不存在的部门", true); got != nil {
		t.Fatalf("不存在的部门不该返回人: %+v", got)
	}
}

// 关键字搜人：姓名、手机号、用户 id 都能搜到，结果带着所属部门。
func TestSnapshotSearchAcrossFields(t *testing.T) {
	snapshot, _ := loadFixture(t)

	byName := snapshot.Search("张")
	if len(byName) != 1 || byName[0].ContactID != "u-1" {
		t.Fatalf("按姓名搜该命中张三: %+v", byName)
	}
	byPhone := snapshot.Search("13900000003")
	if len(byPhone) != 1 || byPhone[0].ContactID != "u-3" {
		t.Fatalf("按手机号搜该命中王五: %+v", byPhone)
	}
	byID := snapshot.Search("U-4")
	if len(byID) != 1 || byID[0].ContactID != "u-4" {
		t.Fatalf("按用户 id 搜该命中赵六（不区分大小写）: %+v", byID)
	}
	if len(snapshot.Search("没有这个人")) != 0 {
		t.Fatal("搜不到的人不该命中")
	}
	if got := snapshot.Search("  "); got != nil {
		t.Fatalf("空关键字不该命中: %+v", got)
	}
}

// --dept 的命中顺序：精确 id → 完整部门名 → 部分匹配；多个候选都要给出来。
func TestSnapshotMatchDepartments(t *testing.T) {
	snapshot, _ := loadFixture(t)

	matches, kind := snapshot.MatchDepartments("d-admin")
	if kind != MatchExactID || len(matches) != 1 || matches[0].DepartmentName != "行政部" {
		t.Fatalf("按 id 该精确命中行政部: %v %+v", kind, matches)
	}

	matches, kind = snapshot.MatchDepartments("技术部")
	if kind != MatchExactName || len(matches) != 1 || matches[0].DepartmentID != "d-tech" {
		t.Fatalf("按完整部门名该命中技术部: %v %+v", kind, matches)
	}

	matches, kind = snapshot.MatchDepartments("部")
	if kind != MatchPartialName || len(matches) != 2 {
		t.Fatalf("部分匹配该命中两个部门: %v %+v", kind, matches)
	}

	matches, kind = snapshot.MatchDepartments("平台")
	if kind != MatchPartialName || len(matches) != 1 || matches[0].DepartmentID != "d-platform" {
		t.Fatalf("部分匹配该命中平台组: %v %+v", kind, matches)
	}

	if matches, kind = snapshot.MatchDepartments("没有这个部门"); kind != MatchNone || len(matches) != 0 {
		t.Fatalf("没有的部门不该命中: %v %+v", kind, matches)
	}
}

// 人 → 部门映射：一个人可以属于多个部门。
func TestSnapshotDepartmentsOfPerson(t *testing.T) {
	snapshot, _ := loadFixture(t)
	list := snapshot.DepartmentsOf("u-1")
	if len(list) != 2 {
		t.Fatalf("张三该有两个部门: %+v", list)
	}
	if list[0].DepartmentID != "d-platform" || list[1].DepartmentID != "d-tech" {
		t.Fatalf("部门顺序应按名称排: %+v", list)
	}
	if got := snapshot.DepartmentsOf("u-4"); len(got) != 0 {
		t.Fatalf("赵六没有部门: %+v", got)
	}
	if got := snapshot.DepartmentsOf("不存在"); got != nil {
		t.Fatalf("不存在的人不该有部门: %+v", got)
	}
}

// 查询侧只读：读完数据库内容不能变。
func TestReaderDoesNotModifyDatabase(t *testing.T) {
	envFile := queryFixture(t)
	before, err := os.ReadFile(DataPath(envFile))
	if err != nil {
		t.Fatalf("读库文件失败: %v", err)
	}
	reader, err := OpenReader(envFile)
	if err != nil {
		t.Fatalf("只读打开失败: %v", err)
	}
	if _, err := reader.Load(); err != nil {
		t.Fatalf("读快照失败: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}
	after, err := os.ReadFile(DataPath(envFile))
	if err != nil {
		t.Fatalf("再读库文件失败: %v", err)
	}
	if len(before) != len(after) {
		t.Fatalf("查询不该改库文件: %d → %d 字节", len(before), len(after))
	}
}

func TestTreeIncludesCycle(test *testing.T) {
	snapshot := newSnapshot([]Department{{DepartmentID: "first", ParentID: "second"}, {DepartmentID: "second", ParentID: "first"}}, nil, nil)
	tree := snapshot.Tree()
	if len(tree) != 1 || len(tree[0].Children) != 1 {
		test.Fatal("成环部门应各出现一次")
	}
}
