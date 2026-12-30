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

func TestLoginSyncReportsFailureWithoutBlockingLogin(t *testing.T) {
	syncErr := errors.New("demo network failure")
	cfg := &config.Config{Phone: "account-a", EnvFile: t.TempDir() + "/.env"}
	_, err := contacts.LoginSync(t.Context(), cfg, "ticket", func() (contacts.Fetcher, error) { return &fakeFetcher{err: syncErr}, nil })
	var failure contacts.LoginError
	if !errors.As(err, &failure) || !errors.Is(err, syncErr) {
		t.Fatalf("未保留同步错误：%v", err)
	}
}

type exampleFetcher struct{ people []contacts.Contact }

func (f *exampleFetcher) Contacts(context.Context) ([]contacts.Contact, []contacts.Department, map[string][]contacts.Membership, error) {
	links := map[string][]contacts.Membership{}
	for _, person := range f.people {
		links[person.ContactID] = []contacts.Membership{{DepartmentID: "org-1"}}
	}
	return f.people, []contacts.Department{{DepartmentID: "org-1"}}, links, nil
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

	original := contactFetcher
	defer func() { contactFetcher = original }()
	fetcher := &exampleFetcher{people: []contacts.Contact{{ContactID: "u1", PhoneNumber: "13800000001"}, {ContactID: "u2", PhoneNumber: "13800000002"}}}
	contactFetcher = func(*config.Config, string) (contacts.Fetcher, error) { return fetcher, nil }
	result, err := SyncContacts(cfg)
	if err != nil || result.ContactCount != 2 || !result.Diff.Baseline {
		t.Fatalf("首次全量同步：%+v %v", result, err)
	}
	fetcher.people = fetcher.people[1:]
	result, err = SyncContacts(cfg)
	if err != nil || result.MemberCount != 1 || result.Diff.Baseline {
		t.Fatalf("第二轮同步：%+v %v", result, err)
	}
	fetcher.people = nil
	if _, err = SyncContacts(cfg); !errors.Is(err, contacts.ErrEmptyDirectory) {
		t.Fatal(err)
	}
	info, err := contacts.InspectCache(cfg, time.Time{})
	if err != nil || info.LastPruned != 1 || info.CachedPhones != 1 || info.Contacts != 1 || info.Runs != 2 || !info.IsKnown() {
		t.Fatalf("缓存：%+v %v", info, err)
	}
	diff, err := contacts.LoadLatestDiff(cfg)
	if err != nil || len(diff.Items) != 1 || diff.Items[0].Kind != contacts.DiffPersonLeft {
		t.Fatalf("差异：%+v %v", diff, err)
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
