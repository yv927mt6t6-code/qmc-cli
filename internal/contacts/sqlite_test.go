package contacts

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSQLiteFullReplacement(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	store, err := OpenStore(envFile)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer store.Close()

	first := []Contact{{ContactID: "contact-1", UserName: "张三", ContactName: "同事张三"}}
	departments := []Department{{DepartmentID: "dept-root", DepartmentName: "技术部"}}
	memberships := map[string][]Membership{"contact-1": {{DepartmentID: "dept-root", DepartmentName: "技术部"}}}
	if err := store.ReplaceAll(first, departments, memberships); err != nil {
		t.Fatalf("首次全量写入失败: %v", err)
	}
	contactCount, departmentCount, memberCount, err := store.Count()
	if err != nil {
		t.Fatalf("读取统计失败: %v", err)
	}
	if contactCount != 1 || departmentCount != 1 || memberCount != 1 {
		t.Fatalf("统计不符合: contacts=%d departments=%d members=%d", contactCount, departmentCount, memberCount)
	}

	second := []Contact{{ContactID: "contact-2", UserName: "李四", ContactName: "朋友李四"}}
	if err := store.ReplaceAll(second, nil, nil); err != nil {
		t.Fatalf("重新全量写入失败: %v", err)
	}
	contactCount, departmentCount, memberCount, err = store.Count()
	if err != nil {
		t.Fatalf("重新读取统计失败: %v", err)
	}
	if contactCount != 1 || departmentCount != 0 || memberCount != 0 {
		t.Fatalf("旧数据没有彻底替换: contacts=%d departments=%d members=%d", contactCount, departmentCount, memberCount)
	}
}

func TestSQLiteKeepsEveryDepartmentMembership(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	store, err := OpenStore(envFile)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer store.Close()

	all := []Contact{
		{ContactID: "contact-1", UserName: "张三", ContactName: "同事张三"},
		{ContactID: "contact-2", UserName: "李四", ContactName: "朋友李四"},
	}
	departments := []Department{
		{DepartmentID: "dept-root", DepartmentName: "技术部"},
		{DepartmentID: "dept-child", ParentID: "dept-root", DepartmentName: "平台组"},
	}
	memberships := map[string][]Membership{
		// 一个人同时挂在两个部门，两条关系都要留下。
		"contact-1": {
			{DepartmentID: "dept-root", DepartmentName: "技术部"},
			{DepartmentID: "dept-child", DepartmentName: "平台组"},
			{DepartmentID: "dept-child", DepartmentName: "平台组"},
		},
		"contact-2": {{DepartmentID: "dept-root", DepartmentName: "技术部"}},
		// 部门树里出现、但联系人列表里没有的人不能写进关系表。
		"contact-ghost": {{DepartmentID: "dept-root", DepartmentName: "技术部"}},
	}
	if err := store.ReplaceAll(all, departments, memberships); err != nil {
		t.Fatalf("全量写入失败: %v", err)
	}

	contactCount, departmentCount, memberCount, err := store.Count()
	if err != nil {
		t.Fatalf("读取统计失败: %v", err)
	}
	if contactCount != 2 || departmentCount != 2 || memberCount != 3 {
		t.Fatalf("统计不符合: contacts=%d departments=%d members=%d", contactCount, departmentCount, memberCount)
	}

	rows, err := store.db.Query(`SELECT contact_id, department_id FROM contact_members ORDER BY contact_id, department_id`)
	if err != nil {
		t.Fatalf("读取部门关系失败: %v", err)
	}
	defer rows.Close()
	type pair struct{ contactID, departmentID string }
	got := []pair{}
	for rows.Next() {
		var item pair
		if err := rows.Scan(&item.contactID, &item.departmentID); err != nil {
			t.Fatalf("扫描部门关系失败: %v", err)
		}
		got = append(got, item)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历部门关系失败: %v", err)
	}
	want := []pair{
		{"contact-1", "dept-child"},
		{"contact-1", "dept-root"},
		{"contact-2", "dept-root"},
	}
	if len(got) != len(want) {
		t.Fatalf("部门关系数量不符: %v", got)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("部门关系不符: 第 %d 条是 %v，应是 %v", index, got[index], want[index])
		}
	}

	var orphans int
	if err := store.db.QueryRow(`SELECT count(*) FROM contact_members
		WHERE contact_id NOT IN (SELECT contact_id FROM contacts)`).Scan(&orphans); err != nil {
		t.Fatalf("检查悬空关系失败: %v", err)
	}
	if orphans != 0 {
		t.Fatalf("关系表里不应有 contacts 之外的 contact_id，实际 %d 条", orphans)
	}
}

func TestSQLiteOpenStorePermissions(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	store, err := OpenStore(envFile)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer store.Close()

	info, err := os.Stat(DataPath(envFile))
	if err != nil {
		t.Fatalf("读取数据库文件信息失败: %v", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("数据库权限应是 0600，实际 %v", info.Mode().Perm())
	}
}
