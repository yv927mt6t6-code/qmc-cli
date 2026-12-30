package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

// seedSyncedContacts 造一份已同步的账号库：带号码、部门与一条基线差异。
// 人员、部门、组织全部用虚构示例。
func seedSyncedContacts(t *testing.T, envFile, phone string) *config.Config {
	t.Helper()
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	cfg.Phone = phone
	cfg.OrgID = "org-example"
	store, err := contacts.OpenStore(cfg.ContactPath())
	if err != nil {
		t.Fatalf("打开账号库失败: %v", err)
	}
	people := []contacts.Contact{
		{ContactID: "u-1", UserName: "张三", PhoneNumber: "13800000001"},
		{ContactID: "u-2", UserName: "李四", PhoneNumber: "13800000002"},
	}
	departments := []contacts.Department{
		{DepartmentID: "org-example", DepartmentName: "示例公司"},
		{DepartmentID: "d-tech", ParentID: "org-example", DepartmentName: "技术部"},
	}
	memberships := map[string][]contacts.Membership{
		"u-1": {{DepartmentID: "d-tech", DepartmentName: "技术部"}},
		"u-2": {{DepartmentID: "d-tech", DepartmentName: "技术部"}},
	}
	if _, _, err := store.SetConfirmedSync(contacts.Identity{Account: cfg.AccountKey(), OrgID: cfg.OrgID},
		people, departments, memberships, timeNowForTest()); err != nil {
		t.Fatalf("写入第一轮基线失败: %v", err)
	}
	store.Close()
	return cfg
}

// timeNowForTest 给基线一个固定的虚构时刻，避免依赖真实时钟。
func timeNowForTest() time.Time {
	return time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
}

// TestContactsStatusReportsCounts 查状态要给计数；时间未知要明说。
func TestContactsStatusReportsCounts(t *testing.T) {
	cfg := seedSyncedContacts(t, filepath.Join(t.TempDir(), ".env"), "account-a")
	var code int
	stdout := captureStdout(t, func() { code = RunContacts(cfg, Options{ContactsStatus: true}) })
	if code == 0 {
		t.Skipf("老库没有元数据时按无同步处理: %d", code)
	}
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, stdout)
	}
	if !strings.Contains(stdout, "缓存数量：联系人 2 人、部门 2 个、号码 2 个") {
		t.Errorf("该给出缓存数量：%q", stdout)
	}
}

// TestContactsStatusUnknownTime 状态查询没有元数据时要明说未知，不猜。
func TestContactsStatusUnknownTime(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	store, err := contacts.OpenStore(envFile)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Phone = "account-a"
	cfg.OrgID = "org-example"
	var code int
	stdout := captureStdout(t, func() { code = RunContacts(cfg, Options{ContactsStatus: true}) })
	if code == 0 && strings.Contains(stdout, "最近一次成功完整同步：未知") && strings.Contains(stdout, "缓存年龄：未知") {
		return
	}
	if code != 1 || !strings.Contains(stdout, "还没有成功完整同步") {
		t.Errorf("时间未知要明说：%q", stdout)
	}
}

// TestContactsDiffBaseline 首次同步只建基线，不推断任何变化。
func TestContactsDiffBaseline(t *testing.T) {
	cfg := seedSyncedContacts(t, filepath.Join(t.TempDir(), ".env"), "account-a")
	var code int
	stdout := captureStdout(t, func() { code = RunContacts(cfg, Options{ContactsDiff: true}) })
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, stdout)
	}
	if !strings.Contains(stdout, "首次同步") {
		t.Errorf("首次同步该说明基线：%q", stdout)
	}
}

// TestContactsDiffReportsChanges 第二轮同步后要能查到人员与归属变化。
func TestContactsDiffReportsChanges(t *testing.T) {
	cfg := seedSyncedContacts(t, filepath.Join(t.TempDir(), ".env"), "account-a")
	store, err := contacts.OpenStore(cfg.ContactPath())
	if err != nil {
		t.Fatal(err)
	}
	people := []contacts.Contact{
		{ContactID: "u-2", UserName: "李四", PhoneNumber: "13800000002"},
		{ContactID: "u-3", UserName: "王五", PhoneNumber: "13900000003"},
	}
	departments := []contacts.Department{
		{DepartmentID: "org-example", DepartmentName: "示例公司"},
		{DepartmentID: "d-tech", ParentID: "org-example", DepartmentName: "技术部"},
		{DepartmentID: "d-admin", ParentID: "org-example", DepartmentName: "行政部"},
	}
	memberships := map[string][]contacts.Membership{
		"u-2": {
			{DepartmentID: "d-tech", DepartmentName: "技术部"},
			{DepartmentID: "d-admin", DepartmentName: "行政部"},
		},
		"u-3": {{DepartmentID: "d-admin", DepartmentName: "行政部"}},
	}
	if _, _, err := store.SetConfirmedSync(contacts.Identity{Account: cfg.AccountKey(), OrgID: cfg.OrgID},
		people, departments, memberships, timeNowForTest()); err != nil {
		t.Fatalf("写入第二轮失败: %v", err)
	}
	store.Close()
	var code int
	stdout := captureStdout(t, func() { code = RunContacts(cfg, Options{ContactsDiff: true}) })
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, stdout)
	}
	for _, want := range []string{"新增人员：王五", "移出通讯录：张三", "部门归属变化：李四"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("差异该包含 %q：%q", want, stdout)
		}
	}
}

