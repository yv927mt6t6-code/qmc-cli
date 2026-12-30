package runstore

import (
	"fmt"
	"strings"
	"time"

	"qmc-attendance/internal/api"
)

// 一次自动签到执行的结果分类。前两个只在读取时推断，不落库。
const (
	// StatusRunning 表示进程还在跑（进程号存活且启动不超过 runningLimit）。
	StatusRunning = "running"
	// StatusIncomplete 表示有启动记录但没收尾：进程被打断、崩溃或机器关机。
	StatusIncomplete = "incomplete"
	// StatusUnconfirmed 表示请求已提交但复查认不出本次记录，结果不明。
	StatusUnconfirmed = "unconfirmed"
	// StatusFailed 表示本次以失败收尾，没有提交成功。
	StatusFailed = "failed"
	// StatusSuccess 表示提交成功且复查确认。
	StatusSuccess = "success"
	// StatusSkipped 表示按规则跳过，没有提交（暂停、非工作日、已打过等）。
	StatusSkipped = "skipped"
)

// runningLimit 是一条没有收尾的记录还能算「运行中」的最长启动时长。
// 随机等待加上查询与重试不会超过两小时；超过这个时长的未收尾记录一律按未完成算。
const runningLimit = 6 * time.Hour

var statusText = map[string]string{
	StatusRunning:     "运行中",
	StatusIncomplete:  "未完成",
	StatusUnconfirmed: "未确认",
	StatusFailed:      "失败",
	StatusSuccess:     "成功",
	StatusSkipped:     "跳过",
}

// StatusText 返回结果的中文说明；未知代码原样返回。
func StatusText(code string) string {
	if text, ok := statusText[code]; ok {
		return text
	}
	return code
}

// IsProblem 报告结果是否属于「出了问题」：失败、未确认与未完成。
func IsProblem(code string) bool {
	return code == StatusFailed || code == StatusUnconfirmed || code == StatusIncomplete
}

// ShiftText 返回场次名称：1 上班卡、2 下班卡，其余为空。
func ShiftText(slot int) string {
	switch slot {
	case api.ShiftOnDuty:
		return "上班"
	case api.ShiftOffDuty:
		return "下班"
	}
	return ""
}

// Run 是一次自动签到执行的记录。
type Run struct {
	ID          int64
	StartedAt   time.Time
	EndedAt     time.Time // 零值表示还没收尾
	Version     string
	PID         int
	Slot        int
	WaitSeconds int
	PlannedAt   time.Time // 随机选中的计划签到时刻；没有等待就是零值
	Outcome     string    // 收尾时写入的结果代码；没收尾为空
	Reason      string    // 跳过或失败的原因
	Detail      string    // 失败的补充说明（截断后的错误文本）
	Submit      string    // 提交情况
	Review      string    // 复查情况
	Notify      string    // 通知情况
}

// Status 推断这条记录当前的结果：没收尾的按进程是否存活区分运行中与未完成。
// 没有记录与日志缺失都推不出「没启动」，这里只对已有记录下结论。
func (r Run) Status(now time.Time, alive func(int) bool) string {
	if !r.EndedAt.IsZero() {
		if r.Outcome == "" {
			return StatusIncomplete
		}
		return r.Outcome
	}
	if r.PID > 0 && alive != nil && alive(r.PID) && now.Sub(r.StartedAt) < runningLimit {
		return StatusRunning
	}
	return StatusIncomplete
}

