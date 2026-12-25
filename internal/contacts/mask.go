package contacts

import "strings"

// MaskPhone 把手机号打码成 138****0000；太短的号码整串打码，不露任何一位。
func MaskPhone(phone string) string {
	trimmed := strings.TrimSpace(phone)
	digits := []rune(trimmed)
	if len(digits) < 7 {
		return strings.Repeat("*", len(digits))
	}
	return string(digits[:3]) + "****" + string(digits[len(digits)-4:])
}
