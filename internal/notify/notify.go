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

// truncateRunes 按字符（不是字节）截断字符串，超长时补一个省略号。
// 按字节截会把 emoji 劈成半个，终端里就是一串乱码。
func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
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
		log.Info(fmt.Sprintf("⚠️ Telegram 发送失败 HTTP %d: %s", status, api.PreviewText(string(data), 200)))
		return false
	}
	return true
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

func BuildResultMessage(options ResultOptions) string {
	parts := []string{fmt.Sprintf("<b>%s</b>", escapeHTML(options.Title))}
	record, hasRecord := api.RecordForSlot(options.State, options.Slot)
	if options.HasSlot && hasRecord {
		clock := record.ClockTime
		if clock != "" {
			parts = append(parts, fmt.Sprintf("🕐 签到时刻  %s", escapeHTML(clock)))
		}
		if record.Address != "" {
			parts = append(parts, fmt.Sprintf("📍 签到地点  %s", escapeHTML(record.Address)))
		}
		parts = append(parts, fmt.Sprintf("🧭 场次      %s（正常时间 %s）",
			escapeHTML(record.Shift), escapeHTML(record.NormalTime)))
		statusText := record.State
		if record.OutWork {
			statusText += " · 外勤"
		}
		parts = append(parts, fmt.Sprintf("📋 状态      %s", escapeHTML(statusText)))
		if offsetText := record.Offset; offsetText != "" {
			parts = append(parts, fmt.Sprintf("⏱  偏差      %s", escapeHTML(offsetText)))
		}
		if record.Way != "" {
			parts = append(parts, fmt.Sprintf("📷 签到方式  %s", escapeHTML(record.Way)))
		}
		if record.RecordID != "" {
			parts = append(parts, fmt.Sprintf("🆔 记录 ID   %s", escapeHTML(record.RecordID)))
		}
	}
	groupName := ""
	if userInfo, ok := options.State["userInfo"].(map[string]any); ok {
		groupName = geo.StringValue(userInfo["groupName"])
	}
	if groupName != "" {
		parts = append(parts, fmt.Sprintf("👥 考勤组    %s", escapeHTML(groupName)))
	}
	if options.Place != nil {
		rangeText := "-"
		// 半径要按数值读：map 里可能是数字也可能是字符串，
		// 读不出来时显示「-」，别拼出一个空的半径。
		if radius := geo.FloatValue(options.Place["placeRange"], 0); radius > 0 {
			rangeText = strconv.FormatFloat(radius, 'f', -1, 64) + "m"
		}
		parts = append(parts, fmt.Sprintf("🏢 考勤点    %s（允许半径 %s）", escapeHTML(geo.StringValue(options.Place["placeName"])), escapeHTML(rangeText)))
	}
	if options.Coords != nil {
		offsetText := ""
		if options.OffsetM != nil {
			offsetText = fmt.Sprintf("（偏移 %.1fm）", *options.OffsetM)
		}
		parts = append(parts, fmt.Sprintf("📐 提交坐标  %.6f, %.6f %s", options.Coords[0], options.Coords[1], offsetText))
	}
	if options.WindowDesc != "" {
		parts = append(parts, fmt.Sprintf("🎲 时刻区间  %s", escapeHTML(options.WindowDesc)))
	}
	if effectiveTime, ok := options.State["effectiveTime"].([]any); ok && len(effectiveTime) > 0 {
		values := []string{}
		for _, item := range effectiveTime {
			values = append(values, geo.StringValue(item))
		}
		parts = append(parts, fmt.Sprintf("🕒 有效时段  %s", escapeHTML(strings.Join(values, " / "))))
	}
	if records := formatRecords(options.State); len(records) > 0 {
		parts = append(parts, "📊 今日记录")
		parts = append(parts, records...)
	}
	if options.DayType != "" {
		parts = append(parts, fmt.Sprintf("🗓 今日      %s", escapeHTML(options.DayType)))
	}
	if options.Reason != "" {
		parts = append(parts, fmt.Sprintf("💬 说明      %s", escapeHTML(options.Reason)))
	}
	if options.Error != "" {
		parts = append(parts, fmt.Sprintf("❗ 错误      %s", escapeHTML(options.Error)))
	}
	if options.Note != "" {
		parts = append(parts, fmt.Sprintf("ℹ️ 备注      %s", escapeHTML(options.Note)))
	}
	// 拿不到 token 时（比如非工作日跳过）整行省略，不显示无意义的占位符。
	if expiryText := tokenExpiryText(options.Token); expiryText != "" {
		parts = append(parts, fmt.Sprintf("🔑 token     %s", escapeHTML(expiryText)))
	}
	return strings.Join(parts, "\n")
}
