package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
)

// ErrAttQueryResponse 表示考勤只读查询的响应格式不对或数据不完整。
//
// 文案是固定的：服务端的 message 一律不回显，
// 免得把人员信息或服务端内部细节带进终端与日志。
var ErrAttQueryResponse = errors.New("考勤查询响应格式错误或数据不完整")

// attQueryStatus 是 HTTP 状态不对时的受控错误：只报状态码，不回显响应体。
type attQueryStatus struct{ status int }

func (failure *attQueryStatus) Error() string {
	switch failure.status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Sprintf("考勤查询授权失败或没有查询权限（%d）", failure.status)
	case http.StatusTooManyRequests:
		return "考勤查询过于频繁（429），请稍后再试"
	default:
		return fmt.Sprintf("考勤查询请求失败（%d）", failure.status)
	}
}

// attQueryRejected 是接口明确回了失败时的受控错误。
type attQueryRejected struct{ code int }

func (failure *attQueryRejected) Error() string {
	if failure.code > 0 {
		return fmt.Sprintf("考勤查询接口未确认成功（%d）", failure.code)
	}
	return "考勤查询接口未确认成功"
}

// attQuery 发一次考勤只读查询：恰好一次 POST，不重试、不跟随重定向。
//
// 响应用 json.Number 解密：19 位编号这类大整数先被 float64 存一遍就再也还原不回去，
// 所以这条通道一律走 decryptBodyNumbers。
func (c *AttendanceClient) attQuery(ctx context.Context, path string, payload map[string]any) (map[string]any, error) {
	referer := c.referer
	if referer == "" {
		referer = webReferer("", "")
	}
	aesKey, rawBody, headers, err := c.encryptedRequest(payload, referer)
	if err != nil {
		return nil, errors.New("考勤查询请求准备失败")
	}
	base := c.base
	if base == "" {
		base = OAAPIBase
	}
	status, _, data, err := c.http.DoNoRedirect(ctx, http.MethodPost, base+path, headers, nil, rawBody)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("考勤查询网络请求失败")
	}
	if status != http.StatusOK {
		return nil, &attQueryStatus{status: status}
	}
	envelope, err := decryptBodyNumbers(strings.TrimSpace(string(data)), aesKey)
	if err != nil {
		return nil, ErrAttQueryResponse
	}
	if err := attEnvelopeError(envelope); err != nil {
		return nil, err
	}
	return envelope, nil
}

// attEnvelopeError 严格校验统一信封。
//
// success 与 code 至少要有一个；给了就必须能确认成功。
// 前端的口径是「success 或 code ∈ {0,200}」，这里收紧成「不许有失败信号」：
// success=false 配 code=200 这种自相矛盾的响应一律按失败处理，不去猜服务端想说什么。
func attEnvelopeError(envelope map[string]any) error {
	flag, hasFlag := envelope["success"]
	rawCode, hasCode := envelope["code"]
	if !hasFlag && !hasCode {
		return ErrAttQueryResponse
	}
	if hasFlag {
		success, ok := flag.(bool)
		if !ok {
			return ErrAttQueryResponse
		}
		if !success {
			return &attQueryRejected{}
		}
	}
	if hasCode {
		code, ok := attInt(rawCode)
		if !ok {
			return ErrAttQueryResponse
		}
		if code != 0 && code != http.StatusOK {
			return &attQueryRejected{code: code}
		}
	}
	return nil
}

// attInt 把一个 JSON 数字（或纯数字串）读成 int。
//
// 只认十进制整数写法，并且必须落在 32 位范围内：状态码、次数这类计数不会超出它，
// 19 位编号、带小数、带空格或前导零的写法都不是计数，认不出来就返回 false，
// 让调用方按「响应格式错误」处理。
func attInt(value any) (int, bool) {
	switch item := value.(type) {
	case json.Number:
		return attParseInt(item.String())
	case string:
		return attParseInt(item)
	case int:
		return item, item >= math.MinInt32 && item <= math.MaxInt32
	case float64:
		return int(item), item == float64(int(item)) && item >= math.MinInt32 && item <= math.MaxInt32
	}
	return 0, false
}

// attParseInt 解析一个十进制整数文本，并要求它原样往返（拒绝 "+5"、"007" 这类写法）。
func attParseInt(text string) (int, bool) {
	number, err := strconv.ParseInt(text, 10, 32)
	if err != nil || strconv.FormatInt(number, 10) != text {
		return 0, false
	}
	return int(number), true
}

// AttField 是通用字段提取出来的一条「键 → 文本」。
type AttField struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// attUnverifiedStructure 是嵌套结构在输出里的占位说法：
// 不展开，也不假装知道它是什么。
const attUnverifiedStructure = "（结构未核实）"

// attScalarText 把一个标量值转成文本；结构化的值不认。
//
// 数字按 json.Number 的原样文本输出，不经过 float64：
// 19 位编号先转成 float64 再转文本，末几位就错了。
func attScalarText(value any) (string, bool) {
	switch item := value.(type) {
	case string:
		return item, true
	case json.Number:
		return item.String(), true
	case bool:
		return strconv.FormatBool(item), true
	case int:
		return strconv.Itoa(item), true
	case float64:
		return strconv.FormatFloat(item, 'f', -1, 64), true
	}
	return "", false
}

// attGenericFields 把一个对象按通用规则抽成「键 → 文本」（键升序）。
//
// 规则只有三条：标量取原值并统一脱敏；嵌套结构只留占位；null 跳过。
// 不给任何键起名字、不猜语义 —— 抽出来的东西只说明「服务端给了这些键」。
func attGenericFields(object map[string]any) []AttField {
	fields := make([]AttField, 0, len(object))
	for _, key := range sortedKeys(object) {
		value := object[key]
		if value == nil {
			continue
		}
		text, ok := attScalarText(value)
		if !ok {
			fields = append(fields, AttField{Key: key, Value: attUnverifiedStructure})
			continue
		}
		fields = append(fields, AttField{Key: key, Value: MaskSensitive(text)})
	}
	return fields
}
