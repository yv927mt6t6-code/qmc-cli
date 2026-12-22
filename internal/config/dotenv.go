package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// .env 解析器。
//
// 行为对齐 github.com/joho/godotenv（差分测试见 dotenv_test.go），但不用正则：
// godotenv 会把 regexp 拖进二进制，白白多占约 250 KB。
// dotenv_test.go 会拿 godotenv 当基准逐条比对，保证行为不会跑偏。

// envSpace 是 .env 里当作空白处理的字符（与 godotenv 一致，不含换行）。
const envSpace = "\t\v\f\r \u0085\u00a0"

// isEnvSpace 判断一个字符是否属于 envSpace。
func isEnvSpace(char rune) bool {
	switch char {
	case '\t', '\v', '\f', '\r', ' ', 0x85, 0xA0:
		return true
	}
	return false
}

// readEnvFile 读取并解析 .env 文件。
func readEnvFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	values, err := parseEnv(string(data))
	if err != nil {
		// 只带路径和行号，不带文件内容：报错里不能漏出凭据。
		return nil, fmt.Errorf("%s：%w", path, err)
	}
	return values, nil
}

// parseEnv 解析 .env 文本，返回键值表。
func parseEnv(content string) (map[string]string, error) {
	values := map[string]string{}
	src := strings.ReplaceAll(content, "\r\n", "\n")
	line := 1
	for {
		next := skipToStatement(src)
		line += countLines(src, next)
		src = next
		if src == "" {
			return values, nil
		}
		key, afterKey, ok, err := locateKey(src)
		if err != nil {
			return nil, fmt.Errorf("第 %d 行：%w", line, err)
		}
		value, afterValue, err := extractValue(afterKey, values)
		if err != nil {
			return nil, fmt.Errorf("第 %d 行：%w", line, err)
		}
		line += countLines(afterKey, afterValue)
		// 键名为空时（行首就是 =，或整行没有 =）不写进结果表，
		// 但值仍然要解析：godotenv 也会解析，遇到不闭合的引号会报错。
		if ok && key != "" {
			values[key] = value
		}
		src = afterValue
	}
}

// countLines 统计从 from 消费到 to 时跨过了几行。
func countLines(from, to string) int {
	if len(to) >= len(from) {
		return 0
	}
	return strings.Count(from[:len(from)-len(to)], "\n")
}

// skipToStatement 跳过空白与注释行，返回下一条赋值语句的起点。
func skipToStatement(src string) string {
	for {
		src = strings.TrimLeftFunc(src, unicode.IsSpace)
		if src == "" || src[0] != '#' {
			return src
		}
		index := strings.IndexByte(src, '\n')
		if index < 0 {
			return ""
		}
		src = src[index+1:]
	}
}

// locateKey 解析出键名，返回键名、剩余内容和是否找到了赋值分隔符。
// 键名里出现非法字符时直接报错，避免整份 .env 被静默忽略。
// 整行没有分隔符时（只可能出现在文件末尾），键名为空，后续内容按值解析。
func locateKey(src string) (key string, rest string, ok bool, err error) {
	src = strings.TrimLeftFunc(src, isEnvSpace)
	if strings.HasPrefix(src, "export") {
		trimmed := strings.TrimPrefix(src, "export")
		// 只有 export 后面紧跟空白时才算前缀。
		if trimmed != "" {
			first, _ := utf8.DecodeRuneInString(trimmed)
			if isEnvSpace(first) {
				src = strings.TrimLeftFunc(trimmed, isEnvSpace)
			}
		}
	}
	if src == "" {
		// export 后面什么都没有：与 godotenv 一致地报错。
		return "", "", false, errors.New("zero length string")
	}
	for index := 0; index < len(src); index++ {
		char := rune(src[index])
		if isEnvSpace(char) {
			continue
		}
		switch src[index] {
		case '=', ':':
			key = strings.TrimRightFunc(src[:index], unicode.IsSpace)
			return key, strings.TrimLeftFunc(src[index+1:], isEnvSpace), true, nil
		case '_':
			continue
		default:
			if unicode.IsLetter(char) || unicode.IsNumber(char) || char == '.' {
				continue
			}
			// 只报字符，不回显原文：原文里可能有 token。
			return "", "", false, fmt.Errorf("变量名含非法字符 %q", string(char))
		}
	}
	// 没有 = 或 ：，整段内容按值处理。
	return "", src, false, nil
}

