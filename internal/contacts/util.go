package contacts

import "fmt"

// preview truncates decoded response text for errors. It is only used on
// authenticated contact payloads and must never print full personal data.
func preview(data []byte) string {
	const limit = 80
	if len(data) > limit {
		return fmt.Sprintf("%s…", string(data[:limit]))
	}
	return string(data)
}

// text normalizes JSON scalar values to a string.
func text(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		if typed == float64(int64(typed)) {
			return fmt.Sprintf("%d", int64(typed))
		}
		return fmt.Sprintf("%g", typed)
	case bool:
		return fmt.Sprintf("%t", typed)
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", typed)
	}
}

// number accepts JSON numbers and numeric strings.
func number(value any) int64 {
	switch typed := value.(type) {
	case float64:
		return int64(typed)
	case string:
		return numeric(typed)
	case bool:
		if typed {
			return 1
		}
		return 0
	default:
		return 0
	}
}

// numeric parses decimal digits; other strings are zero.
func numeric(text string) int64 {
	var result int64
	for index := 0; index < len(text); index++ {
		char := text[index]
		if char < '0' || char > '9' {
			return 0
		}
		result = result*10 + int64(char-'0')
	}
	return result
}

// truthy accepts booleans, 1/0 and "1"/"0".
func truthy(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case float64:
		return typed != 0
	case string:
		return typed == "1" || typed == "true"
	default:
		return false
	}
}

// successCode accepts 200 as a string or number, as seen in App wrappers.
func successCode(value any) bool {
	if value == nil {
		return true
	}
	switch typed := value.(type) {
	case string:
		return typed == "200"
	case float64:
		return typed == 200
	default:
		return false
	}
}
