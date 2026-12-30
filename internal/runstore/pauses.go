package runstore

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"qmc-attendance/internal/api"
)

// 暂停规则的场次范围。全天用 0；上班 / 下班与服务端场次代码一致。
const (
	ShiftAll     = 0
	ShiftOnDuty  = api.ShiftOnDuty
	ShiftOffDuty = api.ShiftOffDuty
)

// PauseRule 是一条暂停规则：从 From 到 To（含首尾）的这些场次不自动签到。
type PauseRule struct {
	ID        int64
	From      string // YYYY-MM-DD
	To        string // YYYY-MM-DD
	Shift     int
	Reason    string
	CreatedAt time.Time
}

// ParseShift 把「上班」「下班」解析成场次代码；空串表示全天。
func ParseShift(text string) (int, error) {
	switch strings.TrimSpace(text) {
	case "":
		return ShiftAll, nil
	case "上班":
		return ShiftOnDuty, nil
	case "下班":
		return ShiftOffDuty, nil
	}
	return 0, fmt.Errorf("--shift 只接受 上班 或 下班，实际 %q", text)
}

// RangeText 把规则的范围写成一句话：「2026-12-31 至 2027-01-02（下班）」。
func (r PauseRule) RangeText() string {
	span := r.From
	if r.To != r.From {
		span += " 至 " + r.To
	}
	switch r.Shift {
	case ShiftOnDuty:
		return span + "（上班）"
	case ShiftOffDuty:
		return span + "（下班）"
	}
	return span + "（全天）"
}

// covers 报告规则是否覆盖某天的某个场次。
func (r PauseRule) covers(date string, shift int) bool {
	return r.From <= date && date <= r.To && (r.Shift == ShiftAll || r.Shift == shift)
}

// ValidatePauseReason 检查暂停理由：可省略，但只能是单行、最多 200 字。
func ValidatePauseReason(reason string) error {
	reason = strings.TrimSpace(reason)
	if strings.ContainsAny(reason, "\r\n") {
		return errors.New("--reason 只能写一行")
	}
	if len([]rune(reason)) > 200 {
		return errors.New("--reason 最多 200 字")
	}
	return nil
}

