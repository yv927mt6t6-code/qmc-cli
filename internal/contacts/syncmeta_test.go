package contacts

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// storeDataPath 从库句柄拿数据文件路径；测试里没有直接存路径，临时改成从目录取。
func storeDataPath(store *Store) string {
	var seq, path any
	var name string
	if err := store.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path); err != nil {
		return ""
	}
	if text, ok := path.(string); ok {
		return text
	}
	return ""
}

// 固定时刻：所有测试用虚构时间，不依赖真实时钟。
var testStart = time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)

// exampleDirectory 构造一份虚构通讯录：示例公司 → 技术部 / 行政部。
func exampleDirectory() ([]Contact, []Department, map[string][]Membership) {
	people := []Contact{
		{ContactID: "u-1", UserName: "张三", PhoneNumber: "13800000001"},
		{ContactID: "u-2", UserName: "李四", PhoneNumber: "13800000002"},
	}
	departments := []Department{
		{DepartmentID: "org-example", DepartmentName: "示例公司"},
		{DepartmentID: "d-tech", ParentID: "org-example", DepartmentName: "技术部"},
	}
	memberships := map[string][]Membership{
		"u-1": {{DepartmentID: "d-tech", DepartmentName: "技术部"}},
		"u-2": {{DepartmentID: "d-tech", DepartmentName: "技术部"}},
	}
	return people, departments, memberships
}

// TestSetConfirmedSyncBaseline 首次同步只建基线，不推断差异。
func TestSetConfirmedSyncBaseline(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), ".env"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	people, departments, memberships := exampleDirectory()
	diff, result, err := store.SetConfirmedSync(Identity{Account: "account-a"}, people, departments, memberships, testStart)
	if err != nil {
		t.Fatalf("首次同步失败: %v", err)
	}
	if !diff.Baseline || len(diff.Items) != 0 {
		t.Fatalf("首次同步该只建基线: %+v", diff)
	}
	if result.ContactCount != 2 || result.DepartmentCount != 2 || result.MemberCount != 2 {
		t.Fatalf("计数不符: %+v", result)
	}
	status, err := store.ReadSyncStatus("account-a", "org-example")
	if err != nil || !status.IsKnown() {
		t.Fatalf("基线后状态该已知: %+v %v", status, err)
	}
}

// TestSetConfirmedSyncDiffAndPrune 第二轮同步要写差异并清移出人员的号码。
func TestSetConfirmedSyncDiffAndPrune(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), ".env"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	people, departments, memberships := exampleDirectory()
	if _, _, err := store.SetConfirmedSync(Identity{Account: "account-a"}, people, departments, memberships, testStart); err != nil {
		t.Fatal(err)
	}
	if err := store.SavePhoneNumber("u-1", "13700000009"); err != nil {
		t.Fatal(err)
	}
	next := []Contact{
		{ContactID: "u-2", UserName: "李四", PhoneNumber: "13800000002"},
		{ContactID: "u-3", UserName: "王五", PhoneNumber: "13900000003"},
	}
	diff, result, err := store.SetConfirmedSync(Identity{Account: "account-a"}, next, departments,
		map[string][]Membership{"u-2": {{DepartmentID: "d-tech", DepartmentName: "技术部"}}}, testStart)
	if err != nil {
		t.Fatalf("第二轮同步失败: %v", err)
	}
	if diff.Baseline {
		t.Fatalf("第二轮不该是基线: %+v", diff)
	}
	if result.ContactCount != 2 || result.DepartmentCount != 2 {
		t.Fatalf("计数不符: %+v", result)
	}
	var phone string
	if err := store.db.QueryRow(`SELECT phone_number FROM contact_phones WHERE user_id = 'u-1'`).Scan(&phone); !errors.Is(err, sqlNoRows()) {
		t.Fatalf("移出人员的号码该清掉: %q %v", phone, err)
	}
	if err := store.db.QueryRow(`SELECT phone_number FROM contact_phones WHERE user_id = 'u-2'`).Scan(&phone); err != nil {
		t.Fatalf("仍在通讯录人员的号码该保留: %v", err)
	}
	for _, item := range diff.Items {
		if strings.Contains(item.SubjectID, "13700000009") || strings.Contains(item.DisplayName, "13800000002") {
			t.Fatalf("差异记录不该有手机号: %+v", item)
		}
	}
}

