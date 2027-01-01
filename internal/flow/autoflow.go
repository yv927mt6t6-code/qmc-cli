package flow

import (
	"context"
	"errors"
	"fmt"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/geo"
	"qmc-attendance/internal/log"
	"qmc-attendance/internal/notify"
	"qmc-attendance/internal/runstore"
	"qmc-attendance/internal/workday"
	"strings"
	"time"
)

// APITimeout 考勤接口的默认超时。
const APITimeout = 15 * time.Second

// 提交签到与随机取点的最多尝试次数。
const (
	SubmitAttempts = 3
	LocationTries  = 5
)

// AutoOptions 是 qmc att auto 的运行参数。
type AutoOptions struct {
	DryRun  bool
	NoDelay bool
	NoProbe bool
	// Version 是构建时注入的版本号，记进执行记录。
	Version string
}

type autoServices struct {
	now        func() time.Time
	waitUntil  func(time.Time)
	retrySleep func(time.Duration)
	workday    func(*config.Config) (bool, string)
	warmup     func(*config.Config, float64) (string, string)
	token      func(*config.Config, bool) (string, error)
	client     func(*config.Config, string) CheckinClient
	// notify 发出通知并回报结果：已发出 / 渠道没配凭据 / 发了没成功。
	notify    func(*config.Config, notify.Message) notify.Outcome
	openStore func(*config.Config) (*runstore.Store, error)
}

// RunAuto 是 qmc att auto 的主流程。
func RunAuto(cfg *config.Config, options AutoOptions) int {
	return runAuto(cfg, options, autoServices{
		now: time.Now, waitUntil: func(target time.Time) { time.Sleep(time.Until(target)) },
		workday: workday.Check, warmup: auth.WarmupToken, token: auth.EnsureToken,
		client: func(cfg *config.Config, token string) CheckinClient {
			return api.NewAttendanceClient(cfg.Referer, token, APITimeout)
		}, notify: notify.SendResult, openStore: openRunStore,
	})
}

var (
	errAutoPaused   = errors.New("已暂停自动签到")
	errPauseUnknown = errors.New("无法确认暂停规则")
)

