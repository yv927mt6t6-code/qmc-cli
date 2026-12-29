package contacts

import (
	"context"
	"fmt"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
)

// Membership links one contact to one department node. One contact may hold
// several memberships, so the fetcher returns a slice per contact.
type Membership struct {
	DepartmentID   string
	DepartmentName string
}

// Fetcher abstracts the network dependency so login tests do not hit network.
type Fetcher interface {
	Contacts(context.Context) ([]Contact, []Department, map[string][]Membership, error)
}

// SyncResult summarizes one successful full replacement.
type SyncResult struct {
	ContactCount    int
	DepartmentCount int
	MemberCount     int
}

// Syncer performs the full contact refresh and persists the result.
type Syncer struct {
	fetcher    Fetcher
	openStore  func() (StoreAPI, error)
	closeStore func(StoreAPI)
}

// StoreAPI is the SQLite contract used by Syncer.
type StoreAPI interface {
	ReplaceAll(contacts []Contact, departments []Department, memberships map[string][]Membership) error
	Count() (int, int, int, error)
	Close() error
}

// NewSyncer builds a real syncer around an injectable fetcher.
func NewSyncer(fetcher Fetcher, envFile string) *Syncer {
	return &Syncer{
		fetcher:    fetcher,
		openStore:  func() (StoreAPI, error) { return OpenStore(envFile) },
		closeStore: func(store StoreAPI) { _ = store.Close() },
	}
}

// NewTestingSyncer is for unit tests with in-memory stores.
func NewTestingSyncer(fetcher Fetcher, open func() (StoreAPI, error), closeStore func(StoreAPI)) *Syncer {
	return &Syncer{fetcher: fetcher, openStore: open, closeStore: closeStore}
}

// Sync does one full download and one full replacement. On success it records
// the sync metadata. It never partially preserves stale contact data.
func (s *Syncer) Sync(ctx context.Context) (SyncResult, error) {
	contacts, departments, memberships, err := s.fetcher.Contacts(ctx)
	if err != nil {
		return SyncResult{}, fmt.Errorf("下载联系人失败: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return SyncResult{}, err
	}
	store, err := s.openStore()
	if err != nil {
		return SyncResult{}, err
	}
	defer s.closeStore(store)
	if err := store.ReplaceAll(contacts, departments, memberships); err != nil {
		return SyncResult{}, err
	}
	contactCount, departmentCount, memberCount, err := store.Count()
	if err != nil {
		return SyncResult{}, fmt.Errorf("读取联系人统计失败: %w", err)
	}
	return SyncResult{
		ContactCount:    contactCount,
		DepartmentCount: departmentCount,
		MemberCount:     memberCount,
	}, nil
}

// LoginError reports a non-fatal contact synchronization failure.
type LoginError struct {
	Err error
}

// Error keeps the sync failure explicit in CLI/status reporting.
func (e LoginError) Error() string {
	return fmt.Sprintf("联系人同步失败: %v", e.Err)
}

// Unwrap allows errors.Is handling for the underlying network/store failure.
func (e LoginError) Unwrap() error {
	return e.Err
}

// LoginSync runs the contact sync after login. A failure is returned as
// LoginError so callers can finish login but report the sync clearly.
// 成功时把这次全量重建的计数带回去，调用方好告诉用户刷了多少数据。
func LoginSync(ctx context.Context, cfg *config.Config, ticket string, fetcherFactory func() (Fetcher, error)) (SyncResult, error) {
	fetcher, err := fetcherFactory()
	if err != nil {
		return SyncResult{}, LoginError{Err: err}
	}
	result, err := NewSyncer(fetcher, cfg.ContactPath()).Sync(ctx)
	if err != nil {
		return SyncResult{}, LoginError{Err: err}
	}
	log.Verbose("联系人已全量同步到 contacts.data")
	return result, nil
}
