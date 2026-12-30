package contacts

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// 同步元数据的三张表跟着 contacts.data 走，账号由目录隔离，
// 组织由 org_id 列隔离。表里不存手机号、token、密码。
const (
	// runComplete 表示这一轮完整同步确认可用：分页取完、结果非空、身份明确。
	runComplete = "complete"
)

// 最小化留存：只留够用的最近几轮，其余在每轮成功后顺手删掉。
const (
	// retainedRuns 保留的完整同步轮次：差异记录与号码墓碑都按它留。
	retainedRuns = 5
	// retainedSnapshots 保留的快照明细轮次：算相邻差异只需要上一轮和这一轮。
	retainedSnapshots = 2
)

// syncMetaStatements 是同步元数据的建表语句。
// 全部 IF NOT EXISTS：老库直接补表，不动已有数据。
var syncMetaStatements = []string{
	`CREATE TABLE IF NOT EXISTS contact_sync_runs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		account TEXT NOT NULL,
		org_id TEXT NOT NULL,
		status TEXT NOT NULL,
		started_at TEXT NOT NULL,
		finished_at TEXT NOT NULL DEFAULT '',
		contact_count INTEGER NOT NULL DEFAULT 0,
		department_count INTEGER NOT NULL DEFAULT 0,
		member_count INTEGER NOT NULL DEFAULT 0,
		pruned_phones INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX IF NOT EXISTS contact_sync_runs_scope ON contact_sync_runs(account, org_id, id)`,
	`CREATE TABLE IF NOT EXISTS contact_snapshot_people (
		run_id INTEGER NOT NULL,
		contact_id TEXT NOT NULL,
		display_name TEXT NOT NULL DEFAULT '',
		departments TEXT NOT NULL DEFAULT '[]',
		PRIMARY KEY (run_id, contact_id)
	)`,
	`CREATE TABLE IF NOT EXISTS contact_snapshot_departments (
		run_id INTEGER NOT NULL,
		department_id TEXT NOT NULL,
		parent_id TEXT NOT NULL DEFAULT '',
		department_name TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (run_id, department_id)
	)`,
	`CREATE TABLE IF NOT EXISTS contact_diffs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		account TEXT NOT NULL,
		org_id TEXT NOT NULL,
		from_run_id INTEGER NOT NULL DEFAULT 0,
		to_run_id INTEGER NOT NULL,
		baseline INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS contact_diffs_scope ON contact_diffs(account, org_id, id)`,
	`CREATE TABLE IF NOT EXISTS contact_diff_items (
		diff_id INTEGER NOT NULL,
		seq INTEGER NOT NULL,
		kind TEXT NOT NULL,
		subject_id TEXT NOT NULL DEFAULT '',
		display_name TEXT NOT NULL DEFAULT '',
		before_value TEXT NOT NULL DEFAULT '[]',
		after_value TEXT NOT NULL DEFAULT '[]',
		PRIMARY KEY (diff_id, seq)
	)`,
	`CREATE TABLE IF NOT EXISTS contact_phone_tombstones (
		run_id INTEGER NOT NULL,
		contact_id TEXT NOT NULL,
		PRIMARY KEY (run_id, contact_id)
	)`,
}

// snapshotPerson 是快照里的一个人：只留 id、显示名与所属部门，不留号码。
type snapshotPerson struct {
	ContactID   string
	DisplayName string
	Departments []Membership
}

// snapshotDepartment 是快照里的一个部门节点。
type snapshotDepartment struct {
	DepartmentID   string
	ParentID       string
	DepartmentName string
}

// snapshot 是某一轮完整同步的基线数据。
type snapshot struct {
	RunID       int64
	FinishedAt  time.Time
	People      []snapshotPerson
	Departments []snapshotDepartment
}

