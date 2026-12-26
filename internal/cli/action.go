package cli

import (
	"errors"
	"fmt"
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
	token := cfg.Token
	valid, reason := auth.TokenIsValid(cfg, token, !options.NoProbe)
	if valid {
		log.Verbose(fmt.Sprintf("token 检查：%s", reason))
	}
	if !valid {
		if action == "doctor" {
			printCredentialProblem(cfg, reason)
			return 1
		}
		if auth.HasToken(cfg) {
			fmt.Printf("token 检查：%s\n", reason)
		}
		_, newToken, err := auth.LoginForTokenAndTicket(cfg)
		if err != nil {
			if errors.Is(err, auth.ErrNotLoggedIn) {
				printNotLoggedIn(cfg, err.Error())
				return 1
			}
			// auth 包返回的错误自带「登录失败」前缀，这里不要再套一层。
			fmt.Printf("%v\n", err)
			return 1
		}
		if err := config.SaveValue(cfg, "QMC_ATTENDANCE_TOKEN", newToken); err != nil {
			fmt.Printf("保存 token 失败: %v\n", err)
			return 1
		}
		token = newToken
		fmt.Println("已获取新的考勤 token，并写入 .env")
	}
	// doctor 只回答「凭据还能不能用」，拿到结论就收工。
	if action == "doctor" {
		fmt.Printf("凭据可用：%s\n", reason)
		printNotifyChannel(cfg)
		return 0
	}
	// 查今天的记录不需要坐标：记录来自考勤组，跟当前在哪没关系。
	if action == "status" {
		return runStatus(cfg, token, options)
	}

	client := api.NewAttendanceClient(cfg.Referer, token, flow.APITimeout)
	// 只剩 notify-test 了，它自己会查一次状态。
	return runNotifyTest(cfg, client, options, token)
}

// runStatus 打印今天的签到记录。
func runStatus(cfg *config.Config, token string, options Options) int {
	client := api.NewAttendanceClient(cfg.Referer, token, flow.APITimeout)
	result, err := client.QueryClock()
	if err != nil {
		printFetchFailure(cfg, err)
		return 1
	}
	state, _ := result["result"].(map[string]any)
	if state == nil {
		state = map[string]any{}
	}
	// 组织 id 从 .env 里读（qmc login 时写入的）；
	// .env 里没有就退回考勤接口 get/user 带的 companyId（同一个值）。
	printCheckinRecords(state, cfg, flow.LocalOwnDepartment(cfg.EnvFile), options.JSONOut)
	return 0
}

// printCheckinRecords 打印今天的签到记录；jsonOut 为真时输出结构化结果。
func printCheckinRecords(state map[string]any, cfg *config.Config, ownDepartment flow.OwnDepartmentFunc, jsonOut bool) {
	enriched := flow.EnrichStatus(cfg, state, ownDepartment)
	profile := enriched.Profile
	records := api.ParseCheckinRecords(state)
	if jsonOut {
		printJSON(map[string]any{"profile": profile, "records": records, "today_summary": enriched.Summary})
		return
	}
	fmt.Printf("用户 %s（单位：%s<%s>，部门：%s<%s>）今日签到记录：\n",
		profile.DisplayName(), api.OrDash(profile.Company), api.OrDash(profile.OrgID),
		api.OrDash(profile.Depart), api.OrDash(profile.DepartID))
	if profile.OrgID != "" {
		fmt.Printf("  组织 id： %s\n", profile.OrgID)
	}
	if len(records) == 0 {
		fmt.Println("  （今天还没有签到记录）")
		return
	}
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
	fmt.Println(enriched.Summary.Text)
}

// printNotifyChannel 告诉用户当前用的是哪个通知渠道，以及凭据配好了没有。
// 一次只发一个渠道：NOTIFY_CHANNEL 选谁就发谁，不自动换渠道。
func printNotifyChannel(cfg *config.Config) {
	label := notifyChannelLabel(cfg.NotifyChannel)
	ready := false
	switch cfg.NotifyChannel {
	case config.ChannelFeishu:
		ready = cfg.FeishuWebhookURL != ""
	case config.ChannelDingTalk:
		ready = cfg.DingTalkWebhookURL != ""
	default:
		ready = cfg.TelegramToken != "" && cfg.TelegramChatID != ""
	}
	fmt.Printf("通知渠道：%s（凭据%s）\n", label, map[bool]string{true: "已配置", false: "未配置"}[ready])
}

// runNotifyTest 发一条示例通知，确认当前选中的通知渠道是通的。
// 没有坐标也能跑：照样查一次今日状态，预览里省略坐标与考勤点。
func runNotifyTest(cfg *config.Config, client *api.AttendanceClient, options Options, token string) int {
	result, err := client.QueryClock()
	if err != nil {
		fmt.Printf("失败: %v\n", err)
		return 1
	}
	state, _ := result["result"].(map[string]any)
	if state == nil {
		state = map[string]any{}
	}
	// 按名称选考勤点；选不出来时预览里就不带地点。
	place, _ := api.ResolvePlace(state, cfg.PlaceName)
	var coords *[2]float64
	if place != nil {
		center, _ := geo.PlaceCenter(place)
		coords = &[2]float64{center[0], center[1]}
	}
	slot, reason, _ := flow.DecideSlot(cfg, state, time.Now())
	offset := float64(0)
	notification := notify.BuildResultMessage(notify.ResultOptions{
		Title:      "🧪 量子密信通知预览",
		Reason:     reason,
		State:      state,
		Slot:       slot,
		HasSlot:    true,
		Place:      place,
		Coords:     coords,
		OffsetM:    &offset,
		WindowDesc: "上班卡窗口 08:05 - 08:20（示例）",
		Token:      token,
		DayType:    workday.DayType(cfg),
	})
	if !notify.SendResult(cfg, notification) {
		fmt.Printf("通知发送: 失败（未配置 %s 凭据？）\n", notifyChannelLabel(cfg.NotifyChannel))
		return 1
	}
	fmt.Println("通知发送: 成功")
	return 0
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
