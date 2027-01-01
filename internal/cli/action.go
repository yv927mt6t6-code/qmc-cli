package cli

import (
	"context"
	"fmt"
	"os"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/flow"
	"qmc-attendance/internal/geo"
	"qmc-attendance/internal/log"
	"qmc-attendance/internal/notify"
	"qmc-attendance/internal/workday"
	"time"
)

// RunAction 处理 doctor / status / notify-test。
func RunAction(cfg *config.Config, action string, options Options) int {
	// notify-test 先看通知配置能不能用：配置不可用就直接失败返回，
	// 不去查考勤、查节假日，也不探测考勤凭据 —— 这条路径一个请求都不该发。
	// 演练只看预览，允许配置还没配好。
	if action == "notify-test" && !options.DryRun {
		if ok, reason := notify.CheckConfigured(cfg); !ok {
			printNotifyUnusable(cfg, reason, options)
			return 1
		}
	}
	token := cfg.Token
	valid, reason := auth.TokenIsValid(cfg, token, !options.NoProbe)
	if valid {
		log.Verbose(fmt.Sprintf("token 检查：%s", reason))
	}
	if !valid {
		if action == "doctor" && options.JSONOut {
			printJSON(map[string]any{"valid": false, "reason": reason})
			return 1
		}
		if action == "doctor" || auth.CheckIdentity(cfg) != nil {
			printCredentialProblem(cfg, reason)
			return 1
		}
		if auth.HasToken(cfg) && !options.JSONOut {
			fmt.Printf("token 检查：%s\n", reason)
		}
		_, newToken, err := loginForToken(cfg)
		if err != nil && !auth.ContactSyncFailed(newToken, err) {
			printFetchFailure(cfg, err)
			return 1
		}
		if saveErr := cfg.SaveLogin(newToken, false); saveErr != nil {
			fmt.Printf("保存 token 失败: %v\n", saveErr)
			return 1
		}
		token = newToken
		if err != nil {
			fmt.Fprintln(os.Stderr, "登录成功，但联系人同步失败")
		}
		if !options.JSONOut {
			fmt.Println("已获取新的考勤 token，并写入 .env")
		}
	}
	// doctor 只回答「凭据还能不能用」，拿到结论就收工。
	if action == "doctor" || auth.CheckIdentity(cfg) != nil {
		if options.JSONOut {
			printJSON(map[string]any{"valid": true, "reason": reason, "channel": notifyChannelLabel(cfg.NotifyChannel), "configured": notifyReady(cfg)})
			return 0
		}
		fmt.Printf("凭据可用：%s\n", reason)
		printNotifyChannel(cfg)
		return 0
	}
	// 查今天的记录不需要坐标：记录来自考勤组，跟当前在哪没关系。
	if action == "status" {
		return runStatus(cfg, token, options)
	}

	return runNotifyTest(cfg, options, token)
}

var queryStatus = func(cfg *config.Config, token string) (map[string]any, error) {
	return flow.QueryState(context.Background(), api.NewAttendanceClient(cfg.Referer, token, flow.APITimeout))
}

// statusNow 与 statusWorkday 让 status 的节假日判定可注入：
// 测试不联网，也不依赖跑测试那天是工作日还是休息日。
var (
	statusNow                            = time.Now
	statusWorkday flow.StatusWorkdayFunc = workday.CheckAt
)

// runStatus 打印今天的签到记录。
func runStatus(cfg *config.Config, token string, options Options) int {
	state, err := queryStatus(cfg, token)
	if err != nil {
		printFetchFailure(cfg, err)
		return 1
	}
	// 组织 id 从 .env 里读（qmc login 时写入的）；
	// .env 里没有就退回考勤接口 get/user 带的 companyId（同一个值）。
	printCheckinRecords(state, cfg, flow.LocalOwnDepartment(cfg), options.JSONOut)
	return 0
}