// writeRun 记一轮完整同步。
func writeRun(ctx context.Context, tx executor, identity Identity, startedAt, finishedAt time.Time,
	contacts, departments, members, pruned int) (int64, error) {
	result, err := tx.ExecContext(ctx, `INSERT INTO contact_sync_runs (
		account, org_id, status, started_at, finished_at,
		contact_count, department_count, member_count, pruned_phones
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		identity.Account, identity.OrgID, runComplete, formatTime(startedAt), formatTime(finishedAt),
		contacts, departments, members, pruned)
	if err != nil {
		return 0, fmt.Errorf("记录同步轮次失败: %w", err)
	}
	runID, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("读取同步轮次编号失败: %w", err)
	}
	return runID, nil
}

// writeSnapshot 把这一轮的基线写进快照表。
func writeSnapshot(ctx context.Context, tx executor, runID int64, people []snapshotPerson, departments []snapshotDepartment) error {
	insertPerson, err := tx.PrepareContext(ctx, `INSERT INTO contact_snapshot_people (
		run_id, contact_id, display_name, departments
	) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("准备快照人员插入失败: %w", err)
	}
	defer insertPerson.Close()
	for _, person := range people {
		encoded, err := json.Marshal(membershipRefs(person.Departments))
		if err != nil {
			return fmt.Errorf("序列化快照部门失败: %w", err)
		}
		if _, err := insertPerson.ExecContext(ctx, runID, person.ContactID, person.DisplayName, string(encoded)); err != nil {
			return fmt.Errorf("写入快照人员失败: %w", err)
		}
	}
	insertDepartment, err := tx.PrepareContext(ctx, `INSERT INTO contact_snapshot_departments (
		run_id, department_id, parent_id, department_name
	) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("准备快照部门插入失败: %w", err)
	}
	defer insertDepartment.Close()
	for _, department := range departments {
		if _, err := insertDepartment.ExecContext(ctx, runID, department.DepartmentID,
			department.ParentID, department.DepartmentName); err != nil {
			return fmt.Errorf("写入快照部门失败: %w", err)
		}
	}
	return nil
}

// previousRunID 找同一账号、同一组织里上一轮完整同步；没有就返回 0。
func previousRunID(ctx context.Context, tx executor, identity Identity, beforeRunID int64) (int64, error) {
	var runID int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM contact_sync_runs
		WHERE account = ? AND org_id = ? AND status = ? AND id < ?
		ORDER BY id DESC LIMIT 1`,
		identity.Account, identity.OrgID, runComplete, beforeRunID).Scan(&runID)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("读取上一轮同步失败: %w", err)
	}
	return runID, nil
}

// readSnapshot 读某一轮完整同步的快照；该轮不存在时返回 nil。
func readSnapshot(ctx context.Context, tx executor, runID int64) (*snapshot, error) {
	if runID <= 0 {
		return nil, nil
	}
	result := &snapshot{RunID: runID}
	var finished string
	if err := tx.QueryRowContext(ctx, `SELECT finished_at FROM contact_sync_runs WHERE id = ?`, runID).Scan(&finished); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("读取快照轮次失败: %w", err)
	}
	result.FinishedAt = parseTime(finished)

	people, err := tx.QueryContext(ctx, `SELECT contact_id, display_name, departments
		FROM contact_snapshot_people WHERE run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("读取快照人员失败: %w", err)
	}
	defer people.Close()
	for people.Next() {
		var person snapshotPerson
		var encoded string
		if err := people.Scan(&person.ContactID, &person.DisplayName, &encoded); err != nil {
			return nil, fmt.Errorf("读取快照人员失败: %w", err)
		}
		person.Departments = decodeMemberships(encoded)
		result.People = append(result.People, person)
	}
	if err := people.Err(); err != nil {
		return nil, fmt.Errorf("读取快照人员失败: %w", err)
	}

	departments, err := tx.QueryContext(ctx, `SELECT department_id, parent_id, department_name
		FROM contact_snapshot_departments WHERE run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("读取快照部门失败: %w", err)
	}
	defer departments.Close()
	for departments.Next() {
		var department snapshotDepartment
		if err := departments.Scan(&department.DepartmentID, &department.ParentID, &department.DepartmentName); err != nil {
			return nil, fmt.Errorf("读取快照部门失败: %w", err)
		}
		result.Departments = append(result.Departments, department)
	}
	if err := departments.Err(); err != nil {
		return nil, fmt.Errorf("读取快照部门失败: %w", err)
	}
	return result, nil
}

