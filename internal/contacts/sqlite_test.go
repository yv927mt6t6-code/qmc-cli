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
	memberships := map[string]Membership{"contact-1": {DepartmentID: "dept-root", DepartmentName: "技术部"}}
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