// TestSetConfirmedSyncRejectsUnknownIdentity 身份不明不写任何东西。
func TestSetConfirmedSyncRejectsUnknownIdentity(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), ".env"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	people, departments, memberships := exampleDirectory()
	if _, _, err := store.SetConfirmedSync(Identity{}, people, departments, memberships, testStart); !errors.Is(err, ErrUnknownIdentity) {
		t.Fatalf("该拒绝身份不明: %v", err)
	}
	var count int
	if err := store.db.QueryRow(`SELECT count(*) FROM contacts`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("身份不明时不得写联系人: %d %v", count, err)
	}
}

// TestSetConfirmedSyncRejectsEmptyDirectory 空结果不得覆盖可信基线。
func TestSetConfirmedSyncRejectsEmptyDirectory(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), ".env"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	people, departments, memberships := exampleDirectory()
	if _, _, err := store.SetConfirmedSync(Identity{Account: "account-a"}, people, departments, memberships, testStart); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.SetConfirmedSync(Identity{Account: "account-a", OrgID: "org-example"}, nil, nil, nil, testStart); !errors.Is(err, ErrEmptyDirectory) {
		t.Fatalf("该拒绝异常空结果: %v", err)
	}
	reader, err := OpenReader(storeDataPath(store))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	snapshot, err := reader.Load()
	if err != nil || len(snapshot.People) != 2 {
		t.Fatalf("空结果不得覆盖已有基线: %v", err)
	}
}

// TestSetConfirmedSyncRollback 写失败要整体回滚，基线不能半途留下。
func TestSetConfirmedSyncRollback(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), ".env"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	people, departments, memberships := exampleDirectory()
	if _, _, err := store.SetConfirmedSync(Identity{Account: "account-a"}, people, departments, memberships, testStart); err != nil {
		t.Fatal(err)
	}
	next := []Contact{{ContactID: "u-3", UserName: "王五"}}
	if _, err := store.db.Exec(`CREATE TRIGGER fail_diff BEFORE INSERT ON contact_diffs BEGIN SELECT RAISE(ABORT,'test rollback'); END`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.SetConfirmedSync(Identity{Account: "account-a"}, next, departments, nil, testStart); err != nil && strings.Contains(err.Error(), "test rollback") {
		var phones int
		if err := store.db.QueryRow("SELECT count(*) FROM contact_phones").Scan(&phones); err != nil || phones != 2 {
			t.Fatalf("清号未回滚：%d %v", phones, err)
		}
		var count int
		if err := store.db.QueryRow(`SELECT count(*) FROM contact_sync_runs WHERE account = 'account-a' AND org_id = 'org-example'`).Scan(&count); err != nil || count != 1 {
			t.Fatalf("写失败不得多写基线: %d %v", count, err)
		}
		if err := store.db.QueryRow(`SELECT count(*) FROM contacts WHERE contact_id = 'u-3'`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("写失败不得留下半成品联系人: %d %v", count, err)
		}
		return
	}
	t.Fatal("构造失败的同步不该成功")
}

// TestCrossAccountIsolation 不同账号的库互不可见。
func TestCrossAccountIsolation(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "a", ".env")
	dirB := filepath.Join(t.TempDir(), "b", ".env")
	storeA, err := OpenStore(dirA)
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := OpenStore(dirB)
	if err != nil {
		t.Fatal(err)
	}
	people, departments, memberships := exampleDirectory()
	if _, _, err := storeA.SetConfirmedSync(Identity{Account: "account-a"}, people, departments, memberships, testStart); err != nil {
		t.Fatal(err)
	}
	if _, _, err := storeB.SetConfirmedSync(Identity{Account: "account-b"}, people, departments, memberships, testStart); err != nil {
		t.Fatal(err)
	}
	if _, err := storeA.ReadSyncStatus("account-b", "org-example"); !errors.Is(err, ErrNoSync) {
		t.Fatalf("A 库不该认得 B 账号: %v", err)
	}
	if _, err := storeB.ReadLatestDiff("account-a", "org-example"); !errors.Is(err, ErrNoDiff) {
		t.Fatalf("B 库不该认得 A 账号: %v", err)
	}
}

// sqlNoRows 返回 database/sql 的「没有行」错误，测试里直接比对。
func sqlNoRows() error {
	return errNoRowsForTest
}

// errNoRowsForTest 复用 database/sql 的哨兵值。
var errNoRowsForTest = sql.ErrNoRows
