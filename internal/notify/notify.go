package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/geo"
	"qmc-attendance/internal/log"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// notifyTimeout 发送通知的超时。
const notifyTimeout = 30 * time.Second

// htmlEscaper 转义 Telegram HTML 模式里的特殊字符。
var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// truncateRunes 按字符（不是字节）截断字符串，超长时补一个省略号。
// 按字节截会把 emoji 劈成半个，终端里就是一串乱码。
func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

// Send 发一条已经渲染好的文本到指定渠道，返回发送结果：
// 已发出、渠道没配凭据（一个请求都没发）、或尝试发送但失败。
// 业务结果请用 SendResult，别在这里手工拼 HTML 或纯文本。
func Send(cfg *config.Config, message string) Outcome {
	return send(context.Background(), cfg, message)
}

func send(ctx context.Context, cfg *config.Config, message string) Outcome {
	switch cfg.NotifyChannel {
	case config.ChannelFeishu:
		return sendFeishu(ctx, cfg, message)
	case config.ChannelDingTalk:
		return sendDingTalk(ctx, cfg, message)
	default:
		return SendTelegram(ctx, cfg, message)
	}
}

// SendResult 发一条结构化签到结果到 .env 里选中的渠道，返回发送结果。
// 渲染在这一步做：Telegram 用 HTML，飞书与钉钉用纯文本；
// 这样纯文本渠道不会收到 <b> 这类标签。
// 渠道没配凭据时返回 OutcomeNotConfigured：没发过请求，不算发送失败。
func SendResult(cfg *config.Config, message Message) Outcome {
	return SendResultContext(context.Background(), cfg, message)
}

func SendResultContext(ctx context.Context, cfg *config.Config, message Message) Outcome {
	return send(ctx, cfg, renderResultText(cfg, message))
}

// renderResultText 只做渲染，方便测试单独确认渠道差异。
func renderResultText(cfg *config.Config, message Message) string {
	if cfg.NotifyChannel == config.ChannelTelegram {
		return RenderTelegram(message)
	}
	return RenderPlain(message)
}

// CheckConfigured 检查当前选中的通知渠道配置能不能用：
// 能用时返回 true 与空串；不能用时返回 false 与脱敏的原因
// （缺哪个配置项、地址格式哪里不对）。
// 发送与 doctor 都用它，保证「能不能发」只有一套判断，不会各说各话。
func CheckConfigured(cfg *config.Config) (bool, string) {
	switch cfg.NotifyChannel {
	case config.ChannelFeishu:
		return feishuConfigProblem(cfg)
	case config.ChannelDingTalk:
		return dingtalkConfigProblem(cfg)
	default:
		return telegramConfigProblem(cfg)
	}
}

// telegramConfigProblem 看 Telegram 的配置能不能用：
// token 与会话 id 都要填，token 里也不能有非法转义（那样连地址都拼不出来）。
func telegramConfigProblem(cfg *config.Config) (bool, string) {
	missing := []string{}
	if strings.TrimSpace(cfg.TelegramToken) == "" {
		missing = append(missing, "TELEGRAM_BOT_TOKEN")
	}
	if strings.TrimSpace(cfg.TelegramChatID) == "" {
		missing = append(missing, "TELEGRAM_CHAT_ID")
	}
	if len(missing) > 0 {
		return false, "缺 " + strings.Join(missing, " / ")
	}
	if _, ok := telegramEndpoint(cfg.TelegramToken); !ok {
		return false, "TELEGRAM_BOT_TOKEN 格式无效"
	}
	return true, ""
}

// feishuConfigProblem 看飞书机器人配置能不能用：地址要填，格式也要对。
func feishuConfigProblem(cfg *config.Config) (bool, string) {
	if cfg.FeishuWebhookURL == "" {
		return false, "缺 FEISHU_WEBHOOK_URL"
	}
	if _, err := parseWebhookURL(cfg.FeishuWebhookURL); err != nil {
		return false, "FEISHU_WEBHOOK_URL 地址无效"
	}
	return true, ""
}

// dingtalkConfigProblem 看钉钉机器人配置能不能用：地址要填，格式也要对。
func dingtalkConfigProblem(cfg *config.Config) (bool, string) {
	if cfg.DingTalkWebhookURL == "" {
		return false, "缺 DINGTALK_WEBHOOK_URL"
	}
	if _, err := parseWebhookURL(cfg.DingTalkWebhookURL); err != nil {
		return false, "DINGTALK_WEBHOOK_URL 地址无效"
	}
	return true, ""
}

