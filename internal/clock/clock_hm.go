package clock

// ParseHM 解析 "HH:MM"，失败时用 fallback。
// 两个值都来自配置层：raw 是 .env 里写的，fallback 是程序内置的默认值。
func ParseHM(raw, fallback string) Clock {
	if parsed, ok := ParseClock(raw); ok {
		return parsed
	}
	parsed, _ := ParseClock(fallback)
	return parsed
}