// StartRun 写入一条启动记录，返回记录编号。
func (s *Store) StartRun(account string, run Run) (int64, error) {
	result, err := s.db.Exec(`INSERT INTO runs
		(account, started_at, ended_at, version, pid, slot, wait_seconds, planned_at)
		VALUES (?, ?, '', ?, ?, ?, ?, ?)`,
		account, formatTime(run.StartedAt), run.Version, run.PID, run.Slot,
		run.WaitSeconds, formatTime(run.PlannedAt))
	if err != nil {
		return 0, fmt.Errorf("写入执行记录失败: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("读取执行记录编号失败: %w", err)
	}
	return id, nil
}

// SetRunPlan 记下这次的随机等待与计划签到时刻（等待开始时调用）。
func (s *Store) SetRunPlan(account string, run Run) error {
	_, err := s.db.Exec(`UPDATE runs SET wait_seconds = ?, planned_at = ? WHERE id = ? AND account = ?`,
		run.WaitSeconds, formatTime(run.PlannedAt), run.ID, account)
	if err != nil {
		return fmt.Errorf("更新等待信息失败: %w", err)
	}
	return nil
}

// FinishRun 把结果补到启动记录上；写失败只返回错误，由调用方决定怎么提示。
func (s *Store) FinishRun(account string, run Run) error {
	_, err := s.db.Exec(`UPDATE runs SET ended_at = ?, outcome = ?, reason = ?, detail = ?,
		submit = ?, review = ?, notify = ?, slot = ?
		WHERE id = ? AND account = ?`,
		formatTime(run.EndedAt), run.Outcome, run.Reason, run.Detail, run.Submit, run.Review, run.Notify,
		run.Slot, run.ID, account)
	if err != nil {
		return fmt.Errorf("更新执行记录失败: %w", err)
	}
	return nil
}

// RunFilter 是查询执行记录的筛选条件。
type RunFilter struct {
	// Since 是最早的启动时间（含）。
	Since time.Time
	// Last 为真时只保留最新一条。
	Last bool
	// Failed 为真时只保留失败、未确认与未完成的记录。
	Failed bool
}

// ListRuns 按启动时间倒序返回账号在筛选范围内的执行记录。
// 结果里的运行中 / 未完成按 now 与 alive 现场推断。
func (s *Store) ListRuns(account string, filter RunFilter, now time.Time, alive func(int) bool) ([]Run, error) {
	rows, err := s.db.Query(`SELECT id, started_at, ended_at, version, pid, slot, wait_seconds,
		planned_at, outcome, reason, detail, submit, review, notify
		FROM runs WHERE account = ? AND started_at >= ? ORDER BY started_at DESC, id DESC`,
		account, formatTime(filter.Since))
	if err != nil {
		return nil, fmt.Errorf("读取执行记录失败: %w", err)
	}
	defer rows.Close()
	var runs []Run
	for rows.Next() {
		var run Run
		var startedAt, endedAt, plannedAt string
		if err := rows.Scan(&run.ID, &startedAt, &endedAt, &run.Version, &run.PID, &run.Slot,
			&run.WaitSeconds, &plannedAt, &run.Outcome, &run.Reason, &run.Detail, &run.Submit,
			&run.Review, &run.Notify); err != nil {
			return nil, fmt.Errorf("读取执行记录失败: %w", err)
		}
		run.StartedAt = parseTime(startedAt)
		run.EndedAt = parseTime(endedAt)
		run.PlannedAt = parseTime(plannedAt)
		status := run.Status(now, alive)
		if filter.Failed && !IsProblem(status) {
			continue
		}
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取执行记录失败: %w", err)
	}
	if filter.Last && len(runs) > 1 {
		runs = runs[:1]
	}
	return runs, nil
}

// TrimDetail 把要落库的错误文本压成单行并截断，避免把整段响应写进记录库。
func TrimDetail(text string, limit int) string {
	line := strings.Join(strings.Fields(text), " ")
	trimmed := []rune(line)
	if len(trimmed) > limit {
		return string(trimmed[:limit]) + "…"
	}
	return line
}

// ProcessAlive 报告进程号是否还对应一个活着的进程（平台实现见 processalive_*.go）。
func ProcessAlive(pid int) bool {
	return processAlive(pid)
}

func formatTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format(time.RFC3339)
}

func parseTime(text string) time.Time {
	if text == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}
	}
	return parsed
}
