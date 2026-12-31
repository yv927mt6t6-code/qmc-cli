package config

import (
	"fmt"
	"math"
	"qmc-attendance/internal/api"
	"strconv"
	"strings"
	"time"
)

// KeyKind 是配置项的值类型，决定怎么校验它。
type KeyKind int

const (
	// KindText 是普通文本，不校验。
	KindText KeyKind = iota
	// KindBool 是开关，值要是 1/0、true/false 之类。
	KindBool
	// KindInt 是整数。
	KindInt
	// KindFloat 是小数。
	KindFloat
	// KindTime 是「时:分」形式的时间。
	KindTime
	// KindTimeList 是逗号分隔的多个「时:分」时刻。
	KindTimeList
	// KindEnum 只能取 Choices 里的某一个值。
	KindEnum
)

// KeySpec 描述 .env 里允许出现的一个配置项。
type KeySpec struct {
	Key         string
	Group       string
	Description string
	Secret      bool
	Kind        KeyKind
	// Choices 是 KindEnum 的全部取值，顺序就是报错时列出的顺序。
	Choices []string
	// Default 是程序内置的默认值：.env 里没写这一项时就用它。
	// nil 表示没有默认值（必填项）。展示时按类型格式化，布尔显示成 1/0。
	Default any
}

// AllowedKeys 是 .env 里允许出现的全部配置项，顺序就是 qmc configs 的展示顺序。
// 想加一项新配置：在这里登记，再在 LoadFrom 里读它。
var AllowedKeys = []KeySpec{
	{Key: "QMC_PHONE", Group: "账号与登录", Description: "登录用的手机号", Secret: true},
	{Key: "QMC_PASSWORD", Group: "账号与登录", Description: "登录密码", Secret: true},
	{Key: "QMC_ATTENDANCE_TOKEN", Group: "账号与登录", Description: "考勤 token，qmc login 会自动写入", Secret: true},
	{Key: "QMC_OA_TOKEN", Group: "账号与登录", Description: "OA（办公）token，只读查询用；程序不会自动写入，需要时自己填", Secret: true},
	{Key: "QMC_OWN_CONTACT_ID", Group: "账号与登录", Description: "本人联系人 id，补号时使用；登录同步后自动写入", Secret: true},
	{Key: "QMC_ORG_ID", Group: "账号与登录", Description: "当前组织 id，qmc login 会自动写入"},
	{Key: "QMC_ORG_NAME", Group: "账号与登录", Description: "当前组织名称，qmc login 会自动写入"},
	{Key: "QMC_ATTENDANCE_REFERER", Group: "账号与登录", Description: "请求头里的 referer，一般不用改", Secret: true},

	{Key: "QMC_PLACE_NAME", Group: "签到点与坐标", Description: "默认签到用的考勤点名称"},
	{Key: "QMC_LOCATION_JITTER", Group: "签到点与坐标", Description: "是否在考勤点半径内随机取坐标", Kind: KindBool, Default: DefaultLocationJitter},
	{Key: "QMC_LOCATION_JITTER_RATIO", Group: "签到点与坐标", Description: "随机偏移占半径的比例", Kind: KindFloat, Default: DefaultJitterRatio},

	{Key: "TELEGRAM_BOT_TOKEN", Group: "通知", Description: "Telegram Bot token", Secret: true},
	{Key: "TELEGRAM_CHAT_ID", Group: "通知", Description: "Telegram 会话 id", Secret: true},
	{Key: "NOTIFY_CHANNEL", Group: "通知", Description: "用哪个通知渠道：telegram / feishu / dingtalk", Kind: KindEnum, Choices: NotifyChannels, Default: DefaultNotifyChannel},
	{Key: "FEISHU_WEBHOOK_URL", Group: "通知", Description: "飞书自定义机器人 webhook 地址", Secret: true},
	{Key: "FEISHU_SECRET", Group: "通知", Description: "飞书机器人签名密钥，留空不签名", Secret: true},
	{Key: "DINGTALK_WEBHOOK_URL", Group: "通知", Description: "钉钉自定义机器人 webhook 地址", Secret: true},
	{Key: "DINGTALK_SECRET", Group: "通知", Description: "钉钉机器人加签密钥，留空不签名", Secret: true},
	{Key: "TIANAPI_KEY", Group: "通知", Description: "节假日接口的 key，留空用本地兜底表", Secret: true},

	{Key: "MORNING_WINDOW_START", Group: "时间窗口", Description: "上班卡随机窗口起点", Kind: KindTime, Default: DefaultMorningStart},
	{Key: "MORNING_WINDOW_END", Group: "时间窗口", Description: "上班卡随机窗口终点", Kind: KindTime, Default: DefaultMorningEnd},
	{Key: "MORNING_DEADLINE", Group: "时间窗口", Description: "上班卡截止时间，超过就放弃", Kind: KindTime, Default: DefaultMorningDeadline},
	{Key: "MORNING_SLOT_END_HOUR", Group: "时间窗口", Description: "上午场次有效到几点", Kind: KindInt, Default: DefaultMorningSlotEndHour},
	{Key: "EVENING_WINDOW_START", Group: "时间窗口", Description: "下班卡随机窗口起点", Kind: KindTime, Default: DefaultEveningStart},
	{Key: "EVENING_WINDOW_END", Group: "时间窗口", Description: "下班卡随机窗口终点", Kind: KindTime, Default: DefaultEveningEnd},
	{Key: "RANDOM_START_ENABLED", Group: "时间窗口", Description: "是否在窗口内随机等待", Kind: KindBool, Default: DefaultRandomStart},
	{Key: "WINDOW_LEAD_SECONDS", Group: "时间窗口", Description: "唤醒时刻最多能比窗口早多少秒", Kind: KindInt, Default: DefaultWindowLead},
	{Key: "QMC_SCHEDULE_AT", Group: "时间窗口", Description: "定时任务的触发时刻，上班、下班各一个，逗号分隔", Kind: KindTimeList, Default: DefaultScheduleAt},

	{Key: "QMC_APP_ID", Group: "接口参数", Description: "App 的 id，一般不用改", Default: api.AttendanceAppID},
	{Key: "QMC_CLIENT_ID", Group: "接口参数", Description: "客户端 id，一般不用改", Default: api.AttendanceClientID},
}