// printCheckinRecords 打印今天的签到记录；jsonOut 为真时输出结构化结果。
func printCheckinRecords(state map[string]any, cfg *config.Config, ownDepartment flow.OwnDepartmentFunc, jsonOut bool) {
	if jsonOut {
		// --json 时标准输出只能有 JSON：节假日判定的兜底提示改走标准错误。
		previous := log.Current()
		log.SetOutput(os.Stderr)
		defer log.SetOutput(previous)
	}
	enriched := flow.EnrichStatusAt(cfg, state, ownDepartment, statusNow(), statusWorkday)
	profile := enriched.Profile
	records := api.ParseCheckinRecords(state)
	if jsonOut {
		printJSON(map[string]any{"profile": profile, "records": records, "today_summary": enriched.Summary})
		return
	}
	fmt.Printf("用户 %s（单位：%s<%s>，部门：%s<%s>）今日签到记录：\n",
		profile.DisplayName(), api.OrDash(profile.Company), api.OrDash(profile.OrgID),
		api.OrDash(profile.Depart), api.OrDash(profile.DepartID))
	if len(records) == 0 {
		fmt.Println("  （今天还没有签到记录）")
	} else {
		for _, record := range records {
			fmt.Printf("  %s  %s  %s", record.Shift, api.OrDash(record.ClockTime), record.State)
			if record.NormalTime != "" {
				fmt.Printf("  正常时间 %s", record.NormalTime)
			}
			if record.Offset != "" && record.Offset != "与正常时间一致" {
				fmt.Printf("  · %s", record.Offset)
			}
			if record.OutWork {
				fmt.Print("  · 外勤")
			}
			if record.Way != "" {
				fmt.Printf("  · %s", record.Way)
			}
			if record.Address != "" {
				fmt.Printf("  · %s", record.Address)
			}
			fmt.Println()
		}
	}
	fmt.Println(enriched.Summary.Text)
}

// printNotifyChannel 告诉用户当前用的是哪个通知渠道，以及凭据配好了没有。
// 一次只发一个渠道：NOTIFY_CHANNEL 选谁就发谁，不自动换渠道。
func printNotifyChannel(cfg *config.Config) {
	label := notifyChannelLabel(cfg.NotifyChannel)
	ok, reason := notify.CheckConfigured(cfg)
	if ok {
		fmt.Printf("通知渠道：%s（配置可用）\n", label)
		return
	}
	fmt.Printf("通知渠道：%s（配置不可用：%s）\n", label, reason)
}

// notifyReady 判断当前通知渠道的配置能不能用（缺凭据或地址不对都算不能用）。
func notifyReady(cfg *config.Config) bool {
	ok, _ := notify.CheckConfigured(cfg)
	return ok
}

// runNotifyTest 发一条示例通知，确认当前选中的通知渠道是通的。
// 没有坐标也能跑：照样查一次今日状态，预览里省略坐标与考勤点。
// 只有真发出去才退出 0：配置不可用（缺凭据、地址格式不对）或发送失败都退出 1，
// 文本与 JSON 两种模式的退出码一致。
func runNotifyTest(cfg *config.Config, options Options, token string) int {
	// 先看通知配置能不能用：不可用就直接失败，
	// 后面查考勤、查节假日、发通知这些请求一个都不该发。
	if !options.DryRun {
		if ok, reason := notify.CheckConfigured(cfg); !ok {
			printNotifyUnusable(cfg, reason, options)
			return 1
		}
	}
	state, err := queryStatus(cfg, token)
	if err != nil {
		if options.JSONOut {
			printJSON(map[string]any{"error": err.Error()})
		} else {
			fmt.Printf("失败: %v\n", err)
		}
		return 1
	}
	if options.DryRun {
		if options.JSONOut {
			printJSON(map[string]any{"sent": false, "result": "未发送（演练）", "reason": "演练未发送",
				"channel": notifyChannelLabel(cfg.NotifyChannel), "dry_run": true})
		} else {
			fmt.Println("演练完成，已跳过通知发送")
		}
		return 0
	}
	notification := notifyPreview(cfg, token, state, time.Now())
	outcome := notify.SendResult(cfg, notification)
	reason := notifyOutcomeReason(cfg, outcome)
	if options.JSONOut {
		printJSON(map[string]any{"sent": outcome == notify.OutcomeSent, "result": outcome.String(), "reason": reason,
			"channel": notifyChannelLabel(cfg.NotifyChannel), "dry_run": false})
		if outcome != notify.OutcomeSent {
			return 1
		}
		return 0
	}
	switch outcome {
	case notify.OutcomeSent:
		fmt.Println("通知发送: 成功")
		return 0
	case notify.OutcomeNotConfigured:
		// 配置不可用：一个请求都没发出去，别写成「发送失败」。
		fmt.Printf("通知发送: 未发送（%s），请在 .env 里补齐或改正后再试\n", reason)
	default:
		fmt.Printf("通知发送: 发送失败（%s），请检查凭据与网络\n", notifyChannelLabel(cfg.NotifyChannel))
	}
	return 1
}

