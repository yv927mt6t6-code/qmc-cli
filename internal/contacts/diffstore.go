package contacts

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// diffStatus 表示一份差异记录的状态。
const (
	// DiffBaseline 表示首次同步：本轮只建基线，没有上一轮可比。
	DiffBaseline = "baseline"
)

// writeDiff 记一次相邻同步差异；没有上一轮时记成基线，不做任何推断。
func writeDiff(ctx context.Context, tx executor, identity Identity, fromRunID, toRunID int64,
	finishedAt time.Time, people []snapshotPerson, tree []snapshotDepartment) (Diff, error) {
	diff := Diff{FromRunID: fromRunID, ToRunID: toRunID, Items: []DiffItem{}}
	baseline := fromRunID <= 0
	diff.Baseline = baseline
	if !baseline {
		previous, err := readSnapshot(ctx, tx, fromRunID)
		if err != nil {
			return diff, err
		}
		if previous == nil {
			// 上一轮快照丢了（比如被别的账号版本清掉）：不推断，按基线记。
			baseline = true
			diff.Baseline = true
			diff.FromRunID = 0
		} else {
			diff.Items = compareSnapshots(previous, &snapshot{People: people, Departments: tree})
			diff.FinishedAt = formatTime(finishedAt)
		}
	}
	created := formatTime(finishedAt)
	result, err := tx.ExecContext(ctx, `INSERT INTO contact_diffs (
		account, org_id, from_run_id, to_run_id, baseline, created_at
	) VALUES (?, ?, ?, ?, ?, ?)`,
		identity.Account, identity.OrgID, diff.FromRunID, diff.ToRunID, boolToInt(baseline), created)
	if err != nil {
		return diff, fmt.Errorf("记录同步差异失败: %w", err)
	}
	diffID, err := result.LastInsertId()
	if err != nil {
		return diff, fmt.Errorf("读取差异编号失败: %w", err)
	}
	insertItem, err := tx.PrepareContext(ctx, `INSERT INTO contact_diff_items (
		diff_id, seq, kind, subject_id, display_name, before_value, after_value
	) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return diff, fmt.Errorf("准备差异明细插入失败: %w", err)
	}
	defer insertItem.Close()
	for index, item := range diff.Items {
		before, err := json.Marshal(item.Before)
		if err != nil {
			return diff, fmt.Errorf("序列化差异失败: %w", err)
		}
		after, err := json.Marshal(item.After)
		if err != nil {
			return diff, fmt.Errorf("序列化差异失败: %w", err)
		}
		if _, err := insertItem.ExecContext(ctx, diffID, index, item.Kind, item.SubjectID,
			item.DisplayName, string(before), string(after)); err != nil {
			return diff, fmt.Errorf("写入差异明细失败: %w", err)
		}
	}
	return diff, nil
}

// ReadLatestDiff 读同一账号、同一组织里最近一次差异记录。
// 没有任何记录时返回 ErrNoDiff；基线轮只报告「已建基线」。
func (s *Store) ReadLatestDiff(account, orgID string) (Diff, error) {
	diff := Diff{Items: []DiffItem{}}
	if strings.TrimSpace(account) == "" || strings.TrimSpace(orgID) == "" {
		return diff, ErrUnknownIdentity
	}
	var diffID, fromRunID, toRunID int64
	var baseline bool
	var created string
	err := s.db.QueryRow(`SELECT id, from_run_id, to_run_id, baseline, created_at
		FROM contact_diffs WHERE account = ? AND org_id = ?
		ORDER BY id DESC LIMIT 1`, account, orgID).Scan(&diffID, &fromRunID, &toRunID, &baseline, &created)
	if err == sql.ErrNoRows {
		return diff, ErrNoDiff
	}
	if err != nil {
		return diff, fmt.Errorf("读取同步差异失败: %w", err)
	}
	diff = Diff{Baseline: baseline, FromRunID: fromRunID, ToRunID: toRunID, FinishedAt: created, Items: []DiffItem{}}
	if baseline {
		return diff, nil
	}
	var finished string
	if err := s.db.QueryRow(`SELECT finished_at FROM contact_sync_runs WHERE id = ?`, toRunID).Scan(&finished); err == nil {
		diff.FinishedAt = finished
	}
	rows, err := s.db.Query(`SELECT kind, subject_id, display_name, before_value, after_value
		FROM contact_diff_items WHERE diff_id = ? ORDER BY seq`, diffID)
	if err != nil {
		return diff, fmt.Errorf("读取同步差异明细失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item DiffItem
		var before, after string
		if err := rows.Scan(&item.Kind, &item.SubjectID, &item.DisplayName, &before, &after); err != nil {
			return diff, fmt.Errorf("读取同步差异明细失败: %w", err)
		}
		item.Before = decodeMembershipsRef(before)
		item.After = decodeMembershipsRef(after)
		diff.Items = append(diff.Items, item)
	}
	if err := rows.Err(); err != nil {
		return diff, fmt.Errorf("读取同步差异明细失败: %w", err)
	}
	return diff, nil
}

// decodeMembershipsRef 读回差异记录里的部门归属或部门树。
func decodeMembershipsRef(text string) []membershipRef {
	refs := []membershipRef{}
	if text == "" || text == "[]" {
		return nil
	}
	if err := json.Unmarshal([]byte(text), &refs); err != nil {
		return nil
	}
	return refs
}

// ReadSyncStatus 读当前账号、当前组织的最近一次完整同步状态。
func (s *Store) ReadSyncStatus(account, orgID string) (SyncStatus, error) {
	status := SyncStatus{}
	if strings.TrimSpace(account) == "" || strings.TrimSpace(orgID) == "" {
		return status, ErrUnknownIdentity
	}
	var runID int64
	var finished string
	var contactCount, departmentCount, memberCount, pruned int
	err := s.db.QueryRow(`SELECT id, finished_at, contact_count, department_count, member_count, pruned_phones
		FROM contact_sync_runs
		WHERE account = ? AND org_id = ? AND status = ?
		ORDER BY id DESC LIMIT 1`, account, orgID, runComplete).
		Scan(&runID, &finished, &contactCount, &departmentCount, &memberCount, &pruned)
	if err == sql.ErrNoRows {
		return status, ErrNoSync
	}
	if err != nil {
		return status, fmt.Errorf("读取同步状态失败: %w", err)
	}
	status.LastComplete = parseTime(finished)
	status.Contacts = contactCount
	status.Departments = departmentCount
	status.Members = memberCount
	status.LastPruned = pruned
	if !status.LastComplete.IsZero() {
		status.CacheAgeSeconds = int64(time.Since(status.LastComplete).Seconds())
		if status.CacheAgeSeconds < 0 {
			status.CacheAgeSeconds = 0
		}
	}
	var phoneCount int
	if err := s.db.QueryRow(`SELECT count(*) FROM contact_phones`).Scan(&phoneCount); err != nil {
		return status, fmt.Errorf("读取手机号缓存统计失败: %w", err)
	}
	status.CachedPhones = phoneCount
	return status, nil
}