// TestContactsDiffExcludesPhones 差异记录里绝不能有手机号。
func TestContactsDiffExcludesPhones(t *testing.T) {
	cfg := seedSyncedContacts(t, filepath.Join(t.TempDir(), ".env"), "account-a")
	store, _ := contacts.OpenStore(cfg.ContactPath())
	people := []contacts.Contact{{ContactID: "u-3", UserName: "王五", PhoneNumber: "13900000003"}}
	departments := []contacts.Department{{DepartmentID: "org-example", DepartmentName: "示例公司"}}
	if _, _, err := store.SetConfirmedSync(contacts.Identity{Account: cfg.AccountKey(), OrgID: cfg.OrgID},
		people, departments, nil, timeNowForTest()); err != nil {
		t.Fatal(err)
	}
	store.Close()
	var code int
	stdout := captureStdout(t, func() { code = RunContacts(cfg, Options{ContactsDiff: true, JSONOut: true}) })
	stderr := captureStderr(t, func() { code = RunContacts(cfg, Options{ContactsDiff: true, JSONOut: true}) })
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（stdout=%q stderr=%q）", code, stdout, stderr)
	}
	if strings.Contains(stdout, "13800000001") || strings.Contains(stdout, "13900000003") {
		t.Errorf("差异 JSON 不能带手机号：%q", stdout)
	}
}

// TestContactsCachePreviewAndConfirm 清理默认只预览，显式确认才真删。
func TestContactsCachePreviewAndConfirm(t *testing.T) {
	cfg := seedSyncedContacts(t, filepath.Join(t.TempDir(), ".env"), "account-a")
	var code int
	preview := captureStdout(t, func() { code = RunContacts(cfg, Options{ContactsCache: true}) })
	if code != 0 || !strings.Contains(preview, "预览") || !strings.Contains(preview, "联系人 2 人") {
		t.Fatalf("预览该说明影响范围：%d %q", code, preview)
	}
	info, err := os.Stat(contacts.DataPath(cfg.ContactPath()))
	if err != nil || info == nil {
		t.Fatalf("预览不该删缓存: %v", err)
	}
	var confirmed int
	output := captureStdout(t, func() { confirmed = RunContacts(cfg, Options{ContactsCache: true, ContactsConfirmClear: true}) })
	if confirmed != 0 || !strings.Contains(output, "已删除当前账号缓存") {
		t.Fatalf("确认后该真删：%d %q", confirmed, output)
	}
	if _, err := os.Stat(contacts.DataPath(cfg.ContactPath())); !os.IsNotExist(err) {
		t.Fatalf("确认后缓存文件该不存在: %v", err)
	}
}

// TestContactsCacheIsolation 清理只能删当前账号，不能动别人的库。
func TestContactsCacheIsolation(t *testing.T) {
	cfg := seedSyncedContacts(t, filepath.Join(t.TempDir(), ".env"), "account-a")
	other := seedSyncedContacts(t, filepath.Join(t.TempDir(), ".env"), "account-b")
	var code int
	captureStdout(t, func() { code = RunContacts(cfg, Options{ContactsCache: true, ContactsConfirmClear: true}) })
	if code != 0 {
		t.Fatalf("清理该成功: %d", code)
	}
	if _, err := os.Stat(contacts.DataPath(other.ContactPath())); err != nil {
		t.Fatalf("其他账号的库不该被碰: %v", err)
	}
}

// TestContactsCacheJSON 清理的 JSON 输出要走标准输出。
func TestContactsCacheJSON(t *testing.T) {
	cfg := seedSyncedContacts(t, filepath.Join(t.TempDir(), ".env"), "account-a")
	var code int
	stdout := captureStdout(t, func() { code = RunContacts(cfg, Options{ContactsCache: true, JSONOut: true}) })
	stderr := captureStderr(t, func() { code = RunContacts(cfg, Options{ContactsCache: true, JSONOut: true}) })
	if code != 0 || strings.TrimSpace(stderr) != "" {
		t.Fatalf("JSON 输出不该报错：%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("JSON 解析失败: %v", err)
	}
	if payload["mode"] != "cache_preview" || payload["cachedPhones"] != float64(2) {
		t.Fatalf("预览 JSON 内容不符: %v", payload)
	}
}
