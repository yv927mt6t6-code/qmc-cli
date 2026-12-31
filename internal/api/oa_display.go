package api

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const oaHidden = "（已隐藏）"

type oaDisplay func(any) string

func oaDisplayFor(record map[string]any) oaDisplay {
	var pairs []string
	collect := func(person map[string]any) {
		for _, key := range []string{"initiatorRealName", "realName", "realname", "initiatorId", "userId", "employeeId", "operatorId"} {
			raw := oaText(person[key])
			if raw == "" || raw == oaHidden {
				continue
			}
			replacement := oaHidden
			if key == "initiatorRealName" || key == "realName" || key == "realname" {
				replacement = oaPerson(raw)
			}
			if replacement == oaHidden && len(raw) < 5 && strings.Trim(raw, "0123456789") == "" {
				continue
			}
			pairs = append(pairs, raw, replacement)
		}
	}
	collect(record)
	operators, _ := record["operatorList"].([]any)
	for _, item := range operators {
		operator, _ := item.(map[string]any)
		collect(operator)
	}
	if len(pairs) == 0 {
		return oaText
	}
	replacer := strings.NewReplacer(pairs...)
	return func(value any) string { return replacer.Replace(oaText(value)) }
}

func oaFieldAllowed(key string) bool {
	switch strings.ToLower(key) {
	case "leavetype", "holidaytype", "days", "hours", "duration", "startdate", "enddate",
		"starttime", "endtime", "date", "time", "reason", "description", "remark", "phone",
		"请假类型", "假期类型", "类型", "日期", "时间", "开始日期", "结束日期", "开始时间", "结束时间",
		"天数", "时长", "请假天数", "请假时长", "事由", "申请事由", "请假事由", "理由", "备注", "说明", "联系电话":
		return true
	}
	return false
}

func oaHiddenComponent(item map[string]any) bool {
	// 未声明的元数据可能把同一人员、附件或凭据复制到 value，整块隐藏。
	for key := range item {
		switch key {
		case "type", "componentType", "fieldType", "controlType", "widget", "label", "value", "text", "displayValue", "fieldData", "key", "fieldKey", "name", "props", "colName":
		default:
			if !oaFieldAllowed(key) {
				return true
			}
		}
	}
	for _, key := range []string{"type", "componentType", "fieldType", "controlType", "widget"} {
		if item[key] == nil {
			continue
		}
		kind, _ := item[key].(string)
		switch strings.ToLower(kind) {
		case "input", "text", "textarea", "number", "select", "radio", "checkbox", "date", "time", "datetime":
		default:
			return true
		}
	}
	return oaText(item["label"]) == oaHidden
}

func (display oaDisplay) fields(data map[string]any, labels map[string]string) []OAFormField {
	fields := make([]OAFormField, 0)
	for key, value := range data {
		if !oaFieldAllowed(key) || labels[key] == oaHidden {
			continue
		}
		if text := display.fieldValue(value, 0); text != "" {
			fields = append(fields, OAFormField{Key: key, Label: display(labels[key]), Value: text})
		}
	}
	sort.Slice(fields, func(left, right int) bool { return fields[left].Key < fields[right].Key })
	return fields
}

func (display oaDisplay) fieldValue(value any, depth int) string {
	if depth > 8 {
		return oaHidden
	}
	var parts []string
	appendPart := func(child any) {
		if text := display.fieldValue(child, depth+1); text != "" {
			parts = append(parts, text)
		}
	}
	switch item := value.(type) {
	case []any:
		for _, child := range item {
			appendPart(child)
		}
	case map[string]any:
		if oaHiddenComponent(item) {
			return ""
		}
		for key, child := range item {
			switch key {
			case "label", "value", "text", "displayValue", "fieldData":
				appendPart(child)
			default:
				if oaFieldAllowed(key) {
					appendPart(child)
				}
			}
		}
		sort.Strings(parts)
	default:
		return display(item)
	}
	return strings.Join(parts, "、")
}

func oaText(value any) string {
	switch item := value.(type) {
	case string:
		return MaskSensitive(item)
	case json.Number:
		return MaskSensitive(item.String())
	case float64:
		return MaskSensitive(strconv.FormatFloat(item, 'f', -1, 64))
	case int:
		return MaskSensitive(strconv.Itoa(item))
	case bool:
		return strconv.FormatBool(item)
	}
	return ""
}

func oaPerson(value any) string {
	name := oaText(value)
	if name == "" {
		return ""
	}
	first, size := utf8.DecodeRuneInString(name)
	if size == len(name) || !unicode.IsLetter(first) {
		return "*"
	}
	return name[:size] + "*"
}

func MaskSensitive(text string) string {
	text = strings.TrimSpace(strings.Map(func(char rune) rune {
		if !unicode.IsPrint(char) {
			return -1
		}
		return char
	}, text))
	lower := strings.ToLower(text)
	for _, marker := range []string{
		"//", "/file", "/download", "/attachment", "/upload", "%2f", "www.", "data:", "javascript:", "@", "{", "<", "eyj",
		"authorization", "bearer", "password", "secret", "token", "ticket", "cookie", "signature", "api_key", "apikey",
		"userid", "user_id", "user-id", "employeeid", "employee_id", "employee-id", "initiatorid", "operatorid",
		"附件", "密码", "票据", "令牌", "工号", "人员编号", "员工编号",
	} {
		if strings.Contains(lower, marker) {
			return oaHidden
		}
	}
	var out strings.Builder
	for start := 0; start < len(text); {
		if text[start] < '0' || text[start] > '9' {
			out.WriteByte(text[start])
			start++
			continue
		}
		end := start + 1
		for end < len(text) && text[end] >= '0' && text[end] <= '9' {
			end++
		}
		if end-start == 17 && end < len(text) && (text[end] == 'X' || text[end] == 'x') {
			end++
		}
		digits := text[start:end]
		switch {
		case (len(digits) == 3 && digits[0] == '1' || len(digits) == 5 && strings.HasPrefix(digits, "861")) && oaGroupedPhone(text[end:]):
			out.WriteString(digits + "****" + text[end+6:end+10])
			end += 10
		case len(digits) == 11 || len(digits) == 13 && strings.HasPrefix(digits, "86"):
			out.WriteString(digits[:len(digits)-8] + "****" + digits[len(digits)-4:])
		case len(digits) == 15 || len(digits) == 18:
			out.WriteString(digits[:6] + "********" + digits[len(digits)-4:])
		case len(digits) > 11:
			out.WriteString(oaHidden)
		default:
			out.WriteString(digits)
		}
		start = end
	}
	return out.String()
}

func oaGroupedPhone(tail string) bool {
	return len(tail) >= 10 && (tail[0] == '-' || tail[0] == ' ') && tail[5] == tail[0] &&
		strings.Trim(tail[1:5], "0123456789") == "" && strings.Trim(tail[6:10], "0123456789") == ""
}