// AddPause 新增一条暂停规则；已有完全相同的规则时不重复写入（created 为 false）。
// 写入前顺手清掉已经到期的规则。
func (s *Store) AddPause(account string, rule PauseRule, today string) (id int64, created bool, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	if err = prunePauses(tx, account, today); err != nil {
		return 0, false, err
	}
	result, err := tx.Exec(`INSERT INTO pauses (account,from_day,to_day,shift,reason,created_at)
        VALUES(?,?,?,?,?,?) ON CONFLICT(account,from_day,to_day,shift) DO NOTHING`,
		account, rule.From, rule.To, rule.Shift, strings.TrimSpace(rule.Reason), formatTime(rule.CreatedAt))
	if err != nil {
		return 0, false, fmt.Errorf("写入暂停规则失败: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return 0, false, err
	}
	if err = tx.QueryRow("SELECT id FROM pauses WHERE account=? AND from_day=? AND to_day=? AND shift=?", account, rule.From, rule.To, rule.Shift).Scan(&id); err != nil {
		return 0, false, err
	}
	if err = tx.Commit(); err != nil {
		return 0, false, err
	}
	return id, changed == 1, nil
}

// ListPauses 返回账号尚未到期的暂停规则，按开始日期排序。
// 到期（结束日期早于 today）的规则顺手删掉，所以不需要手动清理。
func (s *Store) ListPauses(account, today string) ([]PauseRule, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rules, err := listPauses(tx, account, today)
	if err != nil {
		return nil, err
	}
	return rules, tx.Commit()
}

// 先执行写语句取得写锁，随后读取和拆分的规则不会在事务中途失效。
func listPauses(tx *sql.Tx, account, today string) ([]PauseRule, error) {
	if err := prunePauses(tx, account, today); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT id, from_day, to_day, shift, reason, created_at
		FROM pauses WHERE account = ? ORDER BY from_day, shift, id`, account)
	if err != nil {
		return nil, fmt.Errorf("读取暂停规则失败: %w", err)
	}
	defer rows.Close()
	var rules []PauseRule
	for rows.Next() {
		var rule PauseRule
		var createdAt string
		if err := rows.Scan(&rule.ID, &rule.From, &rule.To, &rule.Shift, &rule.Reason, &createdAt); err != nil {
			return nil, fmt.Errorf("读取暂停规则失败: %w", err)
		}
		rule.CreatedAt = parseTime(createdAt)
		rules = append(rules, rule)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取暂停规则失败: %w", err)
	}
	return rules, nil
}

// MatchingPauses 返回覆盖某天某个场次的全部规则（多条重叠的规则都算）。
func MatchingPauses(rules []PauseRule, date string, shift int) []PauseRule {
	var matched []PauseRule
	for _, rule := range rules {
		if rule.covers(date, shift) {
			matched = append(matched, rule)
		}
	}
	return matched
}

// Resume 解除与给定范围 [from, to] 重叠部分的暂停，返回改动的规则条数。
//
// 解除的只是「重叠日期 × 场次」这一块：
//   - 范围外的日期保持原来的暂停，规则会被收窄成前后两段；
//   - 不指定场次（ShiftAll）时重叠日期整段放行；
//   - 指定场次时只放行那一场，全天规则在重叠日期内收窄成只暂停另一场。
//
// today 用来顺手清理已到期的规则。
func (s *Store) Resume(account, from, to string, shift int, today string) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("开启事务失败: %w", err)
	}
	defer tx.Rollback()
	rules, err := listPauses(tx, account, today)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, rule := range rules {
		if rule.From > to || rule.To < from {
			continue
		}
		if rule.Shift != ShiftAll && shift != ShiftAll && rule.Shift != shift {
			// 只暂停另一场的规则与本次要恢复的场次无关，保留。
			continue
		}
		if _, err := tx.Exec(`DELETE FROM pauses WHERE id = ? AND account = ?`, rule.ID, account); err != nil {
			return 0, fmt.Errorf("解除暂停规则失败: %w", err)
		}
		removed++
		// 重叠部分放行，重叠日期之前、之后仍按原规则暂停。
		overlapFrom, overlapTo := from, to
		if rule.From > overlapFrom {
			overlapFrom = rule.From
		}
		if rule.To < overlapTo {
			overlapTo = rule.To
		}
		pieces := []pausePiece{
			{rule.From, dayBefore(overlapFrom), rule.Shift},
			{dayAfter(overlapTo), rule.To, rule.Shift},
		}
		// 只放行一场时，重叠日期内另一场仍然暂停。
		if rule.Shift == ShiftAll && shift != ShiftAll {
			remaining := ShiftOffDuty
			if shift == ShiftOffDuty {
				remaining = ShiftOnDuty
			}
			pieces = append(pieces, pausePiece{overlapFrom, overlapTo, remaining})
		}
		for _, piece := range pieces {
			if piece.from > piece.to {
				continue
			}
			if _, err := tx.Exec(`INSERT INTO pauses (account, from_day, to_day, shift, reason, created_at)
				VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(account,from_day,to_day,shift) DO NOTHING`, account, piece.from, piece.to, piece.shift, rule.Reason, formatTime(rule.CreatedAt)); err != nil {
				return 0, fmt.Errorf("收窄暂停规则失败: %w", err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("保存暂停规则失败: %w", err)
	}
	return removed, nil
}

// pausePiece 是规则收窄后剩下的一段。
type pausePiece struct {
	from  string
	to    string
	shift int
}

// prunePauses 删除结束日期早于 today 的规则：到期自动失效。
func prunePauses(tx *sql.Tx, account, today string) error {
	if _, err := tx.Exec(`DELETE FROM pauses WHERE account = ? AND to_day < ?`, account, today); err != nil {
		return fmt.Errorf("清理到期暂停规则失败: %w", err)
	}
	return nil
}

// dayBefore / dayAfter 在 YYYY-MM-DD 上移动一天，跨月、跨年由 time 处理。
func dayBefore(date string) string {
	return shiftDay(date, -1)
}

func dayAfter(date string) string {
	return shiftDay(date, 1)
}

func shiftDay(date string, delta int) string {
	parsed, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return date
	}
	return parsed.AddDate(0, 0, delta).Format(time.DateOnly)
}
