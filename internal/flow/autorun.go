package flow

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
	"qmc-attendance/internal/notify"
	"qmc-attendance/internal/runstore"
)

// openRunStore 打开 .env 旁边的本地记录库。
func openRunStore(cfg *config.Config) (*runstore.Store, error) {
	return runstore.Open(cfg.EnvFile)
}

// autoRun 跟踪一次自动签到：先写启动记录，过程中记下等待与结果，结束时收尾。
// 执行记录只存运行元数据与结果类别摘要：不落手机号、token、考勤内容或暂停理由原文。
// 所有方法都允许接收者为 nil（演练时记录库打不开就退化为不记录）。
type autoRun struct {
	store   *runstore.Store
	account string
	now     func() time.Time
	record  runstore.Run
	// notifyAttempts 记这次运行实际调用过几次通知发送；0 次表示压根没尝试过。
	notifyAttempts int
}

// openAutoRun 写入启动记录；记录库打不开时返回错误，由调用方决定是否继续。
func openAutoRun(cfg *config.Config, options AutoOptions, started time.Time, services autoServices) (*autoRun, error) {
	store, err := services.openStore(cfg)
	if err != nil {
		return nil, err
	}
	run := &autoRun{store: store, account: cfg.AccountKey(), now: services.now,
		record: runstore.Run{StartedAt: started, Version: options.Version, PID: os.Getpid()}}
	id, err := store.StartRun(run.account, run.record)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	run.record.ID = id
	if options.DryRun {
		run.record.Notify = "未发送（演练）"
	}
	return run, nil
}

func (r *autoRun) close() {
	if r != nil {
		_ = r.store.Close()
	}
}

// plan 记下随机等待的时长与计划签到时刻。
func (r *autoRun) plan(target time.Time, waitSeconds int) {
	if r == nil {
		return
	}
	r.record.WaitSeconds, r.record.PlannedAt = waitSeconds, target
	if err := r.store.SetRunPlan(r.account, r.record); err != nil {
		r.logStoreError(err)
	}
}

// paused 返回覆盖 at 这一天这个场次的暂停规则说明；没有暂停时返回空串。
// 读规则出错时返回错误：调用方必须按「不能确认」处理，不能当成没暂停。
func (r *autoRun) paused(at time.Time, slot int) (string, error) {
	if r == nil {
		return "", nil
	}
	rules, err := r.store.ListPauses(r.account, at.Format(time.DateOnly))
	if err != nil {
		return "", err
	}
	matched := runstore.MatchingPauses(rules, at.Format(time.DateOnly), slot)
	if len(matched) == 0 {
		return "", nil
	}
	texts := make([]string, 0, len(matched))
	for _, rule := range matched {
		text := rule.RangeText()
		if rule.Reason != "" {
			text += "，理由：" + rule.Reason
		}
		texts = append(texts, text)
	}
	return strings.Join(texts, "；"), nil
}

// mark 记下结果代码、场次与原因；之后的 mark 会覆盖之前的。
func (r *autoRun) mark(outcome string, slot int, reason string) {
	if r == nil {
		return
	}
	r.record.Outcome, r.record.Slot, r.record.Reason = outcome, slot, reason
}

// sendNotify 发出这条通知并记下结果：调用过就算一次尝试。
// 通知层给的是三态结果（已发出 / 渠道没配凭据 / 发了没成功），原样记进执行记录，
// 免得把「压根没发」记成「发送失败」。
func (r *autoRun) sendNotify(send func() notify.Outcome) {
	if r == nil {
		return
	}
	r.notifyAttempts++
	r.record.Notify = send().String()
}

// finish 收尾：把结果补到启动记录上。记录库写不进去只写日志，不影响已完成的签到。
func (r *autoRun) finish() {
	if r == nil {
		return
	}
	if r.record.Outcome == "" {
		r.record.Outcome = runstore.StatusIncomplete
	}
	// 压根没尝试发通知的运行（锁被占用等）写明「未发送」，
	// 别留一个空字段看着像故障，也别把没发出去说成发送失败。
	if r.notifyAttempts == 0 && r.record.Notify == "" {
		if r.record.Outcome == runstore.StatusSkipped {
			r.record.Notify = "未发送（跳过）"
		} else {
			r.record.Notify = "未发送"
		}
	}
	r.record.EndedAt = r.now()
	if err := r.store.FinishRun(r.account, r.record); err != nil {
		r.logStoreError(err)
	}
}

func (r *autoRun) logStoreError(err error) {
	log.Verbose(fmt.Sprintf("本地记录库写入失败: %v", err))
}

// SlotAt 按时刻判断这是哪一场：上午算上班卡，其余算下班卡，与 DecideSlot 的口径一致。
func SlotAt(cfg *config.Config, now time.Time) int {
	if now.Hour() < cfg.MorningSlotEndHour {
		return api.ShiftOnDuty
	}
	return api.ShiftOffDuty
}

// 凭据锁与考勤身份锁采用相同的收尾分类。锁已被占用说明另一进程正在处理。
func (r *autoRun) lockFailure(slot int, err error) {
	if errors.Is(err, ErrConcurrentCheckin) {
		r.mark(runstore.StatusSkipped, slot, "同一账号正在签到，本次跳过")
		return
	}
	r.mark(runstore.StatusFailed, slot, "无法获取本机签到锁，本次未提交")
}
