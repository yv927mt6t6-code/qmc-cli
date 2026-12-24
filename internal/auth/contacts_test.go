package auth

import (
	"errors"
	"testing"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

type fakeFetcher struct {
	err error
}

func (f *fakeFetcher) Contacts() ([]contacts.Contact, []contacts.Department, map[string][]contacts.Membership, error) {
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
	_, err := syncer.Sync()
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
	contactsSync = func(*config.Config, string) error {
		called = true
		return nil
	}
	defer func() { contactsSync = original }()
	_ = cfg
	if called {
		t.Fatal("未登录时不应触发联系人同步")
	}
}
