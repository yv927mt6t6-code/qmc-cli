package contacts

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"qmc-attendance/internal/config"
)

// FetchUserDetailFunc is the contacts-package detail lookup used by bulk
// backfill. It is injectable so CLI tests can avoid real network calls.
type FetchUserDetailFunc func(contactID string) (*UserDetail, error)

// Store persists contacts and department tree in a SQLite file.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// OpenStore opens (or creates) the contacts.data SQLite database next to envFile.
func OpenStore(envFile string) (*Store, error) {
	return openStore(context.Background(), envFile)
}

func database(path, mode string) (*sql.DB, error) {
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=" + mode + "&_pragma=busy_timeout(5000)"}
	return sql.Open("sqlite", uri.String())
}

func openStore(ctx context.Context, envFile string) (*Store, error) {
	dir := filepath.Dir(envFile)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("创建联系人数据库目录失败: %w", err)
	}
	path := filepath.Join(dir, "contacts.data")
	db, err := database(path, "rwc")
	if err != nil {
		return nil, fmt.Errorf("打开联系人数据库失败: %w", err)
	}
	store := &Store{db: db, now: time.Now}
	if err := store.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("初始化联系人数据库失败: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("设置联系人数据库权限失败: %w", err)
	}
	return store, nil
}

// Close releases the SQLite connection pool.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// ReplaceAll writes contacts, departments and memberships in one transaction.
// It is deliberately a full replacement: every relogin starts clean.
func (s *Store) ReplaceAll(contacts []Contact, departments []Department, memberships map[string][]Membership) error {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启联系人事务失败: %w", err)
	}
	defer tx.Rollback()
	if err := replaceAllTx(ctx, tx, contacts, departments, memberships); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("提交联系人事务失败: %w", err)
	}
	return nil
}

