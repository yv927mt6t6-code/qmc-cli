package contacts

import (
	"context"
	"database/sql"
	"fmt"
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
	db *sql.DB
}

// OpenStore opens (or creates) the contacts.data SQLite database next to envFile.
func OpenStore(envFile string) (*Store, error) {
	dir := filepath.Dir(envFile)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("创建联系人数据库目录失败: %w", err)
	}
	path := filepath.Join(dir, "contacts.data")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("打开联系人数据库失败: %w", err)
	}
	store := &Store{db: db}
	if err := store.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("初始化联系人数据库失败: %w", err)
	}
	if err := store.migratePhoneLookupTable(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.migrateSyncMeta(); err != nil {
		_ = db.Close()
		return nil, err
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
	if err = execute(tx, `DELETE FROM contact_members`); err != nil {
		return err
	}
	if err = execute(tx, `DELETE FROM contacts`); err != nil {
		return err
	}
	if err = execute(tx, `DELETE FROM departments`); err != nil {
		return err
	}

	insertContact, err := tx.PrepareContext(ctx, `INSERT INTO contacts (
		contact_id, user_name, contact_name, phone_number, head_photo,
		relation, source, mute, pinned, encrypt_flag, synced_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("准备联系人插入失败: %w", err)
	}
	defer insertContact.Close()
	now := time.Now().UTC()
	known := make(map[string]bool, len(contacts))
	for _, item := range contacts {
		known[item.ContactID] = true
		if _, err = insertContact.ExecContext(ctx, item.ContactID, item.UserName, item.ContactName,
			item.PhoneNumber, item.HeadPhoto, item.Relation, item.Source, item.Mute, item.Pinned,
			item.EncryptFlag, now); err != nil {
			return fmt.Errorf("写入联系人失败: %w", err)
		}
	}

	if _, err = tx.ExecContext(ctx, `INSERT INTO contact_phones (user_id, phone_number, resolved_at)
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
		if _, err = insertDepartment.ExecContext(ctx, item.DepartmentID, item.ParentID, item.DepartmentName); err != nil {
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
	// 一个人可以属于多个部门，所以一个 contact_id 对应一组部门关系。
	// 同一对 (contact_id, department_id) 只写一行；contacts 里没有的
	// contact_id 一律不写，contact_members 不会出现悬空外键。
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
			if _, err = insertMember.ExecContext(ctx, contactID, membership.DepartmentID, membership.DepartmentName); err != nil {
				return fmt.Errorf("写入部门关系失败: %w", err)
			}
		}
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

func execute(tx *sql.Tx, statement string) error {
	_, err := tx.Exec(statement)
	if err != nil {
		return fmt.Errorf("清空联系人表失败: %w", err)
	}
	return nil
}

func (s *Store) migrate() error {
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
	for _, statement := range statements {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("创建联系人表失败: %w", err)
		}
	}
	return nil
}

// SetConfirmedSync 用一个事务完成本轮同步的全部落库：
//
//  1. 确认身份（账号 + 本轮部门树的组织根）；
//  2. 确认通讯录非空（空结果拒绝覆盖可信基线）；
//  3. 清掉本轮确认移出人员的号码；
//  4. 整表重建联系人、部门与关系（保留仍在通讯录人员的号码）；
//  5. 记本轮同步、写基线快照、算与上一轮的差异；
//  6. 按最小留存清理历史轮次、快照、差异与墓碑。
//
// 任何一步失败都整体回滚：contacts.data 里不会出现「换了人却没清号」
// 或「写了基线却没写联系人」的半成品状态。
func (s *Store) SetConfirmedSync(identity Identity, contacts []Contact, departments []Department,
	memberships map[string][]Membership, startedAt time.Time) (Diff, SyncResult, error) {
	result := SyncResult{}
	diff := Diff{}
	if identity.OrgID == "" {
		orgID := orgIDOf(departments)
		if orgID == "" {
			return diff, result, ErrUnknownIdentity
		}
		identity.OrgID = orgID
	}
	if !identity.Known() {
		return diff, result, ErrUnknownIdentity
	}
	// 异常空结果：整份通讯录一个人都没有，多半是分页没取完或接口坏了。
	// 它不是「通讯录真的空了」，所以不能覆盖上一轮可信基线，也不建基线。
	if len(contacts) == 0 {
		return diff, result, ErrEmptyDirectory
	}

	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return diff, result, fmt.Errorf("开启同步事务失败: %w", err)
	}
	defer tx.Rollback()
	finishedAt := time.Now().UTC()

	if err = pruneLeftPhones(ctx, tx, contacts); err != nil {
		return diff, result, err
	}
	if err = replaceAllTx(ctx, tx, contacts, departments, memberships); err != nil {
		return diff, result, err
	}
	contactCount, departmentCount, memberCount, err := countTx(ctx, tx)
	if err != nil {
		return diff, result, err
	}
	runID, err := writeRun(ctx, tx, identity, startedAt, finishedAt,
		contactCount, departmentCount, memberCount, 0)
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
	diff, err = writeDiff(ctx, tx, identity, previousRun, runID, finishedAt, people, tree)
	if err != nil {
		return diff, result, err
	}
	if err = pruneRetention(ctx, tx, identity); err != nil {
		return diff, result, err
	}
	if err = tx.Commit(); err != nil {
		return diff, result, fmt.Errorf("提交同步事务失败: %w", err)
	}
	result = SyncResult{ContactCount: contactCount, DepartmentCount: departmentCount, MemberCount: memberCount}
	return diff, result, nil
}

// pruneLeftPhones 清掉本轮确认移出人员的号码；仍在通讯录的人不动。
func pruneLeftPhones(ctx context.Context, tx executor, contacts []Contact) error {
	rows, err := tx.QueryContext(ctx, `SELECT user_id FROM contact_phones`)
	if err != nil {
		return fmt.Errorf("读取手机号缓存失败: %w", err)
	}
	defer rows.Close()
	left := []string{}
	for rows.Next() {
		var contactID string
		if err := rows.Scan(&contactID); err != nil {
			return fmt.Errorf("读取手机号缓存失败: %w", err)
		}
		left = append(left, contactID)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("读取手机号缓存失败: %w", err)
	}
	rows.Close()
	if len(left) == 0 {
		return nil
	}
	current := make(map[string]bool, len(contacts))
	for _, contact := range contacts {
		current[contact.ContactID] = true
	}
	for _, contactID := range left {
		if current[contactID] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM contact_phones WHERE user_id = ?`, contactID); err != nil {
			return fmt.Errorf("清理移出人员手机号失败: %w", err)
		}
	}
	return nil
}

// replaceAllTx 在一个事务里整表重建联系人、部门与关系，
// 保留仍在通讯录人员的已缓存号码。
func replaceAllTx(ctx context.Context, tx executor, contacts []Contact, departments []Department,
	memberships map[string][]Membership) error {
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
		people = append(people, snapshotPerson{
			ContactID:   contact.ContactID,
			DisplayName: name,
			Departments: memberships[contact.ContactID],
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
			DepartmentID:   department.DepartmentID,
			ParentID:       department.ParentID,
			DepartmentName: department.DepartmentName,
		})
	}
	sort.SliceStable(tree, func(left, right int) bool {
		return tree[left].DepartmentID < tree[right].DepartmentID
	})
	return tree
}

func (s *Store) migratePhoneLookupTable() error {
	if _, err := s.db.Exec(`INSERT INTO contact_phones (user_id, phone_number, resolved_at)
		SELECT contact_id, phone_number, ?
		FROM contacts
		WHERE phone_number IS NOT NULL AND phone_number != ''
		ON CONFLICT(user_id) DO NOTHING`, time.Now().UTC()); err != nil {
		return fmt.Errorf("迁移联系人手机号失败: %w", err)
	}
	return nil
}

// migrateSyncMeta 建同步元数据的表；老库直接补表，不动已有数据。
func (s *Store) migrateSyncMeta() error {
	for _, statement := range syncMetaStatements {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("创建同步元数据表失败: %w", err)
		}
	}
	return nil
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
	_, err := s.db.Exec(`INSERT INTO contact_phones (user_id, phone_number, resolved_at)
		VALUES (?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET
			phone_number = excluded.phone_number,
			resolved_at = excluded.resolved_at`, contactID, phone, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("保存手机号失败: %w", err)
	}
	return nil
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
	store, err := OpenStore(envFile)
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
	snapshot, err := reader.Load()
	if err != nil {
		return nil, err
	}
	people := snapshot.PeopleWithoutKnownPhone()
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
		store, err := OpenStore(path)
		if err != nil {
			return 0, 0, err
		}
		defer store.Close()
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
			if err := store.SavePhoneNumber(person.ContactID, phone); err != nil {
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
	return fillMissingPhones(cfg, people, prepare, OpenStore)
}

// 一次查询固定使用同一账号和组织。拿到第一个有效号码才开库，缓存不可用仍返回查询结果。
func fillMissingPhones(cfg *config.Config, people []Person, prepare DetailFactory, open func(string) (*Store, error)) error {
	if prepare == nil {
		return nil
	}
	path, orgID := cfg.ContactPath(), cfg.OrgID
	var fetch FetchUserDetailFunc
	var store *Store
	opened := false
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
		if !opened {
			opened = true
			store, err = open(path)
			if err != nil {
				continue
			}
			defer store.Close()
		}
		if store != nil {
			_ = store.SavePhoneNumber(person.ContactID, phone)
		}
	}
	return nil
}
