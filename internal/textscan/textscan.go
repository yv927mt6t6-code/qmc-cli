// Package textscan 提供一批轻量的文本扫描工具。
//
// 这里刻意不用 regexp：标准库的正则引擎会给二进制额外背上约 600 KB 的
// regexp/syntax 与相关运行时元数据，而本项目用到的模式都很简单，
// 手写扫描既省体积，也更好写单元测试。
package textscan

import "strings"

// QueryValue 从地址的查询串里取参数值。
//
// 语义等价于正则 `[?&]name=([^&]+)`：分隔符只能是 ? 或 &，
// 参数值至少一个字符，遇到 & 或字符串结尾为止。
func QueryValue(rawURL, name string) (string, bool) {
	needle := name + "="
	for index := 0; index+1 < len(rawURL); index++ {
		if rawURL[index] != '?' && rawURL[index] != '&' {
			continue
		}
		if !strings.HasPrefix(rawURL[index+1:], needle) {
			continue
		}
		value := rawURL[index+1+len(needle):]
		if end := strings.IndexByte(value, '&'); end >= 0 {
			value = value[:end]
		}
		if value == "" {
			// 正则要求参数值至少一个字符，这里匹配不上就继续往后找。
			continue
		}
		return value, true
	}
	return "", false
}

// AttrAfterID 取 HTML 片段里 id="<id>" 之后、同一个标签内的 <attr> 属性值。
//
// 语义等价于正则 `id="<id>"[^>]*<attr>="([^"]+)"`：
// 属性值必须与 id 同属一个标签（中间不能出现 >），同标签内出现多次时取最后一个。
func AttrAfterID(markup, id, attr string) (string, bool) {
	marker := `id="` + id + `"`
	needle := attr + `="`
	for searchFrom := 0; ; {
		index := strings.Index(markup[searchFrom:], marker)
		if index < 0 {
			return "", false
		}
		index += searchFrom
		rest := markup[index+len(marker):]

		// 标签在第一个 > 处结束，属性值只能出现在这个范围里。
		limit := len(rest)
		if end := strings.IndexByte(rest, '>'); end >= 0 {
			limit = end
		}

		// 贪婪语义：同一个标签里取最后一个 <attr>="value"。
		window := rest[:limit]
		for position := strings.LastIndex(window, needle); position >= 0; {
			valueStart := index + len(marker) + position + len(needle)
			if value, ok := quotedValue(markup[valueStart:]); ok {
				return value, true
			}
			previous := strings.LastIndex(window[:position], needle)
			if previous < 0 {
				break
			}
			position = previous
		}
		searchFrom = index + len(marker)
	}
}

// AttrAfterName 取 HTML 片段里 name="<name>" 之后、紧跟空白的 <attr> 属性值。
//
// 语义等价于正则 `name="<name>"\s+<attr>="([^"]+)"`：
// name 与属性之间只允许空白字符。
func AttrAfterName(markup, name, attr string) (string, bool) {
	marker := `name="` + name + `"`
	needle := attr + `="`
	for searchFrom := 0; ; {
		index := strings.Index(markup[searchFrom:], marker)
		if index < 0 {
			return "", false
		}
		index += searchFrom
		rest := markup[index+len(marker):]

		spaces := 0
		for spaces < len(rest) && isSpace(rest[spaces]) {
			spaces++
		}
		if spaces == 0 || !strings.HasPrefix(rest[spaces:], needle) {
			searchFrom = index + len(marker)
			continue
		}
		if value, ok := quotedValue(rest[spaces+len(needle):]); ok {
			return value, true
		}
		searchFrom = index + len(marker)
	}
}

// quotedValue 取下一个双引号之前的引号内容。
// 没有闭合引号或内容为空时返回 false（对应正则的 `([^"]+)`）。
func quotedValue(text string) (string, bool) {
	end := strings.IndexByte(text, '"')
	if end <= 0 {
		return "", false
	}
	return text[:end], true
}

// isSpace 判断是否是正则里的 \s：空格、水平制表、换行、换页、回车。
func isSpace(char byte) bool {
	switch char {
	case ' ', '\t', '\n', '\f', '\r':
		return true
	}
	return false
}

// IsAlphanumeric 判断是否是非空且全部由 ASCII 字母或数字组成的字符串
// （等价正则 [A-Za-z0-9]+）。
func IsAlphanumeric(text string) bool {
	if text == "" {
		return false
	}
	for index := 0; index < len(text); index++ {
		if !IsAlphanumericByte(text[index]) {
			return false
		}
	}
	return true
}

// IsAlphanumericByte 判断单个字节是否是大写字母、小写字母或数字。
func IsAlphanumericByte(char byte) bool {
	switch {
	case char >= 'A' && char <= 'Z':
		return true
	case char >= 'a' && char <= 'z':
		return true
	case char >= '0' && char <= '9':
		return true
	}
	return false
}
