package api

import (
	"context"
	"errors"
	"strings"
	"time"
)

// AttApplication 是当天已提交的一条申请。
//
// 考勤 H5 把 getProcessList 的 result 当字符串数组渲染：每条直接当一行文案，
// 所以条目的字段名前端没有读过。这里只认两种条目：
// 字符串（Text），或者全是标量的对象（Fields，通用提取，键名照抄、不起名字）。
// 其它形状一律按响应格式错误处理，不去猜。
type AttApplication struct {
	// Text 是服务端给的整条文案（已脱敏）。
	Text string `json:"text,omitempty"`
	// Fields 是条目为对象时抽出来的字段（键升序）。
	Fields []AttField `json:"fields,omitempty"`
}

// ValidAttDay 报告 day 是不是严格的 YYYY-MM-DD，并且是真实存在的日期。
func ValidAttDay(day string) bool {
	if len(day) != len(time.DateOnly) {
		return false
	}
	parsed, err := time.Parse(time.DateOnly, day)
	return err == nil && parsed.Format(time.DateOnly) == day
}

// ParseApplications 解析 getProcessList 的响应。
//
// result 必须是数组；空数组是合法结果（当天没有申请），解析成空切片而不是 nil，
// 这样 JSON 输出是 [] 而不是 null。
func ParseApplications(envelope map[string]any) ([]AttApplication, error) {
	items, ok := envelope["result"].([]any)
	if !ok || items == nil {
		return nil, ErrAttQueryResponse
	}
	applications := make([]AttApplication, 0, len(items))
	for _, item := range items {
		application, ok := parseApplication(item)
		if !ok {
			return nil, ErrAttQueryResponse
		}
		applications = append(applications, application)
	}
	return applications, nil
}

// parseApplication 把一条申请压成脱敏摘要；认不出来的形状返回 false。
func parseApplication(item any) (AttApplication, bool) {
	switch value := item.(type) {
	case string:
		if strings.TrimSpace(value) == "" {
			return AttApplication{}, false
		}
		return AttApplication{Text: MaskSensitive(value)}, true
	case map[string]any:
		fields := attGenericFields(value)
		if len(fields) == 0 {
			return AttApplication{}, false
		}
		return AttApplication{Fields: fields}, true
	}
	return AttApplication{}, false
}

// FetchApplications 只读查询某一天已提交的申请：恰好一次请求，不重试、不分页。
//
// 当天过滤由服务端按 day 参数完成，本地不再筛一遍。
// 日期写坏了就在发请求之前报错。
func (c *AttendanceClient) FetchApplications(ctx context.Context, day string) ([]AttApplication, error) {
	if !ValidAttDay(day) {
		return nil, errors.New("日期格式应为 YYYY-MM-DD（例如 2026-01-15）")
	}
	envelope, err := c.attQuery(ctx, ProcessListPath, map[string]any{"day": day})
	if err != nil {
		return nil, err
	}
	return ParseApplications(envelope)
}
