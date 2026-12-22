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

// 数字与开关类的默认值。
const (
	DefaultMorningSlotEndHour = 12
	DefaultWindowLead         = 600
	DefaultRandomStart        = true
	DefaultLocationJitter     = true
	DefaultJitterRatio        = 0.75
)