// pruneRetention 删掉留存窗口之外的轮次、快照、差异与墓碑。
func pruneRetention(ctx context.Context, tx executor, identity Identity) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM contact_sync_runs
		WHERE account = ? AND org_id = ? AND status = ?
		ORDER BY id DESC`, identity.Account, identity.OrgID, runComplete)
	if err != nil {
		return fmt.Errorf("读取同步轮次失败: %w", err)
	}
	all := []int64{}
	for rows.Next() {
		var runID int64
		if err := rows.Scan(&runID); err != nil {
			rows.Close()
			return fmt.Errorf("读取同步轮次失败: %w", err)
		}
		all = append(all, runID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("读取同步轮次失败: %w", err)
	}

	keepRuns := all
	if len(keepRuns) > retainedRuns {
		keepRuns = keepRuns[:retainedRuns]
	}
	keepSnapshots := all
	if len(keepSnapshots) > retainedSnapshots {
		keepSnapshots = keepSnapshots[:retainedSnapshots]
	}
	if err := deleteOutside(ctx, tx, `DELETE FROM contact_sync_runs WHERE account = ? AND org_id = ? AND id NOT IN (%s)`,
		[]any{identity.Account, identity.OrgID}, keepRuns); err != nil {
		return err
	}
	if err := deleteOutside(ctx, tx, `DELETE FROM contact_snapshot_people WHERE run_id NOT IN (%s)`, nil, keepSnapshots); err != nil {
		return err
	}
	if err := deleteOutside(ctx, tx, `DELETE FROM contact_snapshot_departments WHERE run_id NOT IN (%s)`, nil, keepSnapshots); err != nil {
		return err
	}
	if err := deleteOutside(ctx, tx, `DELETE FROM contact_phone_tombstones WHERE run_id NOT IN (%s)`, nil, keepRuns); err != nil {
		return err
	}
	// 差异记录跟着留存的轮次走：删掉指向已删轮次的记录，连带它的明细。
	rows, err = tx.QueryContext(ctx, `SELECT id FROM contact_diffs WHERE account = ? AND org_id = ?`,
		identity.Account, identity.OrgID)
	if err != nil {
		return fmt.Errorf("读取差异记录失败: %w", err)
	}
	diffIDs := []int64{}
	for rows.Next() {
		var diffID int64
		if err := rows.Scan(&diffID); err != nil {
			rows.Close()
			return fmt.Errorf("读取差异记录失败: %w", err)
		}
		diffIDs = append(diffIDs, diffID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("读取差异记录失败: %w", err)
	}
	if len(diffIDs) > retainedRuns {
		for _, diffID := range diffIDs[:len(diffIDs)-retainedRuns] {
			if _, err := tx.ExecContext(ctx, `DELETE FROM contact_diff_items WHERE diff_id = ?`, diffID); err != nil {
				return fmt.Errorf("清理差异明细失败: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM contact_diffs WHERE id = ?`, diffID); err != nil {
				return fmt.Errorf("清理差异记录失败: %w", err)
			}
		}
	}
	return nil
}

// deleteOutside 按「不在保留集合里」删行；保留集合为空就整表清空。
func deleteOutside(ctx context.Context, tx executor, template string, prefix []any, keep []int64) error {
	placeholders := make([]string, 0, len(keep))
	args := append([]any{}, prefix...)
	for _, runID := range keep {
		placeholders = append(placeholders, "?")
		args = append(args, runID)
	}
	query := fmt.Sprintf(template, strings.Join(placeholders, ", "))
	if len(placeholders) == 0 {
		query = strings.Replace(template, " NOT IN (%s)", "", 1)
	}
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("清理历史同步数据失败: %w", err)
	}
	return nil
}

// formatTime 把时刻写成 UTC 的 RFC3339 文本；零值写空串。
func formatTime(moment time.Time) string {
	if moment.IsZero() {
		return ""
	}
	return moment.UTC().Format(time.RFC3339)
}

// parseTime 读回时刻；写坏了当零值（未知）处理。
func parseTime(text string) time.Time {
	if strings.TrimSpace(text) == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}
	}
	return parsed
}
