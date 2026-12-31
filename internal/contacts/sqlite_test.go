package contacts

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"qmc-attendance/internal/config"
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

func TestStoreSavePhoneNumber(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	store, err := OpenStore(envFile)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer store.Close()

	people := []Contact{{ContactID: "contact-1", UserName: "张三", ContactName: "同事张三"}}
	if err := store.ReplaceAll(people, nil, nil); err != nil {
		t.Fatalf("写入占位数据失败: %v", err)
	}
	if err := store.SavePhoneNumber("contact-1", "13800000001"); err != nil {
		t.Fatalf("保存手机号失败: %v", err)
	}
	var phone string
	if err := store.db.QueryRow(`SELECT phone_number FROM contact_phones WHERE user_id = 'contact-1'`).Scan(&phone); err != nil {
		t.Fatalf("读取手机号失败: %v", err)
	}
	if phone != "13800000001" {
		t.Fatalf("手机号没有落库: %q", phone)
	}
}

func TestResolvePhoneNumberPersistsFirstCompleteField(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	store, err := OpenStore(envFile)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	people := []Contact{{ContactID: "contact-1", UserName: "张三", ContactName: "同事张三"}}
	if err := store.ReplaceAll(people, nil, nil); err != nil {
		t.Fatalf("写入占位数据失败: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("关闭 SQLite 失败: %v", err)
	}

	phone, err := ResolvePhoneNumber(&UserDetail{UserID: "contact-1", Phone: "13800000001", PhoneNumber: "13900000001"}, "contact-1", envFile)
	if err != nil || phone != "13800000001" {
		t.Fatalf("phone 字段应优先: phone=%q err=%v", phone, err)
	}
	phone, err = ResolvePhoneNumber(&UserDetail{UserID: "contact-1", PhoneNumber: "13900000002"}, "contact-1", envFile)
	if err != nil || phone != "13900000002" {
		t.Fatalf("phoneNumber 字段应兜底: phone=%q err=%v", phone, err)
	}
	phone, err = ResolvePhoneNumber(&UserDetail{UserID: "contact-1", HidePhone: "138****0001"}, "contact-1", envFile)
	if err != nil || phone != "" {
		t.Fatalf("脱敏字段不应落库: phone=%q err=%v", phone, err)
	}

	store, err = OpenStore(envFile)
	if err != nil {
		t.Fatalf("重新打开 SQLite 失败: %v", err)
	}
	defer store.Close()
	var got string
	if err := store.db.QueryRow(`SELECT phone_number FROM contact_phones WHERE user_id = 'contact-1'`).Scan(&got); err != nil {
		t.Fatalf("读取手机号失败: %v", err)
	}
	if got != "13900000002" {
		t.Fatalf("最后一次有效查询没有落库: %q", got)
	}
}

func TestReplaceAllKeepsResolvedPhoneNumbers(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	store, err := OpenStore(envFile)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	people := []Contact{{ContactID: "contact-1", UserName: "张三", ContactName: "同事张三"}}
	if err := store.ReplaceAll(people, nil, nil); err != nil {
		t.Fatalf("写入占位数据失败: %v", err)
	}
	if err := store.SavePhoneNumber("contact-1", "13800000001"); err != nil {
		t.Fatalf("保存手机号失败: %v", err)
	}
	if err := store.ReplaceAll(people, nil, nil); err != nil {
		t.Fatalf("重新全量同步失败: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("关闭 SQLite 失败: %v", err)
	}

	reader, err := OpenReader(envFile)
	if err != nil {
		t.Fatalf("读取刷新后的数据失败: %v", err)
	}
	defer reader.Close()
	snapshot, err := reader.Load()
	if err != nil {
		t.Fatalf("读取快照失败: %v", err)
	}
	if len(snapshot.People) != 1 || snapshot.People[0].PhoneNumber != "13800000001" {
		t.Fatalf("全量刷新后手机号丢了: %+v", snapshot.People)
	}
}

func TestPhoneBackfillSkipsKnownNumbersAndThrottles(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	store, err := OpenStore(envFile)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	people := []Contact{
		{ContactID: "contact-1", UserName: "张三", ContactName: "同事张三", PhoneNumber: "13800000001"},
		{ContactID: "contact-2", UserName: "李四", ContactName: "同事李四"},
		{ContactID: "contact-3", UserName: "王五", ContactName: "同事王五"},
	}
	if err := store.ReplaceAll(people, nil, nil); err != nil {
		t.Fatalf("写入占位数据失败: %v", err)
	}
	if err := store.SavePhoneNumber("contact-2", "13900000002"); err != nil {
		t.Fatalf("预存手机号失败: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("关闭 SQLite 失败: %v", err)
	}

	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	cfg.OwnContactID = "self"
	requested := []string{}
	backfill, err := OpenPhoneBackfillSync(cfg, time.Millisecond, func(contactID string) (*UserDetail, error) {
		requested = append(requested, contactID)
		return &UserDetail{UserID: contactID, OrgID: cfg.OrgID, Phone: "1370000000" + contactID[len(contactID)-1:]}, nil
	})
	if err != nil {
		t.Fatalf("准备批量补齐失败: %v", err)
	}
	saved, failed, err := backfill()
	if err != nil {
		t.Fatalf("批量补齐失败: %v", err)
	}
	if saved != 1 || failed != 0 || len(requested) != 1 {
		t.Fatalf("该只请求缺失的一人并保存一个: saved=%d failed=%d requested=%v", saved, failed, requested)
	}
	for _, contactID := range requested {
		if contactID == "contact-1" || contactID == "contact-2" {
			t.Fatalf("已有手机号的不该再请求: %v", requested)
		}
	}
}

func TestPhoneBackfillRequiresOwnContactID(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	store, err := OpenStore(envFile)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	if err := store.ReplaceAll([]Contact{{ContactID: "contact-1"}}, nil, nil); err != nil {
		t.Fatalf("写入占位数据失败: %v", err)
	}
	store.Close()
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	if _, err := OpenPhoneBackfillSync(cfg, time.Second, func(string) (*UserDetail, error) { return nil, nil }); !errors.Is(err, ErrOwnContactIDRequired) {
		t.Fatalf("该要求 QMC_OWN_CONTACT_ID: %v", err)
	}
}

func TestLatestPhoneSurvivesEmptyRefresh(test *testing.T) {
	envFile := filepath.Join(test.TempDir(), ".env")
	store, err := OpenStore(envFile)
	if err != nil {
		test.Fatal(err)
	}
	defer store.Close()
	if err := store.ReplaceAll([]Contact{{ContactID: "example"}}, nil, nil); err != nil {
		test.Fatal(err)
	}
	if err := store.SavePhoneNumber("example", "13800000001"); err != nil {
		test.Fatal(err)
	}
	for _, phone := range []string{"13800000002", ""} {
		if err := store.ReplaceAll([]Contact{{ContactID: "example", PhoneNumber: phone}}, nil, nil); err != nil {
			test.Fatal(err)
		}
	}
	reader, err := OpenReader(envFile)
	if err != nil {
		test.Fatal(err)
	}
	defer reader.Close()
	snapshot, err := reader.Load()
	if err != nil || len(snapshot.LookupPhone("13800000002")) != 1 {
		test.Fatal("旧手机号不应在缺号时重新出现")
	}
}

func TestSeparateAccountCaches(test *testing.T) {
	cfg := &config.Config{EnvFile: filepath.Join(test.TempDir(), ".env")}
	seed := func(phone string) {
		store, err := OpenStore(cfg.ContactPath())
		if err != nil {
			test.Fatal(err)
		}
		defer store.Close()
		if err := store.ReplaceAll([]Contact{{ContactID: "shared", UserName: "示例"}}, nil, nil); err != nil {
			test.Fatal(err)
		}
		if err := store.SavePhoneNumber("shared", phone); err != nil {
			test.Fatal(err)
		}
	}
	seed("13800000000")
	for index, account := range []string{"first", "second"} {
		cfg.Phone = account
		if _, err := OpenReader(cfg.ContactPath()); !errors.Is(err, ErrNoData) {
			test.Fatal("不得接管旧库或其他账号数据")
		}
		seed([]string{"13800000001", "13800000002"}[index])
	}
	for index, account := range []string{"", "first", "second"} {
		cfg.Phone = account
		reader, err := OpenReader(cfg.ContactPath())
		if err != nil {
			test.Fatal(err)
		}
		snapshot, err := reader.Load()
		reader.Close()
		if err != nil || len(snapshot.LookupPhone([]string{"13800000000", "13800000001", "13800000002"}[index])) != 1 {
			test.Fatal("缓存串号或旧库丢失")
		}
	}
}

func TestFillMissingPhonesReusesAccountStore(t *testing.T) {
	cfg := &config.Config{EnvFile: filepath.Join(t.TempDir(), ".env"), Phone: "account-a", OrgID: "org-a"}
	path := cfg.ContactPath()
	people := []Person{{ContactID: "known", PhoneNumber: "13800000001"}, {ContactID: "first"}, {ContactID: "other-org"}, {ContactID: "mismatch"}, {ContactID: "missing"}, {ContactID: "last"}}
	seed, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = seed.ReplaceAll([]Contact{{ContactID: "first"}, {ContactID: "last"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	var rev string
	if err = seed.db.QueryRow("SELECT revision FROM contact_revision").Scan(&rev); err != nil {
		t.Fatal(err)
	}
	seed.Close()
	for i := range people {
		people[i].revision = rev
	}
	var store *Store
	opens, logins := 0, 0
	prepare := func(snapshot *config.Config) (FetchUserDetailFunc, error) {
		logins++
		cfg.Phone = "account-b"
		return func(id string) (*UserDetail, error) {
			if snapshot.ContactPath() != path || id == "known" {
				t.Fatal("查询应使用独立账号快照并跳过已有号码")
			}
			switch id {
			case "other-org":
				return &UserDetail{UserID: id, OrgID: "org-b", Phone: "13800000002"}, nil
			case "mismatch":
				return &UserDetail{UserID: "other", Phone: "13800000003"}, nil
			case "missing":
				return nil, errors.New("示例失败")
			case "last":
				return &UserDetail{UserID: id, OrgID: snapshot.OrgID, PhoneNumber: "13800000004"}, nil
			}
			return &UserDetail{UserID: id, OrgID: snapshot.OrgID, Phone: "13800000005"}, nil
		}, nil
	}
	err = fillMissingPhones(cfg, people, prepare, func(file string) (*Store, error) {
		if file != path {
			t.Fatal("跨账号开库")
		}
		opens++
		var err error
		store, err = OpenStore(file)
		return store, err
	})
	if err != nil || opens != 1 || logins != 1 || store == nil || store.db.Ping() == nil {
		t.Fatalf("应只登录与开库一次并关闭，登录 %d，开库 %d，错误 %v", logins, opens, err)
	}
	if people[1].PhoneNumber != "13800000005" || people[5].PhoneNumber != "13800000004" {
		t.Fatal("应保留首尾号码")
	}
	for _, person := range people[2:5] {
		if person.PhoneNumber != "" {
			t.Fatal("不匹配或查询失败的号码不得回填")
		}
	}
	if _, err := os.Stat(DataPath(cfg.ContactPath())); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("不得在切换后的账号创建数据库")
	}
	reader, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var count int
	if err := reader.db.QueryRow("SELECT count(*) FROM contact_phones").Scan(&count); err != nil || count != 2 {
		t.Fatalf("应仅保存两条匹配的号码，数量 %d，错误 %v", count, err)
	}
}

func TestFillMissingPhonesCacheUnavailable(t *testing.T) {
	cfg := &config.Config{EnvFile: filepath.Join(t.TempDir(), ".env")}
	for _, phone := range []string{"", "13800000001"} {
		people := []Person{{ContactID: "first"}, {ContactID: "last"}}
		opens := 0
		err := fillMissingPhones(cfg, people, func(*config.Config) (FetchUserDetailFunc, error) {
			return func(id string) (*UserDetail, error) { return &UserDetail{UserID: id, Phone: phone}, nil }, nil
		}, func(string) (*Store, error) {
			opens++
			return nil, errors.New("示例缓存不可写")
		})
		if err != nil || people[0].PhoneNumber != phone || people[1].PhoneNumber != phone || (phone != "" && opens != 1) || (phone == "" && opens != 0) {
			t.Fatal("无有效号码无需开库，缓存失败仍应返回已解析的号码")
		}
	}
}

func TestPreparedBackfillRejectsChangedAccount(t *testing.T) {
	cfg := &config.Config{EnvFile: filepath.Join(t.TempDir(), ".env"), Phone: "account-a", OrgID: "org-a", OwnContactID: "sample"}
	store, err := OpenStore(cfg.ContactPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceAll([]Contact{{ContactID: "sample", UserName: "张三"}}, nil, nil); err != nil {
		store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	backfill, err := PreparePhoneBackfill(cfg, 0, func() (FetchUserDetailFunc, error) {
		t.Fatal("切换身份后不得使用旧通讯录查询详情")
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Phone = "account-b"
	if saved, _, err := backfill(); err == nil || saved != 0 {
		t.Fatal("应拒绝把旧账号的待补名单写入新账号")
	}
	if _, err := os.Stat(DataPath(cfg.ContactPath())); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("不应在新账号创建缓存")
	}
}