// telegramEndpoint 拼出 Telegram 的发送地址。
// token 里若有非法百分号转义，地址在本地就拼不出来：
// 这是配置不可用，不是发送失败，所以本地先拦一道。
func telegramEndpoint(token string) (string, bool) {
	// token 里若有 Unicode 空白、控制字符或 ? #，拼出来的地址会指向别的地方：
	// 这种情况本地就该拦下来。
	for _, r := range token {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '?' || r == '#' {
			return "", false
		}
	}
	endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", token)
	if _, err := url.Parse(endpoint); err != nil {
		return "", false
	}
	return endpoint, true
}

// SendTelegram 发一条 Telegram 通知，返回发送结果。
func SendTelegram(ctx context.Context, cfg *config.Config, message string) Outcome {
	if ok, reason := telegramConfigProblem(cfg); !ok {
		log.Info(fmt.Sprintf("⚠️ Telegram %s，本次没发通知", reason))
		return OutcomeNotConfigured
	}
	endpoint, _ := telegramEndpoint(cfg.TelegramToken)
	payload := map[string]any{"chat_id": cfg.TelegramChatID, "text": message, "parse_mode": "HTML"}
	return postWebhook(ctx, "Telegram", endpoint, payload)
}

// sendFeishu 发一条飞书自定义机器人通知，返回发送结果。
func sendFeishu(ctx context.Context, cfg *config.Config, message string) Outcome {
	if ok, reason := feishuConfigProblem(cfg); !ok {
		log.Info(fmt.Sprintf("⚠️ Feishu %s，本次没发通知", reason))
		return OutcomeNotConfigured
	}
	// 飞书的签名放请求体里，地址本身不动；这里只校验地址能不能用。
	payload := feishuPayload(message, cfg.FeishuSecret, time.Now().Unix())
	return postWebhook(ctx, "Feishu", cfg.FeishuWebhookURL, payload)
}

// sendDingTalk 发一条钉钉自定义机器人通知，返回发送结果。
func sendDingTalk(ctx context.Context, cfg *config.Config, message string) Outcome {
	if ok, reason := dingtalkConfigProblem(cfg); !ok {
		log.Info(fmt.Sprintf("⚠️ DingTalk %s，本次没发通知", reason))
		return OutcomeNotConfigured
	}
	// 钉钉的签名放 URL 查询参数里。
	endpoint, err := dingtalkSignedURL(cfg.DingTalkWebhookURL, cfg.DingTalkSecret, time.Now().UnixMilli())
	if err != nil {
		log.Info("⚠️ DingTalk DINGTALK_WEBHOOK_URL 地址无效，本次没发通知")
		return OutcomeNotConfigured
	}
	payload := map[string]any{"msgtype": "text", "text": map[string]any{"content": message}}
	return postWebhook(ctx, "DingTalk", endpoint, payload)
}

// postWebhook 发 webhook 请求并按渠道名记日志，返回发送结果。
func postWebhook(ctx context.Context, name, endpoint string, payload any) Outcome {
	client := api.NewHTTPClient(notifyTimeout)
	status, _, data, err := client.DoJSON(ctx, http.MethodPost, endpoint, map[string]string{"Content-Type": "application/json"}, payload, "")
	if err != nil {
		log.Info(name + " 请求失败")
		return OutcomeFailed
	}
	if status != http.StatusOK {
		log.Info(fmt.Sprintf("⚠️ %s 发送失败 HTTP %d", name, status))
		return OutcomeFailed
	}
	var result struct {
		OK         bool `json:"ok"`
		Code       *int `json:"code"`
		ErrCode    *int `json:"errcode"`
		StatusCode *int `json:"StatusCode"`
	}
	if json.Unmarshal(data, &result) == nil {
		switch name {
		case "Telegram":
			if result.OK {
				return OutcomeSent
			}
		case "DingTalk":
			if result.ErrCode != nil && *result.ErrCode == 0 {
				return OutcomeSent
			}
		case "Feishu":
			if result.Code == nil {
				result.Code = result.StatusCode
			}
			if result.Code != nil && *result.Code == 0 {
				return OutcomeSent
			}
		}
	}
	log.Info(name + " 通知未获成功确认")
	return OutcomeFailed
}

// escapeHTML 转义 Telegram HTML 模式里的特殊字符。
func escapeHTML(text string) string {
	return htmlEscaper.Replace(text)
}

// formatRecords 把今天的签到记录整理成通知里的多行文本。
func formatRecords(state map[string]any) []string {
	lines := []string{}
	for _, record := range api.ParseCheckinRecords(state) {
		clockTime := record.ClockTime
		if clockTime == "" {
			clockTime = "未签到"
		}
		extra := ""
		if record.OutWork {
			extra += " · 外勤"
		}
		offsetText := record.Offset
		if offsetText != "" && offsetText != "与正常时间一致" {
			extra += fmt.Sprintf(" · %s", offsetText)
		}
		address := record.Address
		if address == "" {
			address = "无地点"
		}
		lines = append(lines, fmt.Sprintf("     %s  %s  %s%s  ·  %s", record.Shift, clockTime, record.State, extra, address))
	}
	return lines
}

