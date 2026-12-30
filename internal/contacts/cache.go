package contacts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"qmc-attendance/internal/config"
)

// CacheInfo 描述当前目录和当前组织的历史。预览不返回人员明细。
type CacheInfo struct {
	SyncStatus
	CanClear                          bool
	Runs, Snapshots, Diffs, DiffItems int
	Baseline                          bool
	otherOrgs                         bool
	OtherOrgCount                     int
}

func tableExists(tx *sql.Tx, name string) (bool, error) {
	var exists bool
	err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name=?)", name).Scan(&exists)
	return exists, err
}

func InspectCache(cfg *config.Config, now time.Time) (CacheInfo, error) {
	info := CacheInfo{SyncStatus: SyncStatus{Unknown: true}}
	if !cfg.HasAccount() {
		return info, ErrUnknownIdentity
	}
	r, err := OpenReader(cfg.ContactPath())
	if errors.Is(err, ErrNoData) {
		if _, statErr := os.Stat(DataPath(cfg.ContactPath())); os.IsNotExist(statErr) {
			return info, nil
		}
	}
	if err != nil {
		return info, err
	}
	defer r.Close()
	tx, err := r.db.Begin()
	if err != nil {
		return info, err
	}
	defer tx.Rollback()
	return inspectCache(tx, Identity{cfg.AccountKey(), cfg.OrgID}, now)
}

func inspectCache(tx *sql.Tx, id Identity, now time.Time) (CacheInfo, error) {
	info := CacheInfo{SyncStatus: SyncStatus{Unknown: true}}
	ctx := context.Background()
	var err error
	info.Contacts, info.Departments, info.Members, err = countTx(ctx, tx)
	if err != nil {
		return info, err
	}
	root, err := currentRoot(ctx, tx)
	if err != nil {
		return info, err
	}
	if root != "" && id.OrgID != "" && root != id.OrgID {
		return info, ErrUnknownIdentity
	}
	phones, err := tableExists(tx, "contact_phones")
	if err != nil {
		return info, err
	}
	query := "SELECT count(*) FROM contacts WHERE TRIM(phone_number)!=''"
	if phones {
		query = "SELECT count(*) FROM contact_phones"
	}
	if err := tx.QueryRow(query).Scan(&info.CachedPhones); err != nil {
		return info, err
	}
	meta, err := tableExists(tx, "contact_sync_runs")
	if err != nil || !meta {
		return info, err
	}
	var foreign int
	if err := tx.QueryRow("SELECT count(*) FROM contact_sync_runs WHERE account<>?", id.Account).Scan(&foreign); err != nil {
		return info, err
	}
	if foreign != 0 {
		return info, ErrUnknownIdentity
	}
	var org string
	err = tx.QueryRow("SELECT org_id FROM contact_sync_runs ORDER BY id DESC LIMIT 1").Scan(&org)
	if err == sql.ErrNoRows {
		return info, nil
	}
	if err != nil {
		return info, err
	}
	if !id.Known() || org != id.OrgID || root != id.OrgID {
		return info, ErrUnknownIdentity
	}
	status, err := readSyncStatus(tx, id.Account, id.OrgID, now)
	if err != nil {
		return info, err
	}
	if status.Contacts != info.Contacts || status.Departments != info.Departments || status.Members != info.Members {
		return info, errIncomplete
	}
	info.SyncStatus = status
	if err := tx.QueryRow(`SELECT count(*),count(DISTINCT p.run_id) FROM contact_sync_runs r
        LEFT JOIN (SELECT DISTINCT run_id FROM contact_snapshot_people) p ON r.id=p.run_id
        WHERE r.account=? AND r.org_id=?`, id.Account, id.OrgID).Scan(&info.Runs, &info.Snapshots); err != nil {
		return info, err
	}
	if err := tx.QueryRow(`SELECT count(DISTINCT d.id),count(i.diff_id) FROM contact_diffs d
        LEFT JOIN contact_diff_items i ON d.id=i.diff_id WHERE d.account=? AND d.org_id=?`, id.Account, id.OrgID).Scan(&info.Diffs, &info.DiffItems); err != nil {
		return info, err
	}
	if err := tx.QueryRow(`SELECT count(DISTINCT org_id) FROM contact_sync_runs WHERE org_id<>?`, id.OrgID).Scan(&info.OtherOrgCount); err != nil {
		return info, err
	}
	info.otherOrgs = info.OtherOrgCount > 0
	diff, err := readLatestDiff(tx, id.Account, id.OrgID)
	if err != nil {
		return info, err
	}
	info.Baseline = diff.Baseline
	info.CanClear = true
	return info, nil
}

func LoadLatestDiff(cfg *config.Config) (Diff, error) {
	if !cfg.HasAccount() || cfg.OrgID == "" {
		return Diff{}, ErrUnknownIdentity
	}
	r, err := OpenReader(cfg.ContactPath())
	if errors.Is(err, ErrNoData) {
		return Diff{}, ErrNoDiff
	}
	if err != nil {
		return Diff{}, err
	}
	defer r.Close()
	tx, err := r.db.Begin()
	if err != nil {
		return Diff{}, err
	}
	defer tx.Rollback()
	ok, err := tableExists(tx, "contact_diffs")
	if err != nil {
		return Diff{}, err
	}
	if !ok {
		return Diff{}, ErrNoDiff
	}
	return readLatestDiff(tx, cfg.AccountKey(), cfg.OrgID)
}

// 删除前在账号锁内重新核对归属。单组织关闭连接后删文件，多组织只删当前组织。
func ClearCache(cfg *config.Config) error {
	id := Identity{cfg.AccountKey(), cfg.OrgID}
	file := cfg.ContactPath()
	path := DataPath(file)
	if !cfg.HasAccount() || !id.Known() || filepath.Base(filepath.Dir(file)) != id.Account {
		return ErrUnknownIdentity
	}
	for _, p := range []string{path, filepath.Dir(path), filepath.Dir(filepath.Dir(path))} {
		stat, err := os.Lstat(p)
		if os.IsNotExist(err) {
			return ErrNoData
		}
		if err != nil {
			return err
		}
		if stat.Mode()&os.ModeSymlink != 0 || p == path && !stat.Mode().IsRegular() {
			return ErrUnknownIdentity
		}
	}
	lock, err := cacheLock(file)
	if err != nil {
		return err
	}
	defer lock.Close()
	info, err := InspectCache(cfg, time.Now())
	if err != nil {
		return err
	}
	if !info.CanClear {
		return fmt.Errorf("无法确认缓存归属，请先完整同步：%w", ErrUnknownIdentity)
	}
	if _, err = invalidateDownloads(lock); err != nil {
		return err
	}
	if !info.otherOrgs {
		return os.Remove(path)
	}
	db, err := database(path, "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query("SELECT id FROM contact_sync_runs WHERE account=? AND org_id=?", id.Account, id.OrgID)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var n int64
		if err = rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, n)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, n := range ids {
		if err = deleteRun(context.Background(), tx, n, true); err != nil {
			return err
		}
	}
	for _, table := range []string{"contacts", "contact_members", "departments", "contact_phones"} {
		if _, err = tx.Exec("DELETE FROM " + table); err != nil {
			return err
		}
	}
	return tx.Commit()
}
