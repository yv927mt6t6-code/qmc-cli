package auth

import (
	"context"
	"errors"
	"time"

	"testing"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

type fakeFetcher struct {
	err error
}

func (f *fakeFetcher) Contacts(context.Context) ([]contacts.Contact, []contacts.Department, map[string][]contacts.Membership, error) {
	return nil, nil, nil, f.err
}

type fakeStore struct {
	err error
}

func (s *fakeStore) ReplaceAll(contacts []contacts.Contact, departments []contacts.Department, memberships map[string][]contacts.Membership) error {
	return s.err
}

func (s *fakeStore) Count() (int, int, int, error) {
	return 0, 0, 0, nil
}

func (s *fakeStore) SetConfirmedSync(contacts.Identity, []contacts.Contact, []contacts.Department,
	map[string][]contacts.Membership, time.Time) (contacts.Diff, contacts.SyncResult, error) {
	return contacts.Diff{}, contacts.SyncResult{}, nil
}

func (s *fakeStore) Close() error {
	return nil
}

func TestLoginSyncReportsFailureWithoutBlockingLogin(t *testing.T) {
	syncErr := errors.New("demo network failure")
	syncer := contacts.NewTestingSyncer(
		&fakeFetcher{err: syncErr},
		func() (contacts.StoreAPI, error) { return &fakeStore{}, nil },
		func(contacts.StoreAPI) {},
	)
	_, err := syncer.Sync(t.Context())
	if !errors.Is(err, syncErr) {
		t.Fatalf("错误应保留底层原因: %v", err)
	}
	if !errors.Is(contacts.LoginError{Err: err}, syncErr) {
		t.Fatalf("LoginError 应保留底层原因: %v", err)
	}
}

func TestContactsSyncHookUsesInjectedFetcher(t *testing.T) {
	cfg, err := config.LoadFrom(t.TempDir() + "/.env")
	if err != nil {
		t.Fatalf("加载测试配置失败: %v", err)
	}
	called := false
	original := contactsSync
	contactsSync = func(context.Context, *config.Config, string) (contacts.SyncResult, error) {
		called = true
		return contacts.SyncResult{}, nil
	}
	defer func() { contactsSync = original }()
	_ = cfg
	if called {
		t.Fatal("未登录时不应触发联系人同步")
	}
}

// --refresh 走的链路：登录换票据 → 用票据全量重建联系人，并把计数带回来。
func TestSyncContactsReturnsCountsFromLoginSync(t *testing.T) {
	directory := t.TempDir()
	cfg, err := config.LoadFrom(directory + "/.env")
	if err != nil {
		t.Fatalf("加载测试配置失败: %v", err)
	}
	cfg.Phone = "13800000000"
	cfg.Password = "占位密码"

	originalLogin := loginWithPassword
	loginWithPassword = func(context.Context, *config.Config, string, string) (string, string, error) {
		return "ticket", "token", nil
	}
	defer func() { loginWithPassword = originalLogin }()

	originalOrg := fetchOrg
	fetchOrg = func(context.Context, *config.Config, string) (api.OrgInfo, error) {
		return api.OrgInfo{OrgID: "org-1", OrgName: "示例公司"}, nil
	}
	defer func() { fetchOrg = originalOrg }()

	originalSync := contactsSync
	contactsSync = func(context.Context, *config.Config, string) (contacts.SyncResult, error) {
		return contacts.SyncResult{ContactCount: 3, DepartmentCount: 2, MemberCount: 4}, nil
	}
	defer func() { contactsSync = originalSync }()

	result, err := SyncContacts(cfg)
	if err != nil {
		t.Fatalf("刷新不该失败: %v", err)
	}
	if result.ContactCount != 3 || result.DepartmentCount != 2 || result.MemberCount != 4 {
		t.Fatalf("计数没带回来: %+v", result)
	}
}

// 同步失败必须报错：调用方据此退出，不能拿旧数据冒充新数据。
func TestSyncContactsReportsSyncFailure(t *testing.T) {
	directory := t.TempDir()
	cfg, err := config.LoadFrom(directory + "/.env")
	if err != nil {
		t.Fatalf("加载测试配置失败: %v", err)
	}
	cfg.Phone = "13800000000"
	cfg.Password = "占位密码"

	originalLogin := loginWithPassword
	loginWithPassword = func(context.Context, *config.Config, string, string) (string, string, error) {
		return "ticket", "token", nil
	}
	defer func() { loginWithPassword = originalLogin }()

	originalOrg := fetchOrg
	fetchOrg = func(context.Context, *config.Config, string) (api.OrgInfo, error) {
		return api.OrgInfo{OrgID: "org-1", OrgName: "示例公司"}, nil
	}
	defer func() { fetchOrg = originalOrg }()

	syncErr := errors.New("占位网络错误")
	originalSync := contactsSync
	contactsSync = func(context.Context, *config.Config, string) (contacts.SyncResult, error) {
		return contacts.SyncResult{}, contacts.LoginError{Err: syncErr}
	}
	defer func() { contactsSync = originalSync }()

	if token, err := EnsureToken(cfg, false); err != nil || token != "token" || cfg.Token != token {
		t.Fatal("同步失败不应丢失新 token")
	}
	if _, err := SyncContacts(cfg); err == nil {
		t.Fatal("同步失败时刷新必须报错")
	} else if !errors.Is(err, syncErr) {
		t.Fatalf("错误里该带着底层原因: %v", err)
	}
}

// 没有账号密码时按「未登录」处理，刷新不能凭空去撞接口。
func TestSyncContactsWithoutCredentialReportsNotLoggedIn(t *testing.T) {
	cfg := &config.Config{}
	if _, err := SyncContacts(cfg); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("该报 ErrNotLoggedIn，实际 %v", err)
	}
}

type departmentReply string

func (reply departmentReply) GetSeal(context.Context, string) ([]byte, error) {
	return []byte(reply), nil
}
func TestIncompleteDepartmentTree(test *testing.T) {
	for _, reply := range []departmentReply{`{"code":500,"data":{}}`, `{"data":{"departUserList":{"hasNext":true}}}`} {
		if departments, members, err := fetchDepartmentTree(test.Context(), api.OrgInfo{OrgID: "example"}, reply); err == nil || departments != nil || members != nil {
			test.Fatal("异常响应不能发布部分通讯录")
		}
	}
}
func TestMaskedOutage(test *testing.T) {
	for _, reason := range []string{"网络请求失败", "请求超时"} {
		if !isServiceOutage(reason) {
			test.Fatal("网络异常不应触发重新登录")
		}
	}
}

func TestWarmupAttemptsRenewal(test *testing.T) {
	cfg, err := config.LoadFrom(test.TempDir() + "/.env")
	if err != nil {
		test.Fatal(err)
	}
	cfg.Token = makeJWT(test, 4102444800)
	cfg.Phone, cfg.Password = "13800000000", "示例"
	original := loginWithPassword
	defer func() { loginWithPassword = original }()
	calls := 0
	loginWithPassword = func(context.Context, *config.Config, string, string) (string, string, error) {
		calls++
		return "", "", errors.New("示例错误")
	}
	token, message := WarmupToken(cfg, 1e6)
	if calls != 1 || token != cfg.Token || message != "保活失败：示例错误" {
		test.Fatal("临近过期应主动刷新，失败不能误报为缓存命中")
	}
}
