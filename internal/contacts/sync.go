package contacts

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"time"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/localguard"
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
	// Diff 是本轮与上一轮完整同步的差异；首次同步时 baseline=true。
	Diff Diff
}

// Syncer performs the full contact refresh and persists the result.
type Syncer struct {
	fetcher    Fetcher
	openStore  func(context.Context) (StoreAPI, error)
	closeStore func(StoreAPI)
	identity   Identity
	envFile    string
}

// StoreAPI is the SQLite contract used by Syncer.
type StoreAPI interface {
	SetConfirmedSyncContext(ctx context.Context, identity Identity, contacts []Contact, departments []Department,
		memberships map[string][]Membership, startedAt time.Time) (Diff, SyncResult, error)
	Close() error
}

// NewSyncer builds a real syncer around an injectable fetcher.
func NewSyncer(fetcher Fetcher, envFile string) *Syncer {
	return &Syncer{
		fetcher: fetcher, envFile: envFile,
		openStore:  func(ctx context.Context) (StoreAPI, error) { return openStore(ctx, envFile) },
		closeStore: func(store StoreAPI) { _ = store.Close() },
	}
}

// NewTestingSyncer is for unit tests with in-memory stores.
func NewTestingSyncer(fetcher Fetcher, open func() (StoreAPI, error), closeStore func(StoreAPI)) *Syncer {
	return &Syncer{fetcher: fetcher, openStore: func(context.Context) (StoreAPI, error) { return open() }, closeStore: closeStore}
}

// SetSyncIdentity 注入同步身份；CLI 与 MCP 都在登录后调它。
func (s *Syncer) SetSyncIdentity(identity Identity) {
	s.identity = identity
}

// Sync does one full download and one full replacement. On success it records
// the sync metadata. It never partially preserves stale contact data.
func (s *Syncer) Sync(ctx context.Context) (SyncResult, error) {
	startedAt := time.Now().UTC()
	if err := ctx.Err(); err != nil {
		return SyncResult{}, err
	}
	// 只在登记与落库期间持锁。后启动的同步和显式清理都会使老请求失效。
	var ticket string
	if s.envFile != "" {
		if s.identity.Account == "" {
			return SyncResult{}, ErrUnknownIdentity
		}
		lock, err := cacheLock(s.envFile)
		if err != nil {
			return SyncResult{}, err
		}
		ticket, err = invalidateDownloads(lock)
		lock.Close()
		if err != nil {
			return SyncResult{}, err
		}
	}
	people, tree, links, err := s.fetcher.Contacts(ctx)
	if err != nil {
		return SyncResult{}, fmt.Errorf("下载联系人失败: %w", err)
	}
	if err = ctx.Err(); err != nil {
		return SyncResult{}, err
	}
	id, err := validateDirectory(s.identity, people, tree, links)
	if err != nil {
		return SyncResult{}, err
	}
	if ticket != "" {
		lock, err := cacheLock(s.envFile)
		if err != nil {
			return SyncResult{}, err
		}
		defer lock.Close()
		latest, err := io.ReadAll(lock)
		if err != nil {
			return SyncResult{}, err
		}
		if ticket != string(latest) {
			return SyncResult{}, errStale
		}
	}
	store, err := s.openStore(ctx)
	if err != nil {
		return SyncResult{}, err
	}
	defer s.closeStore(store)
	if err = ctx.Err(); err != nil {
		return SyncResult{}, err
	}
	diff, counts, err := store.SetConfirmedSyncContext(ctx, id, people, tree, links, startedAt)
	if err != nil {
		return SyncResult{}, err
	}
	log.Verbose(fmt.Sprintf("联系人同步完成，变化 %d 条", len(diff.Items)))
	counts.Diff = diff
	return counts, nil
}

func cacheLock(envFile string) (*os.File, error) {
	return localguard.Acquire(DataPath(envFile)+".lock", 5*time.Second)
}

func invalidateDownloads(lock *os.File) (string, error) {
	ticket := rand.Text()
	if err := lock.Truncate(0); err != nil {
		return "", err
	}
	_, err := lock.WriteAt([]byte(ticket), 0)
	return ticket, err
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
	if !cfg.HasAccount() {
		return SyncResult{}, LoginError{Err: ErrUnknownIdentity}
	}
	fetcher, err := fetcherFactory()
	if err != nil {
		return SyncResult{}, LoginError{Err: err}
	}
	syncer := NewSyncer(fetcher, cfg.ContactPath())
	// 账号用摘要当隔离键；组织以这一轮服务端返回的部门树为准，
	// 落库前在 SetConfirmedSync 里认根，认不出就拒绝写基线。
	syncer.SetSyncIdentity(Identity{Account: cfg.AccountKey(), OrgID: cfg.OrgID})
	result, err := syncer.Sync(ctx)
	if err != nil {
		return SyncResult{}, LoginError{Err: err}
	}
	log.Verbose("联系人已全量同步到 contacts.data")
	return result, nil
}