// notifyOutcomeReason 说明这次通知为什么没发出去：
// 配置不可用时给出缺哪项或地址哪里不对，发送失败时说明是平台拒收或网络异常。
func notifyOutcomeReason(cfg *config.Config, outcome notify.Outcome) string {
	switch outcome {
	case notify.OutcomeNotConfigured:
		if _, reason := notify.CheckConfigured(cfg); reason != "" {
			return reason
		}
		return "渠道配置不可用"
	case notify.OutcomeSent:
		return ""
	default:
		return "平台拒收或网络异常"
	}
}

// printNotifyUnusable 打印「通知配置不可用」并退出：
// 文本说清缺哪项、地址哪里不对，JSON 与正常模式字段一致。
func printNotifyUnusable(cfg *config.Config, reason string, options Options) {
	if options.JSONOut {
		printJSON(map[string]any{"sent": false, "result": notify.OutcomeNotConfigured.String(), "reason": reason,
			"channel": notifyChannelLabel(cfg.NotifyChannel), "dry_run": false})
		return
	}
	fmt.Printf("通知发送: 未发送（%s），请在 .env 里补齐或改正后再试\n", reason)
}

func notifyPreview(cfg *config.Config, token string, state map[string]any, now time.Time) notify.Message {
	// 按名称选考勤点；选不出来时预览里就不带地点。
	place, _ := api.ResolvePlace(state, cfg.PlaceName)
	var coords *[2]float64
	if place != nil {
		center, _ := geo.PlaceCenter(place)
		coords = &[2]float64{center[0], center[1]}
	}
	slot, reason, _ := flow.DecideSlot(cfg, state, now)
	window := ""
	switch slot {
	case api.ShiftOnDuty:
		window = fmt.Sprintf("上班卡窗口 %s - %s", cfg.MorningStart, cfg.MorningEnd)
	case api.ShiftOffDuty:
		window = fmt.Sprintf("下班卡窗口 %s - %s", cfg.EveningStart, cfg.EveningEnd)
	}
	offset := float64(0)
	_, dayType := workday.CheckAt(cfg, now)
	return notify.BuildResultMessage(notify.ResultOptions{
		Now:        now,
		Title:      "🧪 量子密信通知预览",
		Reason:     reason,
		State:      state,
		Slot:       slot,
		HasSlot:    slot != 0,
		Place:      place,
		Coords:     coords,
		OffsetM:    &offset,
		WindowDesc: window,
		Token:      token,
		DayType:    dayType,
	})
}

// notifyChannelLabel 把渠道配置值翻译成给人看的渠道名。
// 加载配置时已经把取值校验过了，这里没匹配上就按 Telegram 处理。
func notifyChannelLabel(channel string) string {
	switch channel {
	case config.ChannelFeishu:
		return "Feishu"
	case config.ChannelDingTalk:
		return "DingTalk"
	default:
		return "Telegram"
	}
}