func tokenExpiryText(token string, now time.Time) string {
	expiry, ok := auth.JWTExpiry(token)
	if !ok {
		return ""
	}
	if now.IsZero() {
		now = time.Now()
	}
	left := expiry - now.Unix()
	if left <= 0 {
		return fmt.Sprintf("已于 %s 过期", time.Unix(expiry, 0).Format("2006-01-02 15:04:05"))
	}
	days := left / 86400
	hours := (left % 86400) / 3600
	minutes := (left % 3600) / 60
	return fmt.Sprintf("%s 到期（还剩 %d 天 %d 小时 %d 分）", time.Unix(expiry, 0).Format("2006-01-02 15:04:05"), days, hours, minutes)
}

type ResultOptions struct {
	Now        time.Time
	Title      string
	Reason     string
	State      map[string]any
	Slot       int
	HasSlot    bool
	Place      map[string]any
	Coords     *[2]float64
	OffsetM    *float64
	WindowDesc string
	Token      string
	DayType    string
	Error      string
	Note       string
}

func BuildResultMessage(options ResultOptions) Message {
	record, hasRecord := api.RecordForSlot(options.State, options.Slot)
	message := Message{Title: options.Title}
	addLine := func(label, value string) {
		message.Lines = append(message.Lines, MessageLine{Label: label, Value: value})
	}
	if options.HasSlot && hasRecord {
		clock := record.ClockTime
		if clock != "" {
			addLine("🕐 签到时刻", clock)
		}
		if record.Address != "" {
			addLine("📍 签到地点", record.Address)
		}
		addLine("🧭 场次", fmt.Sprintf("%s（正常时间 %s）", record.Shift, record.NormalTime))
		statusText := record.State
		if record.OutWork {
			statusText += " · 外勤"
		}
		addLine("📋 状态", statusText)
		if offsetText := record.Offset; offsetText != "" {
			addLine("⏱  偏差", offsetText)
		}
		if record.Way != "" {
			addLine("📷 签到方式", record.Way)
		}
		if record.RecordID != "" {
			addLine("🆔 记录 ID", record.RecordID)
		}
	}
	groupName := ""
	if userInfo, ok := options.State["userInfo"].(map[string]any); ok {
		groupName = geo.StringValue(userInfo["groupName"])
	}
	if groupName != "" {
		addLine("👥 考勤组", groupName)
	}
	if options.Place != nil {
		rangeText := "-"
		// 半径要按数值读：map 里可能是数字也可能是字符串，
		// 读不出来时显示「-」，别拼出一个空的半径。
		if radius := geo.FloatValue(options.Place["placeRange"], 0); radius > 0 {
			rangeText = strconv.FormatFloat(radius, 'f', -1, 64) + "m"
		}
		addLine("🏢 考勤点", fmt.Sprintf("%s（允许半径 %s）", geo.StringValue(options.Place["placeName"]), rangeText))
	}
	if options.Coords != nil {
		offsetText := ""
		if options.OffsetM != nil {
			offsetText = fmt.Sprintf("（偏移 %.1fm）", *options.OffsetM)
		}
		addLine("📐 提交坐标", fmt.Sprintf("%.6f, %.6f %s", options.Coords[0], options.Coords[1], offsetText))
	}
	if options.WindowDesc != "" {
		addLine("🎲 时刻区间", options.WindowDesc)
	}
	if effectiveTime, ok := options.State["effectiveTime"].([]any); ok && len(effectiveTime) > 0 {
		values := []string{}
		for _, item := range effectiveTime {
			values = append(values, geo.StringValue(item))
		}
		addLine("🕒 有效时段", strings.Join(values, " / "))
	}
	message.Notes = formatRecords(options.State)
	if options.DayType != "" {
		addLine("🗓 今日", options.DayType)
	}
	if options.Reason != "" {
		addLine("💬 说明", options.Reason)
	}
	if options.Error != "" {
		addLine("❗ 错误", options.Error)
	}
	if options.Note != "" {
		addLine("ℹ️ 备注", options.Note)
	}
	// 拿不到 token 时（比如非工作日跳过）整行省略，不显示无意义的占位符。
	if expiryText := tokenExpiryText(options.Token, options.Now); expiryText != "" {
		addLine("🔑 token", expiryText)
	}
	// 今日记录的表头要插在记录行前面；没有记录时整段省略。
	if len(message.Notes) > 0 {
		message.Notes = append([]string{"📊 今日记录"}, message.Notes...)
	}
	return message
}
