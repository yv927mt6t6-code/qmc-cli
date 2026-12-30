package runstore

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// Store 是自动签到的本地记录库：一张表存执行记录，一张表存暂停规则。
// 账号以摘要列隔离，文件放在 .env 旁边（runs.data），换账号互不可见。
// 库里不存手机号、token、密码或考勤内容，只存结果摘要。
type Store struct {
	db *sql.DB
}

// Open 打开（必要时创建）.env 旁边的 runs.data。
// envFile 为空时直接报错，而不是把库建到当前目录去。
func Open(envFile string) (*Store, error) {
	if strings.TrimSpace(envFile) == "" {
		return nil, errors.New("配置文件位置未知，无法定位本地记录库")
	}
	dir := filepath.Dir(envFile)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("创建本地记录库目录失败: %w", err)
	}
	path := filepath.Join(dir, "runs.data")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("打开本地记录库失败: %w", err)
	}
	// 自动签到的进程在写，qmc schedule history 同时在读：
	// 遇到锁就等一会儿，而不是立刻报 SQLITE_BUSY。
	db.SetMaxOpenConns(1)
	store := &Store{db: db}
	if err := store.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("初始化本地记录库失败: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("设置本地记录库权限失败: %w", err)
	}
	return store, nil
}

// Close 释放数据库连接。
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// migrate 建表；幂等，升级版本时在这里加列。
func (s *Store) migrate() error {
	if _, err := s.db.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
CREATE TABLE IF NOT EXISTS runs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	account TEXT NOT NULL,
	started_at TEXT NOT NULL,
	ended_at TEXT NOT NULL DEFAULT '',
	version TEXT NOT NULL DEFAULT '',
	pid INTEGER NOT NULL DEFAULT 0,
	slot INTEGER NOT NULL DEFAULT 0,
	wait_seconds INTEGER NOT NULL DEFAULT 0,
	planned_at TEXT NOT NULL DEFAULT '',
	outcome TEXT NOT NULL DEFAULT '',
	reason TEXT NOT NULL DEFAULT '',
	detail TEXT NOT NULL DEFAULT '',
	submit TEXT NOT NULL DEFAULT '',
	review TEXT NOT NULL DEFAULT '',
	notify TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS runs_account ON runs(account, started_at);
CREATE TABLE IF NOT EXISTS pauses (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	account TEXT NOT NULL,
	from_day TEXT NOT NULL,
	to_day TEXT NOT NULL,
	shift INTEGER NOT NULL DEFAULT 0,
	reason TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS pauses_account ON pauses(account, from_day);
`)
	if err != nil {
		return err
	}
	var version int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 0 {
		if _, err = tx.Exec(`DELETE FROM pauses WHERE id NOT IN (
            SELECT min(id) FROM pauses GROUP BY account,from_day,to_day,shift
        );
        CREATE UNIQUE INDEX IF NOT EXISTS pause_scope ON pauses(account,from_day,to_day,shift);
        PRAGMA user_version=1;`); err != nil {
			return err
		}
	}
	return tx.Commit()
}