func runAuto(cfg *config.Config, options AutoOptions, services autoServices) int {
	if services.openStore == nil {
		services.openStore = openRunStore
	}
	bootAt := services.now()
	bootAccount, bootOrg, bootSlot := cfg.AccountKey(), cfg.OrgID, SlotAt(cfg, bootAt)
	checkRound := func(at time.Time) error {
		if cfg.AccountKey() != bootAccount || cfg.OrgID != bootOrg || at.Format(time.DateOnly) != bootAt.Format(time.DateOnly) || SlotAt(cfg, at) != bootSlot {
			return errors.New("账号、组织、日期或场次已变化，停止本轮")
		}
		return cfg.CheckCurrent()
	}
	// 启动时先登记一条执行记录；记录库打不开时演练照常继续（它不提交），
	// 真实签到则不能确认今天有没有暂停，宁可停下也不静默提交。
	run, storeErr := openAutoRun(cfg, options, bootAt, services)
	if storeErr != nil {
		log.Info(fmt.Sprintf("⚠️ 本地记录库不可用：%v", storeErr))
		if !options.DryRun {
			services.notify(cfg, notify.BuildResultMessage(notify.ResultOptions{
				Title: "❌ 量子密信签到失败", Reason: "无法打开本地记录库，不能确认是否已暂停，本次未提交", Error: storeErr.Error()}))
			return 1
		}
	}
	if run != nil {
		defer run.close()
	}
	// 后注册的签到锁先释放，慢通知不会延长账号和考勤身份的互斥时间。
	var pending *notify.ResultOptions
	defer func() {
		if pending != nil && !options.DryRun {
			// 这里确实调用了发送：结果原样记进执行记录，
			// 压根没走到这一步的运行由 finish 记成「未发送」。
			run.sendNotify(func() notify.Outcome { return services.notify(cfg, notify.BuildResultMessage(*pending)) })
		}
		run.finish()
	}()
	// 执行前与随机等待后各查一次暂停规则：等待期间新加的暂停同样生效。
	checkPause := func(at time.Time, slot int) error {
		reason, err := run.paused(at, slot)
		if err != nil {
			log.Info(fmt.Sprintf("❌ 无法确认暂停规则，本次不提交: %v", err))
			run.mark(runstore.StatusFailed, slot, "无法确认暂停规则，本次未提交")
			pending = &notify.ResultOptions{Title: "❌ 量子密信签到失败", Reason: "无法确认暂停规则，本次未提交", Error: err.Error()}
			return errPauseUnknown
		}
		if reason == "" {
			return nil
		}
		log.Info("⏸️ 已暂停自动签到，本次跳过")
		run.mark(runstore.StatusSkipped, slot, "已暂停自动签到")
		pending = &notify.ResultOptions{Title: "⏸️ 量子密信签到跳过", Reason: "已暂停自动签到（" + reason + "）"}
		return errAutoPaused
	}
	pauseExit := func(err error) int {
		if errors.Is(err, errAutoPaused) {
			return 0
		}
		return 1
	}
	if err := checkPause(bootAt, SlotAt(cfg, bootAt)); err != nil {
		return pauseExit(err)
	}
	log.Info(strings.Repeat("=", 50))
	log.Info("量子密信命令行工具")

	windowDesc := ""
	var runStart time.Time
	plan := workday.RandomStartPlan{}
	if !options.NoDelay {
		now := services.now()
		plan = workday.Plan(cfg, now)
		windowDesc = plan.Description
		run.plan(plan.Target, plan.Delay)
		if plan.Description != "" {
			log.Info(fmt.Sprintf("🎲 签到时刻区间：%s", plan.Description))
		}
		if plan.Delay > 0 {
			log.Info(fmt.Sprintf("   计划签到时刻 %s，等待 %d 分 %d 秒", plan.Target.Format("15:04:05"), plan.Delay/60, plan.Delay%60))
			runStart = now
			services.waitUntil(plan.Target)
			awake := services.now()
			if err := checkPause(awake, SlotAt(cfg, awake)); err != nil {
				return pauseExit(err)
			}
		} else if plan.HasTarget {
			log.Info(fmt.Sprintf("   计划签到时刻 %s，已过该时刻，立刻执行", plan.Target.Format("15:04:05")))
		}
	}
	// 随机等待期间允许手动签到。唤醒后先按凭据互斥，再查询考勤身份。
	release, err := BeginCheckin(cfg, options.DryRun)
	if err != nil {
		log.Info(err.Error())
		run.lockFailure(SlotAt(cfg, services.now()), err)
		return 1
	}
	defer release()

	awake := services.now()
	if err := checkRound(awake); err != nil {
		run.mark(runstore.StatusFailed, bootSlot, err.Error())
		log.Info(err.Error())
		return 1
	}
	if runStart.IsZero() {
		runStart = awake
	}
	log.Info(fmt.Sprintf("🕐 实际签到时刻: %s", awake.Format(time.DateTime)))

	isWorkday, dayType := services.workday(cfg)
	if !isWorkday {
		log.Info(fmt.Sprintf("🌴 非工作日（%s），本次跳过", dayType))
		run.mark(runstore.StatusSkipped, SlotAt(cfg, awake), "非工作日")
		if options.DryRun {
			return 0
		}
		_, warmupNote := services.warmup(cfg, auth.WarmupAheadHours)
		if warmupNote != "" {
			log.Info(fmt.Sprintf("🔧 %s", warmupNote))
		}
		isError := strings.HasPrefix(warmupNote, "🚨") || strings.HasPrefix(warmupNote, "保活失败")
		warmupError := ""
		warmupInfo := ""
		if isError {
			warmupError = warmupNote
		} else if warmupNote != "" {
			warmupInfo = warmupNote
		}
		pending = &notify.ResultOptions{
			Title:   "🌴 量子密信签到跳过",
			Reason:  fmt.Sprintf("非工作日（%s）", dayType),
			DayType: dayType,
			Error:   warmupError,
			Note:    warmupInfo,
		}
		return 0
	}
	log.Info(fmt.Sprintf("📊 今日状态: %s", dayType))

	if now := services.now(); now.Hour() < cfg.MorningSlotEndHour {
		limit := clock.ParseHM(cfg.MorningDeadline, config.DefaultMorningDeadline)
		deadline := time.Date(now.Year(), now.Month(), now.Day(), limit.Hour, limit.Minute, 0, 0, now.Location())
		if now.After(deadline) {
			reason := fmt.Sprintf("已过上班卡截止时间 %02d:%02d（当前 %s），本次跳过", limit.Hour, limit.Minute, now.Format("15:04"))
			log.Info(fmt.Sprintf("⏰ %s", reason))
			run.mark(runstore.StatusSkipped, api.ShiftOnDuty, "已过上班卡截止时间")
			pending = &notify.ResultOptions{Title: "⏰ 量子密信签到跳过", Reason: reason, DayType: dayType}
			return 0
		}
		log.Info(fmt.Sprintf("⏰ 上班卡场次（当前 %s），未超过截止时间 %02d:%02d", now.Format("15:04"), limit.Hour, limit.Minute))
	}

	token, err := services.token(cfg, !options.NoProbe)
	if err != nil {
		reason := "拿不到可用的考勤 token"
		if errors.Is(err, auth.ErrNotLoggedIn) {
			reason = "未登录：先跑 qmc login 登录，再重试"
		}
		log.Info(fmt.Sprintf("❌ %s: %v", reason, err))
		run.mark(runstore.StatusFailed, SlotAt(cfg, services.now()), reason)
		pending = &notify.ResultOptions{Title: "❌ 量子密信签到失败", Reason: reason, Error: err.Error(), DayType: dayType}
		return 1
	}

	if err := checkRound(services.now()); err != nil {
		run.mark(runstore.StatusFailed, bootSlot, err.Error())
		log.Info(err.Error())
		return 1
	}
	client := services.client(cfg, token)
	ctx := context.Background()
	initial, err := QueryState(ctx, client)
	state := initial
	if err == nil && !options.DryRun {
		// 同一考勤身份可能使用不同凭据。拿到身份锁后再读一次，避免用锁前的旧记录提交。
		unlock, lockErr := lockAttendance(cfg, initial)
		if lockErr != nil {
			log.Info(lockErr.Error())
			run.lockFailure(SlotAt(cfg, services.now()), lockErr)
			return 1
		}
		defer unlock()
		state, err = QueryState(ctx, client)
		if err == nil && attendanceIdentity(cfg, initial) != attendanceIdentity(cfg, state) {
			err = errors.New("考勤身份已变化，请重新查询")
		}
	}
	if err != nil {
		log.Info(fmt.Sprintf("❌ 查询今日签到状态失败: %v", err))
		run.mark(runstore.StatusFailed, SlotAt(cfg, bootAt), "查询今日签到状态失败")
		pending = &notify.ResultOptions{Title: "❌ 量子密信签到失败", Reason: "查询今日签到状态失败", Error: err.Error(), DayType: dayType}
		return 1
	}

	started := services.now()
	slot, reason, shouldRun := DecideSlot(cfg, state, started)
	if !options.DryRun && shouldRun && autoRecordChanged(slot, initial, state, runStart, started) {
		reason, shouldRun = "等待或查询期间签到记录发生变化，本次跳过", false
	}
	log.Info(fmt.Sprintf("场次判断: %s", reason))
	if !shouldRun {
		summary := "不在有效签到时段"
		if strings.Contains(reason, "已打过") {
			summary = "该场次已打过"
		} else if strings.Contains(reason, "记录发生变化") {
			summary = "签到记录已变化"
		} else if strings.Contains(reason, "截止时间") {
			summary = "已过上班卡截止时间"
		}
		run.mark(runstore.StatusSkipped, SlotAt(cfg, started), summary)
		pending = &notify.ResultOptions{Title: "ℹ️ 量子密信签到跳过", Reason: reason, State: state, Token: token, DayType: dayType}
		return 0
	}

	picked, err := client.PickVerifiedLocation(ctx, state, cfg.JitterRatio, cfg.PlaceName, cfg.LocationJitter, LocationTries, slot)
	if err != nil {
		log.Info(fmt.Sprintf("❌ %v", err))
		run.mark(runstore.StatusFailed, slot, "选不出考勤点")
		pending = &notify.ResultOptions{Title: "❌ 量子密信签到失败", Reason: "选不出考勤点", Error: err.Error(), DayType: dayType}
		return 1
	}
	log.Info(fmt.Sprintf("📍 %s", picked.Detail))
	offset := geo.DistanceM(picked.Center[0], picked.Center[1], picked.Lng, picked.Lat)
	coords := [2]float64{picked.Lng, picked.Lat}
	// 这一条流程之后的三种通知（演练 / 失败 / 成功）共用同一份上下文。
	resultOptions := func(title string) notify.ResultOptions {
		return notify.ResultOptions{
			Title:      title,
			Reason:     reason,
			State:      state,
			Slot:       slot,
			HasSlot:    true,
			Place:      picked.Place,
			Coords:     &coords,
			OffsetM:    &offset,
			WindowDesc: windowDesc,
			Token:      token,
			DayType:    dayType,
		}
	}

	if options.DryRun {
		log.Info("--dry-run：跳过提交和通知")
		run.mark(runstore.StatusSkipped, slot, "--dry-run 演练，未提交")
		return 0
	}
	version := CheckinVersion(cfg, state, started, cfg.PlaceName)
	request := submission{slot: slot, before: state, started: started, now: services.now, sleep: services.retrySleep,
		beforePost: func(at time.Time) error {
			if err := checkRound(at); err != nil {
				return err
			}
			if err := checkPause(at, slot); err != nil {
				return err
			}
			fresh, err := QueryState(ctx, client)
			if err != nil {
				return errors.New("提交前复查失败")
			}
			at = services.now()
			if err := checkRound(at); err != nil {
				return err
			}
			if err := checkPause(at, slot); err != nil {
				return err
			}
			next, _, ok := DecideSlot(cfg, fresh, at)
			if !ok || next != slot || slot != bootSlot || version != CheckinVersion(cfg, fresh, at, cfg.PlaceName) || autoRecordChanged(slot, state, fresh, runStart, at) {
				return errors.New("场次、截止时间或签到记录已变化，停止提交")
			}
			return nil
		}}
	finalState, err := request.submit(ctx, client, picked)
	if errors.Is(err, errAutoPaused) || errors.Is(err, errPauseUnknown) {
		return pauseExit(err)
	}
	uncertain := errors.Is(err, ErrUnconfirmed)
	if err != nil && !uncertain {
		log.Info("❌ 签到提交失败")
		run.mark(runstore.StatusFailed, slot, "签到提交失败")
		run.record.Submit = "提交失败"
		failure := resultOptions("❌ 量子密信签到失败")
		failure.Error = err.Error()
		pending = &failure
		return 1
	}
	label := "下班卡"
	if slot == api.ShiftOnDuty {
		label = "上班卡"
	}
	// 提交请求成功但复查认不出本次记录时，submit 返回 nil 状态：结果不明。
	// 那次 POST 可能已被服务端受理，auto 按已提交收尾，绝不自动重试；
	// 用户先用 qmc att status 核实，再决定是否手动补打。
	if finalState == nil {
		log.Info("⚠️ 签到结果未确认，已按提交收尾，请先用 qmc att status 核实")
		run.mark(runstore.StatusUnconfirmed, slot, "提交结果未确认，已按提交收尾")
		run.record.Submit = "已提交"
		run.record.Review = "复查未确认"
		unconfirmed := resultOptions(fmt.Sprintf("⚠️ 量子密信%s签到已提交（结果未确认）", label))
		unconfirmed.Reason = "提交结果未确认，请先用 qmc att status 核实，再决定是否手动补打"
		if uncertain {
			run.record.Submit = "受理状态未知"
			run.record.Reason = "提交结果未确认，请先用 qmc att status 核实"
			unconfirmed.Title = "⚠️ 量子密信签到结果未确认"
			unconfirmed.Reason = "服务端是否受理未知，请先用 qmc att status 核实，勿重复提交"
		}
		pending = &unconfirmed
		return 0
	}
	log.Info("✅ 签到成功")
	run.mark(runstore.StatusSuccess, slot, "签到成功")
	run.record.Submit = "已提交"
	run.record.Review = "复查已确认"
	success := resultOptions(fmt.Sprintf("✅ 量子密信%s签到成功", label))
	success.State = finalState
	pending = &success
	return 0
}
