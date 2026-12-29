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
	now     func() time.Time
	workday func(*config.Config) (bool, string)
	warmup  func(*config.Config, float64) (string, string)
	token   func(*config.Config, bool) (string, error)
	client  func(*config.Config, string) CheckinClient
	notify  func(*config.Config, notify.Message) bool
}

// RunAuto 是 qmc att auto 的主流程。
func RunAuto(cfg *config.Config, options AutoOptions) int {
	return runAuto(cfg, options, autoServices{
		now: time.Now, workday: workday.Check, warmup: auth.WarmupToken, token: auth.EnsureToken,
		client: func(cfg *config.Config, token string) CheckinClient {
			return api.NewAttendanceClient(cfg.Referer, token, APITimeout)
		}, notify: notify.SendResult,
	})
}

func runAuto(cfg *config.Config, options AutoOptions, services autoServices) int {
	send := func(result notify.ResultOptions) {
		if !options.DryRun {
			services.notify(cfg, notify.BuildResultMessage(result))
		}
	}
	release, err := BeginCheckin(cfg, options.DryRun)
	if err != nil {
		log.Info(err.Error())
		return 1
	}
	defer release()

	log.Info(strings.Repeat("=", 50))
	log.Info("量子密信命令行工具")
	log.Info(fmt.Sprintf("时间: %s", services.now().Format("2006-01-02 15:04:05")))

	windowDesc := ""
	if !options.NoDelay {
		plan := workday.Plan(cfg, services.now())
		windowDesc = plan.Description
		if plan.Description != "" {
			log.Info(fmt.Sprintf("🎲 签到时刻区间：%s", plan.Description))
		}
		if plan.Delay > 0 {
			log.Info(fmt.Sprintf("   计划签到时刻 %s，等待 %d 分 %d 秒", plan.Target.Format("15:04:05"), plan.Delay/60, plan.Delay%60))
			time.Sleep(time.Until(plan.Target))
		} else if plan.HasTarget {
			log.Info(fmt.Sprintf("   计划签到时刻 %s，已过该时刻，立刻执行", plan.Target.Format("15:04:05")))
		}
	}
	log.Info(fmt.Sprintf("🕐 实际签到时刻: %s", services.now().Format("15:04:05")))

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
		send(notify.ResultOptions{
			Title:   "🌴 量子密信签到跳过",
			Reason:  fmt.Sprintf("非工作日（%s）", dayType),
			DayType: dayType,
			Error:   warmupError,
			Note:    warmupInfo,
		})
		return 0
	}
	log.Info(fmt.Sprintf("📊 今日状态: %s", dayType))

	if now := services.now(); now.Hour() < cfg.MorningSlotEndHour {
		limit := clock.ParseHM(cfg.MorningDeadline, config.DefaultMorningDeadline)
		deadline := time.Date(now.Year(), now.Month(), now.Day(), limit.Hour, limit.Minute, 0, 0, now.Location())
		if now.After(deadline) {
			reason := fmt.Sprintf("已过上班卡截止时间 %02d:%02d（当前 %s），本次跳过", limit.Hour, limit.Minute, now.Format("15:04"))
			log.Info(fmt.Sprintf("⏰ %s", reason))
			send(notify.ResultOptions{Title: "⏰ 量子密信签到跳过", Reason: reason, DayType: dayType})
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
		send(notify.ResultOptions{Title: "❌ 量子密信签到失败", Reason: reason, Error: err.Error(), DayType: dayType})
		return 1
	}

	client := services.client(cfg, token)
	ctx := context.Background()
	state, err := QueryState(ctx, client)
	if err != nil {
		log.Info(fmt.Sprintf("❌ 查询今日签到状态失败: %v", err))
		send(notify.ResultOptions{Title: "❌ 量子密信签到失败", Reason: "查询今日签到状态失败", Error: err.Error(), DayType: dayType})
		return 1
	}

	if !options.DryRun {
		unlock, err := lockAttendance(cfg, state)
		if err != nil {
			log.Info(err.Error())
			return 1
		}
		defer unlock()
	}
	started := services.now()
	slot, reason, shouldRun := DecideSlot(cfg, state, started)
	log.Info(fmt.Sprintf("场次判断: %s", reason))
	if !shouldRun {
		send(notify.ResultOptions{Title: "ℹ️ 量子密信签到跳过", Reason: reason, State: state, Token: token, DayType: dayType})
		return 0
	}

	picked, err := client.PickVerifiedLocation(ctx, state, cfg.JitterRatio, cfg.PlaceName, cfg.LocationJitter, LocationTries, slot)
	if err != nil {
		log.Info(fmt.Sprintf("❌ %v", err))
		send(notify.ResultOptions{Title: "❌ 量子密信签到失败", Reason: "选不出考勤点", Error: err.Error(), DayType: dayType})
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

	finalState, err := (submission{slot: slot, before: state, started: started, now: services.now, sleep: time.Sleep}).submit(ctx, client, picked)
	if err != nil {
		log.Info(fmt.Sprintf("❌ 签到失败: %v", err))
		failure := resultOptions("❌ 量子密信签到失败")
		failure.Error = err.Error()
		send(failure)
		return 1
	}
	log.Info("✅ 签到成功")

	label := "下班卡"
	if slot == api.ShiftOnDuty {
		label = "上班卡"
	}
	if finalState == nil {
		log.Info("签到后复查未取得新记录")
	}
	success := resultOptions(fmt.Sprintf("✅ 量子密信%s签到成功", label))
	success.State = finalState
	send(success)
	return 0
}