// Count returns contact/department/member counts for status reporting.
func (s *Store) Count() (int, int, int, error) {
	var contactCount, departmentCount, memberCount int
	if err := s.db.QueryRow(`SELECT count(*) FROM contacts`).Scan(&contactCount); err != nil {
		return 0, 0, 0, err
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM departments`).Scan(&departmentCount); err != nil {
		return 0, 0, 0, err
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM contact_members`).Scan(&memberCount); err != nil {
		return 0, 0, 0, err
	}
	return contactCount, departmentCount, memberCount, nil
}

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 1 {
		return errors.New("通讯录版本过新")
	}
	if version == 1 {
		return nil
	}
	statements := []string{
		`CREATE TABLE IF NOT EXISTS contacts (
			contact_id VARCHAR PRIMARY KEY,
			user_name VARCHAR,
			contact_name VARCHAR,
			phone_number VARCHAR,
			head_photo VARCHAR,
			relation BIGINT,
			source BIGINT,
			mute BOOLEAN,
			pinned BIGINT,
			encrypt_flag BOOLEAN,
			synced_at TIMESTAMPTZ
		)`,
		`CREATE TABLE IF NOT EXISTS departments (
			department_id VARCHAR PRIMARY KEY,
			parent_id VARCHAR,
			department_name VARCHAR
		)`,
		`CREATE TABLE IF NOT EXISTS contact_members (
			contact_id VARCHAR,
			department_id VARCHAR,
			department_name VARCHAR
		)`,
		`CREATE TABLE IF NOT EXISTS contact_phones (
			user_id VARCHAR PRIMARY KEY,
			phone_number VARCHAR,
			resolved_at TIMESTAMPTZ
		)`,
	}
	for _, statement := range append(statements, syncMetaStatements...) {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO contact_phones(user_id,phone_number,resolved_at)
        SELECT contact_id,phone_number,? FROM contacts WHERE TRIM(phone_number)!=''
        ON CONFLICT(user_id) DO NOTHING`, formatTime(s.now())); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "PRAGMA user_version=1"); err != nil {
		return err
	}
	return tx.Commit()
}

// SetConfirmedSync 用一个事务完成本轮同步的全部落库：
//
//  1. 确认身份（账号 + 本轮部门树的组织根）；
//  2. 确认通讯录非空（空结果拒绝覆盖可信基线）；
//  3. 清掉本轮确认移出人员的号码；
//  4. 整表重建联系人、部门与关系（保留仍在通讯录人员的号码）；
//  5. 记本轮同步、写基线快照、算与上一轮的差异；
//  6. 按最小留存清理历史轮次、快照、差异。
//
// 任何一步失败都整体回滚：contacts.data 里不会出现「换了人却没清号」
// 或「写了基线却没写联系人」的半成品状态。
func (s *Store) SetConfirmedSync(identity Identity, contacts []Contact, departments []Department,
	memberships map[string][]Membership, startedAt time.Time) (Diff, SyncResult, error) {
	return s.SetConfirmedSyncContext(context.Background(), identity, contacts, departments, memberships, startedAt)
}

var errStale = errors.New("通讯录已更新或清理，请重新查询")

func (s *Store) SetConfirmedSyncContext(ctx context.Context, identity Identity, contacts []Contact, departments []Department,
	memberships map[string][]Membership, startedAt time.Time) (Diff, SyncResult, error) {
	result := SyncResult{}
	diff := Diff{}
	identity, err := validateDirectory(identity, contacts, departments, memberships)
	if err != nil {
		return diff, result, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return diff, result, fmt.Errorf("开启同步事务失败: %w", err)
	}
	defer tx.Rollback()
	var last, account, org string
	err = tx.QueryRowContext(ctx, "SELECT started_at,account,org_id FROM contact_sync_runs ORDER BY id DESC LIMIT 1").Scan(&last, &account, &org)
	if err != nil && err != sql.ErrNoRows {
		return diff, result, err
	}
	if account != "" && account != identity.Account {
		return diff, result, ErrUnknownIdentity
	}
	if startedAt.Before(parseTime(last)) {
		return diff, result, errStale
	}
	// 老库没有轮次，必须从原树核实号码归属。组织切换时原子更换当前目录。
	oldRoot, err := currentRoot(ctx, tx)
	if err != nil {
		return diff, result, err
	}
	if oldRoot != identity.OrgID || org != "" && org != identity.OrgID {
		if _, err = tx.ExecContext(ctx, "DELETE FROM contact_phones"); err != nil {
			return diff, result, err
		}
	}
	if err = replaceAllTx(ctx, tx, contacts, departments, memberships); err != nil {
		return diff, result, err
	}
	contactCount, departmentCount, memberCount, err := countTx(ctx, tx)
	if err != nil {
		return diff, result, err
	}
	removed, err := tx.ExecContext(ctx, `DELETE FROM contact_phones WHERE NOT EXISTS (SELECT 1 FROM contacts WHERE contact_id=user_id)`)
	if err != nil {
		return diff, result, err
	}
	pruned, err := removed.RowsAffected()
	if err != nil {
		return diff, result, err
	}
	runID, err := writeRun(ctx, tx, identity, startedAt, time.Time{},
		contactCount, departmentCount, memberCount, int(pruned))
	if err != nil {
		return diff, result, err
	}
	people := snapshotPeopleOf(contacts, memberships)
	tree := snapshotDepartmentsOf(departments)
	if err = writeSnapshot(ctx, tx, runID, people, tree); err != nil {
		return diff, result, err
	}
	previousRun, err := previousRunID(ctx, tx, identity, runID)
	if err != nil {
		return diff, result, err
	}
	diff, err = writeDiff(ctx, tx, identity, previousRun, runID, people, tree)
	if err != nil {
		return diff, result, err
	}
	if err = pruneRetention(ctx, tx, identity); err != nil {
		return diff, result, err
	}
	diff.FinishedAt = formatTime(s.now())
	if _, err = tx.ExecContext(ctx, "UPDATE contact_sync_runs SET finished_at=? WHERE id=?", diff.FinishedAt, runID); err != nil {
		return diff, result, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE contact_diffs SET created_at=? WHERE to_run_id=?", diff.FinishedAt, runID); err != nil {
		return diff, result, err
	}
	if err = ctx.Err(); err != nil {
		return diff, result, err
	}
	if err = tx.Commit(); err != nil {
		return diff, result, fmt.Errorf("提交同步事务失败: %w", err)
	}
	result = SyncResult{ContactCount: contactCount, DepartmentCount: departmentCount, MemberCount: memberCount}
	return diff, result, nil
}

func currentRoot(ctx context.Context, tx executor) (string, error) {
	var count int
	var root string
	err := tx.QueryRowContext(ctx, `SELECT count(*),COALESCE(min(department_id),'') FROM departments WHERE COALESCE(parent_id,'')=''`).Scan(&count, &root)
	if count != 1 {
		return "", err
	}
	return root, err
}

// replaceAllTx 在一个事务里整表重建联系人、部门与关系，
// 保留仍在通讯录人员的已缓存号码。
func replaceAllTx(ctx context.Context, tx executor, contacts []Contact, departments []Department,
	memberships map[string][]Membership) error {
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO contact_revision(id,revision) VALUES(1,?)", rand.Text()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM contact_members`); err != nil {
		return fmt.Errorf("清空联系人关系失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM contacts`); err != nil {
		return fmt.Errorf("清空联系人失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM departments`); err != nil {
		return fmt.Errorf("清空部门失败: %w", err)
	}
	now := formatTime(time.Now().UTC())
	insertContact, err := tx.PrepareContext(ctx, `INSERT INTO contacts (
		contact_id, user_name, contact_name, phone_number, head_photo,
		relation, source, mute, pinned, encrypt_flag, synced_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("准备联系人插入失败: %w", err)
	}
	defer insertContact.Close()
	known := make(map[string]bool, len(contacts))
	for _, item := range contacts {
		known[item.ContactID] = true
		if _, err := insertContact.ExecContext(ctx, item.ContactID, item.UserName, item.ContactName,
			item.PhoneNumber, item.HeadPhoto, item.Relation, item.Source, item.Mute, item.Pinned,
			item.EncryptFlag, now); err != nil {
			return fmt.Errorf("写入联系人失败: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO contact_phones (user_id, phone_number, resolved_at)
SELECT contact_id, phone_number, ? FROM contacts WHERE TRIM(phone_number) != ''
ON CONFLICT(user_id) DO UPDATE SET phone_number=excluded.phone_number, resolved_at=excluded.resolved_at`, now); err != nil {
		return fmt.Errorf("更新联系人手机号失败: %w", err)
	}
	insertDepartment, err := tx.PrepareContext(ctx, `INSERT INTO departments (
		department_id, parent_id, department_name
	) VALUES (?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("准备部门插入失败: %w", err)
	}
	defer insertDepartment.Close()
	for _, item := range departments {
		if _, err := insertDepartment.ExecContext(ctx, item.DepartmentID, item.ParentID, item.DepartmentName); err != nil {
			return fmt.Errorf("写入部门失败: %w", err)
		}
	}
	insertMember, err := tx.PrepareContext(ctx, `INSERT INTO contact_members (
		contact_id, department_id, department_name
	) VALUES (?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("准备部门关系插入失败: %w", err)
	}
	defer insertMember.Close()
	contactIDs := make([]string, 0, len(memberships))
	for contactID := range memberships {
		contactIDs = append(contactIDs, contactID)
	}
	sort.Strings(contactIDs)
	written := make(map[string]bool, len(contactIDs))
	for _, contactID := range contactIDs {
		if !known[contactID] {
			continue
		}
		for _, membership := range memberships[contactID] {
			if membership.DepartmentID == "" {
				continue
			}
			pair := contactID + "\x00" + membership.DepartmentID
			if written[pair] {
				continue
			}
			written[pair] = true
			if _, err := insertMember.ExecContext(ctx, contactID, membership.DepartmentID, membership.DepartmentName); err != nil {
				return fmt.Errorf("写入部门关系失败: %w", err)
			}
		}
	}
	return nil
}

// countTx 在事务里读三条计数。
func countTx(ctx context.Context, tx executor) (int, int, int, error) {
	var contactCount, departmentCount, memberCount int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM contacts`).Scan(&contactCount); err != nil {
		return 0, 0, 0, fmt.Errorf("读取联系人统计失败: %w", err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM departments`).Scan(&departmentCount); err != nil {
		return 0, 0, 0, fmt.Errorf("读取部门统计失败: %w", err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM contact_members`).Scan(&memberCount); err != nil {
		return 0, 0, 0, fmt.Errorf("读取关系统计失败: %w", err)
	}
	return contactCount, departmentCount, memberCount, nil
}

// snapshotPeopleOf 把联系人列表转成快照人员（只留 id、名字、部门，不留号码）。
func snapshotPeopleOf(contacts []Contact, memberships map[string][]Membership) []snapshotPerson {
	people := make([]snapshotPerson, 0, len(contacts))
	for _, contact := range contacts {
		name := strings.TrimSpace(contact.UserName)
		if name == "" {
			name = strings.TrimSpace(contact.ContactName)
		}
		if name == "" {
			name = contact.ContactID
		}
		links := make([]Membership, 0, len(memberships[contact.ContactID]))
		for _, m := range memberships[contact.ContactID] {
			links = append(links, Membership{DepartmentID: safeLabel(m.DepartmentID), DepartmentName: safeLabel(m.DepartmentName)})
		}
		people = append(people, snapshotPerson{
			ContactID:   safeLabel(contact.ContactID),
			DisplayName: safeLabel(name),
			Departments: links,
		})
	}
	sort.SliceStable(people, func(left, right int) bool {
		if people[left].DisplayName != people[right].DisplayName {
			return people[left].DisplayName < people[right].DisplayName
		}
		return people[left].ContactID < people[right].ContactID
	})
	return people
}

// snapshotDepartmentsOf 把部门列表转成快照部门。
func snapshotDepartmentsOf(departments []Department) []snapshotDepartment {
	tree := make([]snapshotDepartment, 0, len(departments))
	for _, department := range departments {
		tree = append(tree, snapshotDepartment{
			DepartmentID:   safeLabel(department.DepartmentID),
			ParentID:       safeLabel(department.ParentID),
			DepartmentName: safeLabel(department.DepartmentName),
		})
	}
	sort.SliceStable(tree, func(left, right int) bool {
		return tree[left].DepartmentID < tree[right].DepartmentID
	})
	return tree
}

// DataPath returns the database path derived from an env file.
func DataPath(envFile string) string {
	return filepath.Join(filepath.Dir(envFile), "contacts.data")
}

// SavePhoneNumber stores a resolved phone number in the persistent lookup
// table. It is keyed by user id and deliberately survives full contact syncs.
func (s *Store) SavePhoneNumber(contactID, phone string) error {
	if contactID == "" || phone == "" {
		return nil
	}
	return s.savePhone(contactID, phone, "")
}

func (s *Store) savePhone(id, phone, revision string) error {
	query := `INSERT INTO contact_phones(user_id,phone_number,resolved_at)
        SELECT contact_id,?,? FROM contacts WHERE contact_id=?`
	args := []any{phone, formatTime(time.Now()), id}
	if revision != "" {
		query += " AND EXISTS (SELECT 1 FROM contact_revision WHERE id=1 AND revision=?)"
		args = append(args, revision)
	}
	result, err := s.db.Exec(query+" ON CONFLICT(user_id) DO UPDATE SET phone_number=excluded.phone_number,resolved_at=excluded.resolved_at", args...)
	if err != nil {
		return fmt.Errorf("保存手机号失败: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errStale
	}
	return nil
}

func directoryRevision(tx *sql.Tx, cfg *config.Config) (string, error) {
	if cfg != nil {
		meta, err := tableExists(tx, "contact_sync_runs")
		if err != nil {
			return "", err
		}
		if meta {
			var account, org string
			err = tx.QueryRow("SELECT account,org_id FROM contact_sync_runs ORDER BY id DESC LIMIT 1").Scan(&account, &org)
			if err != nil && err != sql.ErrNoRows {
				return "", err
			}
			if err == nil && (!cfg.HasAccount() || account != cfg.AccountKey() || org != cfg.OrgID) {
				return "", ErrUnknownIdentity
			}
		}
	}
	exists, err := tableExists(tx, "contact_revision")
	if err != nil || !exists {
		return "", err
	}
	var rev string
	err = tx.QueryRow("SELECT revision FROM contact_revision WHERE id=1").Scan(&rev)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return rev, err
}

func openExisting(file string) (*Store, error) {
	db, err := database(DataPath(file), "rw")
	if err != nil {
		return nil, err
	}
	return &Store{db: db, now: time.Now}, nil
}

// 详情请求期间不持有锁或数据库连接。只对请求前读到的那一版目录写回。
func (p Person) ResolvePhoneNumber(detail *UserDetail, cfg *config.Config) (string, error) {
	phone, err := detailPhone(detail, p.ContactID, cfg.OrgID)
	if err != nil || phone == "" {
		return phone, err
	}
	if p.revision == "" {
		return phone, errStale
	}
	file := cfg.ContactPath()
	lock, err := cacheLock(file)
	if err != nil {
		return phone, err
	}
	defer lock.Close()
	store, err := openExisting(file)
	if err != nil {
		return phone, err
	}
	defer store.Close()
	return phone, store.savePhone(p.ContactID, phone, p.revision)
}

func detailPhone(detail *UserDetail, contactID, orgID string) (string, error) {
	if detail == nil || contactID == "" || (detail.UserID != "" && detail.UserID != contactID) ||
		(orgID != "" && detail.OrgID != "" && detail.OrgID != orgID) {
		return "", fmt.Errorf("联系人详情缺失或不匹配")
	}
	phone := strings.TrimSpace(detail.Phone)
	if phone == "" {
		phone = strings.TrimSpace(detail.PhoneNumber)
	}
	if strings.Contains(phone, "*") {
		return "", nil
	}
	return phone, nil
}

// ResolvePhoneNumber 单人查询写入失败时仍把已解析的号码交给调用方。
func ResolvePhoneNumber(detail *UserDetail, contactID string, envFile string) (string, error) {
	phone, err := detailPhone(detail, contactID, "")
	if err != nil || phone == "" {
		return phone, err
	}
	lock, err := cacheLock(envFile)
	if err != nil {
		return phone, err
	}
	defer lock.Close()
	store, err := openExisting(envFile)
	if err != nil {
		return phone, fmt.Errorf("打开联系人数据库失败: %w", err)
	}
	defer store.Close()
	return phone, store.SavePhoneNumber(contactID, phone)
}

// OpenPhoneBackfillSync builds a rate-limited resolver for bulk phone
// backfills. It keeps the same detail-to-database path as single lookups,
// while giving the CLI a small delay so the endpoint is not hammered.
func OpenPhoneBackfillSync(cfg *config.Config, delay time.Duration, detail FetchUserDetailFunc) (func() (int, int, error), error) {
	return PreparePhoneBackfill(cfg, delay, func() (FetchUserDetailFunc, error) { return detail, nil })
}

func PreparePhoneBackfill(cfg *config.Config, delay time.Duration, prepare func() (FetchUserDetailFunc, error)) (func() (int, int, error), error) {
	if cfg.OwnContactID == "" {
		return nil, ErrOwnContactIDRequired
	}
	path, orgID, ownID := cfg.ContactPath(), cfg.OrgID, cfg.OwnContactID
	reader, err := OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	snapshot, err := reader.LoadFor(cfg)
	if err != nil {
		return nil, err
	}
	people := snapshot.PeopleWithoutKnownPhone()
	original := cfg.Clone()
	return func() (int, int, error) {
		if len(people) == 0 {
			return 0, 0, nil
		}
		if cfg.ContactPath() != path || cfg.OrgID != orgID || cfg.OwnContactID != ownID {
			return 0, 0, fmt.Errorf("通讯录身份已变化，请重新查询")
		}
		detail, err := prepare()
		if err != nil {
			return 0, 0, err
		}
		saved, failed := 0, 0
		for index, person := range people {
			if index > 0 {
				time.Sleep(delay)
			}
			current, err := detail(person.ContactID)
			if err != nil {
				failed++
				continue
			}
			phone, err := detailPhone(current, person.ContactID, orgID)
			if err != nil {
				failed++
				continue
			}
			if phone == "" {
				continue
			}
			if _, err := person.ResolvePhoneNumber(current, original); err != nil {
				failed++
			} else {
				saved++
			}
		}
		return saved, failed, nil
	}, nil
}

type DetailFactory func(*config.Config) (FetchUserDetailFunc, error)

func FillMissingPhones(cfg *config.Config, people []Person, prepare DetailFactory) error {
	return fillMissingPhones(cfg, people, prepare, openExisting)
}

// 一次查询固定使用同一账号和组织。拿到第一个有效号码才开库，缓存不可用仍返回查询结果。
func fillMissingPhones(cfg *config.Config, people []Person, prepare DetailFactory, open func(string) (*Store, error)) error {
	if prepare == nil {
		return nil
	}
	path, orgID := cfg.ContactPath(), cfg.OrgID
	var fetch FetchUserDetailFunc
	var pending []Person
	for index, person := range people {
		if person.PhoneNumber != "" || person.ContactID == "" {
			continue
		}
		if fetch == nil {
			var err error
			fetch, err = prepare(cfg.Clone())
			if err != nil {
				return err
			}
		}
		detail, err := fetch(person.ContactID)
		if err != nil {
			continue
		}
		phone, err := detailPhone(detail, person.ContactID, orgID)
		if err != nil || phone == "" {
			continue
		}
		people[index].PhoneNumber = phone
		pending = append(pending, people[index])
	}
	if len(pending) == 0 {
		return nil
	}
	lock, err := cacheLock(path)
	if err != nil {
		return nil
	}
	defer lock.Close()
	store, err := open(path)
	if err != nil {
		return nil
	}
	defer store.Close()
	for _, p := range pending {
		if p.revision != "" {
			_ = store.savePhone(p.ContactID, p.PhoneNumber, p.revision)
		}
	}
	return nil
}
