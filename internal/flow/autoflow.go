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
}

type autoServices struct {
	now       func() time.Time
	waitUntil func(time.Time)
	workday   func(*config.Config) (bool, string)
	warmup    func(*config.Config, float64) (string, string)
	token     func(*config.Config, bool) (string, error)
	client    func(*config.Config, string) CheckinClient
	notify    func(*config.Config, notify.Message) bool
}

// RunAuto 是 qmc att auto 的主流程。
func RunAuto(cfg *config.Config, options AutoOptions) int {
	return runAuto(cfg, options, autoServices{
		now: time.Now, waitUntil: func(target time.Time) { time.Sleep(time.Until(target)) },
		workday: workday.Check, warmup: auth.WarmupToken, token: auth.EnsureToken,
		client: func(cfg *config.Config, token string) CheckinClient {
			return api.NewAttendanceClient(cfg.Referer, token, APITimeout)
		}, notify: notify.SendResult,
	})
}

func runAuto(cfg *config.Config, options AutoOptions, services autoServices) int {
	// 后注册的签到锁先释放，慢通知不会延长账号和考勤身份的互斥时间。
	var pending *notify.ResultOptions
	defer func() {
		if pending != nil && !options.DryRun {
			services.notify(cfg, notify.BuildResultMessage(*pending))
		}
	}()
	log.Info(strings.Repeat("=", 50))
	log.Info("量子密信命令行工具")

	windowDesc := ""
	var runStart time.Time
	if !options.NoDelay {
		now := services.now()
		plan := workday.Plan(cfg, now)
		windowDesc = plan.Description
		if plan.Description != "" {
			log.Info(fmt.Sprintf("🎲 签到时刻区间：%s", plan.Description))
		}
		if plan.Delay > 0 {
			log.Info(fmt.Sprintf("   计划签到时刻 %s，等待 %d 分 %d 秒", plan.Target.Format("15:04:05"), plan.Delay/60, plan.Delay%60))
			runStart = now
			services.waitUntil(plan.Target)
		} else if plan.HasTarget {
			log.Info(fmt.Sprintf("   计划签到时刻 %s，已过该时刻，立刻执行", plan.Target.Format("15:04:05")))
		}
	}
	// 随机等待期间允许手动签到。唤醒后先按凭据互斥，再查询考勤身份。
	release, err := BeginCheckin(cfg, options.DryRun)
	if err != nil {
		log.Info(err.Error())
		return 1
	}
	defer release()

	awake := services.now()
	if runStart.IsZero() {
		runStart = awake
	}
	log.Info(fmt.Sprintf("🕐 实际签到时刻: %s", awake.Format(time.DateTime)))

	isWorkday, dayType := services.workday(cfg)
	if !isWorkday {
		log.Info(fmt.Sprintf("🌴 非工作日（%s），本次跳过", dayType))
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
		pending = &notify.ResultOptions{Title: "❌ 量子密信签到失败", Reason: reason, Error: err.Error(), DayType: dayType}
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
		pending = &notify.ResultOptions{Title: "ℹ️ 量子密信签到跳过", Reason: reason, State: state, Token: token, DayType: dayType}
		return 0
	}

	picked, err := client.PickVerifiedLocation(ctx, state, cfg.JitterRatio, cfg.PlaceName, cfg.LocationJitter, LocationTries, slot)
	if err != nil {
		log.Info(fmt.Sprintf("❌ %v", err))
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
		return 0
	}

	finalState, err := (submission{slot: slot, before: state, started: started, now: services.now}).submit(ctx, client, picked)
	if err != nil {
		log.Info(fmt.Sprintf("❌ 签到失败: %v", err))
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
		unconfirmed := resultOptions(fmt.Sprintf("⚠️ 量子密信%s签到已提交（结果未确认）", label))
		unconfirmed.Reason = "提交结果未确认，已按提交收尾；请先用 qmc att status 核实，再决定是否手动补打"
		pending = &unconfirmed
		return 0
	}
	log.Info("✅ 签到成功")
	success := resultOptions(fmt.Sprintf("✅ 量子密信%s签到成功", label))
	success.State = finalState
	pending = &success
	return 0
}
