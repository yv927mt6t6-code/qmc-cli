package notify

import (
	"fmt"
	"net/http"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/geo"
	"qmc-attendance/internal/log"
	"strconv"
	"strings"
	"time"
)

// notifyTimeout 发送通知的超时。
const notifyTimeout = 30 * time.Second

// htmlEscaper 转义 Telegram HTML 模式里的特殊字符。
var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// previewLimit 是错误信息里响应摘要的最大长度。
const previewLimit = 200

// truncateRunes 按字符（不是字节）截断字符串，超长时补一个省略号。
// 按字节截会把 emoji 劈成半个，终端里就是一串乱码。
func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

// Send 发一条已经渲染好的文本到指定渠道；渠道没配凭据或发送失败返回 false。
// 业务结果请用 SendResult，别在这里手工拼 HTML 或纯文本。
func Send(cfg *config.Config, message string) bool {
	switch cfg.NotifyChannel {
	case config.ChannelFeishu:
		return sendFeishu(cfg, message)
	case config.ChannelDingTalk:
		return sendDingTalk(cfg, message)
	default:
		return SendTelegram(cfg, message)
	}
}

// SendResult 发一条结构化签到结果到 .env 里选中的渠道。
// 渲染在这一步做：Telegram 用 HTML，飞书与钉钉用纯文本；
// 这样纯文本渠道不会收到 <b> 这类标签。渠道没配凭据或发送失败返回 false。
func SendResult(cfg *config.Config, message Message) bool {
	return Send(cfg, renderResultText(cfg, message))
}

// renderResultText 只做渲染，方便测试单独确认渠道差异。
func renderResultText(cfg *config.Config, message Message) string {
	if cfg.NotifyChannel == config.ChannelTelegram {
		return RenderTelegram(message)
	}
	return RenderPlain(message)
}

// SendTelegram 发一条 Telegram 通知；没配凭据或发送失败返回 false。
func SendTelegram(cfg *config.Config, message string) bool {
	if cfg.TelegramToken == "" || cfg.TelegramChatID == "" {
		prefix := truncateRunes(message, 40)
		log.Info(fmt.Sprintf("⚠️ 未配置 Telegram 凭据，跳过通知: %s", prefix))
		return false
	}
	endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", cfg.TelegramToken)
	payload := map[string]any{"chat_id": cfg.TelegramChatID, "text": message, "parse_mode": "HTML"}
	client := api.NewHTTPClient(notifyTimeout)
	status, _, data, err := client.DoJSON(http.MethodPost, endpoint, map[string]string{"Content-Type": "application/json"}, payload, "")
	if err != nil {
		log.Info(fmt.Sprintf("Telegram 发送失败: %v", err))
		return false
	}
	if status != http.StatusOK {
		log.Info(fmt.Sprintf("⚠️ Telegram 发送失败 HTTP %d: %s", status, api.PreviewText(string(data), previewLimit)))
		return false
	}
	return true
}

// sendFeishu 发一条飞书自定义机器人通知；没配 webhook 或发送失败返回 false。
func sendFeishu(cfg *config.Config, message string) bool {
	if cfg.FeishuWebhookURL == "" {
		log.Info(fmt.Sprintf("⚠️ 未配置 Feishu 凭据，跳过通知: %s", truncateRunes(message, 40)))
		return false
	}
	// 飞书的签名放请求体里，地址本身不动；这里只校验地址能不能用。
	if _, err := parseWebhookURL(cfg.FeishuWebhookURL); err != nil {
		log.Info(fmt.Sprintf("⚠️ Feishu 请求地址无效，跳过通知: %s", truncateRunes(message, 40)))
		return false
	}
	payload := feishuPayload(message, cfg.FeishuSecret, time.Now().Unix())
	return postWebhook("Feishu", cfg.FeishuWebhookURL, payload)
}

// sendDingTalk 发一条钉钉自定义机器人通知；没配 webhook 或发送失败返回 false。
func sendDingTalk(cfg *config.Config, message string) bool {
	if cfg.DingTalkWebhookURL == "" {
		log.Info(fmt.Sprintf("⚠️ 未配置 DingTalk 凭据，跳过通知: %s", truncateRunes(message, 40)))
		return false
	}
	// 钉钉的签名放 URL 查询参数里。
	endpoint, err := dingtalkSignedURL(cfg.DingTalkWebhookURL, cfg.DingTalkSecret, time.Now().UnixMilli())
	if err != nil {
		log.Info(fmt.Sprintf("⚠️ DingTalk 请求地址无效，跳过通知: %s", truncateRunes(message, 40)))
		return false
	}
	payload := map[string]any{"msgtype": "text", "text": map[string]any{"content": message}}
	return postWebhook("DingTalk", endpoint, payload)
}

// postWebhook 发 webhook 请求并按渠道名记日志。
// 日志里只写状态码与截断的响应摘要，完整 webhook（含 token）绝不出现。
func postWebhook(name, endpoint string, payload any) bool {
	client := api.NewHTTPClient(notifyTimeout)
	status, _, data, err := client.DoJSON(http.MethodPost, endpoint,
		map[string]string{"Content-Type": "application/json"}, payload, "")
	if err != nil {
		log.Info(fmt.Sprintf("%s 发送失败: %s", name, webError(err, endpoint)))
		return false
	}
	if status != http.StatusOK {
		log.Info(fmt.Sprintf("⚠️ %s 发送失败 HTTP %d: %s", name, status, api.PreviewText(string(data), previewLimit)))
		return false
	}
	return true
}

// webError 把 HTTP 客户端错误里夹带的完整地址换成安全说明。
// 客户端的错误文本里可能带 endpoint（通常含 access_token 或签名），
// 不能原样进日志；替换不到的部分再统一按请求错误处理。
func webError(err error, endpoint string) string {
	text := strings.ReplaceAll(err.Error(), endpoint, "<webhook>")
	if strings.Contains(text, "<webhook>") {
		return text
	}
	return "构造 webhook 请求失败"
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

func tokenExpiryText(token string) string {
	expiry, ok := auth.JWTExpiry(token)
	if !ok {
		return ""
	}
	left := expiry - time.Now().Unix()
	if left <= 0 {
		return fmt.Sprintf("已于 %s 过期", time.Unix(expiry, 0).Format("2006-01-02 15:04:05"))
	}
	days := left / 86400
	hours := (left % 86400) / 3600
	minutes := (left % 3600) / 60
	return fmt.Sprintf("%s 到期（还剩 %d 天 %d 小时 %d 分）", time.Unix(expiry, 0).Format("2006-01-02 15:04:05"), days, hours, minutes)
}

type ResultOptions struct {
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
	if expiryText := tokenExpiryText(options.Token); expiryText != "" {
		addLine("🔑 token", expiryText)
	}
	// 今日记录的表头要插在记录行前面；没有记录时整段省略。
	if len(message.Notes) > 0 {
		message.Notes = append([]string{"📊 今日记录"}, message.Notes...)
	}
	return message
}