// MaskedValue 是敏感配置项在输出里的占位符，固定长度，不泄露真实长度。
const MaskedValue = "********"

// Mask 对敏感项打码，非敏感项原样返回。
func (s KeySpec) Mask(value string) string {
	if s.Secret && value != "" {
		return MaskedValue
	}
	return value
}

// FindKey 按名字找配置项；大小写不敏感，返回的是清单里的规范名字。
func FindKey(key string) (KeySpec, bool) {
	for _, spec := range AllowedKeys {
		if strings.EqualFold(spec.Key, key) {
			return spec, true
		}
	}
	return KeySpec{}, false
}

// DefaultText 返回默认值的展示文本；没有默认值返回空串。
// 布尔值显示成 1/0，跟 .env 里写的样子一致。
func (s KeySpec) DefaultText() string {
	switch item := s.Default.(type) {
	case nil:
		return ""
	case bool:
		if item {
			return "1"
		}
		return "0"
	case string:
		return item
	case int:
		return strconv.Itoa(item)
	case float64:
		return strconv.FormatFloat(item, 'g', -1, 64)
	default:
		return fmt.Sprint(s.Default)
	}
}

// ValidateValue 按配置项的类型校验一个值。
// 敏感项不校验内容，也不会把值带进错误信息里。
func (s KeySpec) ValidateValue(value string) error {
	switch s.Kind {
	case KindBool:
		if !isBoolValue(value) {
			return fmt.Errorf("只能是 1/0、true/false、yes/no、on/off")
		}
	case KindInt:
		n, err := strconv.Atoi(value)
		if s.Key == "MORNING_SLOT_END_HOUR" && (n < 1 || n > 23) {
			return fmt.Errorf("小时应在 1 到 23 之间")
		}
		if s.Key == "WINDOW_LEAD_SECONDS" && (n < 0 || n >= 86400) {
			return fmt.Errorf("提前量须在一天内")
		}
		if err != nil {
			return fmt.Errorf("必须是整数")
		}
	case KindFloat:
		if n, err := strconv.ParseFloat(value, 64); err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > 1 {
			return fmt.Errorf("必须是 0 到 1 的有限数")
		}
	case KindTime:
		if !isClockValue(value) {
			return fmt.Errorf("必须是「时:分」形式，例如 08:30")
		}
	case KindTimeList:
		if strings.Count(value, ",") != 1 {
			return fmt.Errorf("请填写上班和下班两个触发时刻")
		}
		for _, item := range strings.Split(value, ",") {
			if _, err := time.Parse("15:04", strings.TrimSpace(item)); err != nil {
				return fmt.Errorf("每一项都必须是「时:分」形式，用逗号分隔，例如 08:15,19:20")
			}
		}
	case KindEnum:
		if !containsChoice(s.Choices, value) {
			return fmt.Errorf("只能是 %s 之一", strings.Join(s.Choices, " / "))
		}
	}
	return nil
}

// containsChoice 判断值是不是清单里的某一项（忽略大小写与首尾空白）。
func containsChoice(choices []string, value string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	for _, item := range choices {
		if trimmed == item {
			return true
		}
	}
	return false
}

// isBoolValue 判断一个字符串能不能当开关用。
func isBoolValue(value string) bool {
	_, ok := parseBoolValue(value)
	return ok
}

// isClockValue 判断一个字符串是不是「时:分」（可以带秒）。
func isClockValue(value string) bool {
	for _, layout := range []string{"15:04", "15:04:05"} {
		if _, err := time.Parse(layout, value); err == nil {
			return true
		}
	}
	return false
}
