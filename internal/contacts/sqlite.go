package contacts

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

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
func (s *Store) ReplaceAll(contacts []Contact, departments []Department, memberships map[string]Membership) error {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启联系人事务失败: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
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
	for _, item := range contacts {
		if _, err = insertContact.ExecContext(ctx, item.ContactID, item.UserName, item.ContactName,
			item.PhoneNumber, item.HeadPhoto, item.Relation, item.Source, item.Mute, item.Pinned,
			item.EncryptFlag, now); err != nil {
			return fmt.Errorf("写入联系人失败: %w", err)
		}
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
	for contactID, membership := range memberships {
		if _, err = insertMember.ExecContext(ctx, contactID, membership.DepartmentID, membership.DepartmentName); err != nil {
			return fmt.Errorf("写入部门关系失败: %w", err)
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
	}
	for _, statement := range statements {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("创建联系人表失败: %w", err)
		}
	}
	return nil
}

// DataPath returns the database path derived from an env file.
func DataPath(envFile string) string {
	return filepath.Join(filepath.Dir(envFile), "contacts.data")
}
