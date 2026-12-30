package config

// 程序内置的默认值，都在这里定义一处：
// .env 里没写、写了空值、或者写了不能解析的值时，程序用的就是这些。
// 读取配置（LoadFrom）、展示配置（qmc configs）、时间解析失败时的兜底，
// 都从这里取，别在别处再抄一份。

// 时间类的默认值，格式是「时:分」。
const (
	DefaultMorningStart    = "08:05"
	DefaultMorningEnd      = "08:20"
	DefaultMorningDeadline = "08:30"
	DefaultEveningStart    = "19:20"
	DefaultEveningEnd      = "20:30"
)

// DefaultScheduleAt 是定时任务的默认触发时刻：上班、下班各一个。
// 上班按窗口起点往前推 3 分钟，给程序留出等待窗口的余量。
const DefaultScheduleAt = "08:15,19:20"

// 数字与开关类的默认值。
const (
	DefaultMorningSlotEndHour = 12
	DefaultWindowLead         = 600
	DefaultRandomStart        = true
	DefaultLocationJitter     = true
	DefaultJitterRatio        = 0.75
)

// DefaultNotifyChannel 是默认的通知渠道：.env 里没写 NOTIFY_CHANNEL 时用它。
const DefaultNotifyChannel = ChannelTelegram

const DefaultMonthlyReapplyReason = "忘打卡"

// DefaultOnDutyTime / DefaultOffDutyTime 是补卡时用的缺省正常时间，格式「时:分」。
// 服务端记录里的真实正常时间以考勤记录为准；没指定 --time 时才用这里的兜底值。
const (
	DefaultOnDutyTime  = "08:30"
	DefaultOffDutyTime = "17:30"
)

// 命令行的查询天数与搜索范围。
const (
	DefaultRunHistoryDays = 7
	MaxRunHistoryDays     = 90
	MaxNextDays           = 31
	MaxAnalysisDays       = 31
)