// extractValue 解析赋值语句右侧的值，返回值、剩余内容和错误。
func extractValue(src string, vars map[string]string) (value string, rest string, err error) {
	if src == "" {
		return "", "", nil
	}
	quote := src[0]
	if quote != '\'' && quote != '"' {
		// 未加引号：取到行尾，再去掉行尾注释与首尾空白。
		endOfLine := strings.IndexAny(src, "\n\r")
		if endOfLine < 0 {
			endOfLine = len(src)
		}
		line := src[:endOfLine]
		return expandVars(trimInlineComment(line), vars), src[endOfLine:], nil
	}
	// 加引号：找未转义的结束引号。
	for index := 1; index < len(src); index++ {
		if src[index] != quote {
			continue
		}
		if src[index-1] == '\\' {
			continue
		}
		value = strings.Trim(src[:index], string(quote))
		if quote == '"' {
			value = expandVars(expandEscapes(value), vars)
		}
		return value, src[index+1:], nil
	}
	// 引号没闭合：只说位置，不回显原文（原文里可能有 token）。
	return "", "", errors.New("引号没有闭合")
}

// trimInlineComment 去掉行尾的注释（前面要有空白），并去掉首尾空白。
func trimInlineComment(line string) string {
	runes := []rune(line)
	end := len(runes)
	for index := end - 1; index > 0; index-- {
		if runes[index] == '#' && isEnvSpace(runes[index-1]) {
			end = index
			break
		}
	}
	return strings.TrimFunc(string(runes[:end]), func(char rune) bool {
		return isEnvSpace(char)
	})
}

// expandEscapes 处理双引号里的转义：\n \r 变成控制字符，\X 去掉反斜杠（\$ 除外）。
func expandEscapes(text string) string {
	if !strings.Contains(text, `\`) {
		return text
	}
	var builder strings.Builder
	for index := 0; index < len(text); index++ {
		char := text[index]
		if char != '\\' || index+1 >= len(text) {
			builder.WriteByte(char)
			continue
		}
		next := text[index+1]
		switch next {
		case 'n':
			builder.WriteByte('\n')
		case 'r':
			builder.WriteByte('\r')
		default:
			builder.WriteByte('\\')
			builder.WriteByte(next)
			index++
			continue
		}
		index++
	}
	// 第二轮：去掉非 $ 前的反斜杠。
	return stripEscapes(builder.String())
}

// stripEscapes 去掉非 $ 前的反斜杠（对应正则 \\([^$])）。
func stripEscapes(text string) string {
	if !strings.Contains(text, `\`) {
		return text
	}
	var builder strings.Builder
	for index := 0; index < len(text); index++ {
		char := text[index]
		if char == '\\' && index+1 < len(text) && text[index+1] != '$' {
			builder.WriteByte(text[index+1])
			index++
			continue
		}
		builder.WriteByte(char)
	}
	return builder.String()
}

// expandVars 展开 $VAR、${VAR} 引用。
func expandVars(text string, vars map[string]string) string {
	if !strings.Contains(text, "$") {
		return text
	}
	var builder strings.Builder
	for index := 0; index < len(text); index++ {
		char := text[index]
		if char == '\\' && index+1 < len(text) && text[index+1] == '$' {
			// 转义过的 $：去掉反斜杠，后面的变量名保持字面量。
			builder.WriteByte('$')
			index++
			continue
		}
		if char != '$' {
			builder.WriteByte(char)
			continue
		}
		name, consumed := expandRef(text[index+1:])
		if name == "" {
			builder.WriteByte('$')
			continue
		}
		builder.WriteString(vars[name])
		index += consumed
	}
	return builder.String()
}

// expandRef 解析 $ 之后的引用，返回变量名与消耗掉的字符数。
func expandRef(rest string) (name string, consumed int) {
	offset := 0
	if strings.HasPrefix(rest, "(") {
		offset++
	}
	if strings.HasPrefix(rest[offset:], "{") {
		offset++
	}
	end := offset
	for end < len(rest) && isEnvNameChar(rest[end]) {
		end++
	}
	name = rest[offset:end]
	if name == "" {
		return "", 0
	}
	if end < len(rest) && rest[end] == '}' {
		end++
	}
	return name, end
}

// isEnvNameChar 判断是否是变量名允许的字符（大写字母、数字、下划线）。
func isEnvNameChar(char byte) bool {
	switch {
	case char >= 'A' && char <= 'Z':
		return true
	case char >= '0' && char <= '9':
		return true
	case char == '_':
		return true
	}
	return false
}
