package api

import "context"

// ReminderConfig 是打卡提醒配置。
//
// 键名来自考勤 H5 的前端源码：它只读 workReminderTime、offDutyReminderTime
// 与两个 *Desc 文案键。其它字段只计数。
type ReminderConfig struct {
	WorkReminderTime        string `json:"workReminderTime,omitempty"`
	OffDutyReminderTime     string `json:"offDutyReminderTime,omitempty"`
	WorkReminderTimeDesc    string `json:"workReminderTimeDesc,omitempty"`
	OffDutyReminderTimeDesc string `json:"offDutyReminderTimeDesc,omitempty"`
	Hidden                  int    `json:"hiddenFields,omitempty"`
}

// ParseReminderConfig 解析 getUserConfigInfo 的响应。
//
// result 为 null 时按「未设置」处理（前端就是这么处理的）；
// result 是数组、数字、字符串这些没核实过的形状则按响应格式错误处理。
func ParseReminderConfig(envelope map[string]any) (ReminderConfig, error) {
	raw, present := envelope["result"]
	if !present {
		return ReminderConfig{}, ErrAttQueryResponse
	}
	if raw == nil {
		return ReminderConfig{}, nil
	}
	result, ok := raw.(map[string]any)
	if !ok {
		return ReminderConfig{}, ErrAttQueryResponse
	}
	config := ReminderConfig{}
	for key, v := range result {
		var out *string
		switch key {
		case "workReminderTime":
			out = &config.WorkReminderTime
		case "offDutyReminderTime":
			out = &config.OffDutyReminderTime
		case "workReminderTimeDesc":
			out = &config.WorkReminderTimeDesc
		case "offDutyReminderTimeDesc":
			out = &config.OffDutyReminderTimeDesc
		default:
			config.Hidden++
			continue
		}
		if v == nil {
			continue
		}
		value, ok := attScalarText(v)
		if !ok {
			return ReminderConfig{}, ErrAttQueryResponse
		}
		*out = MaskSensitive(value)
	}
	return config, nil
}

// FetchReminderConfig 只读查询打卡提醒配置：恰好一次请求，不重试。
//
// 请求体是空对象；只读，不改提醒设置（写接口 saveOrUpdate 不接）。
func (c *AttendanceClient) FetchReminderConfig(ctx context.Context) (ReminderConfig, error) {
	envelope, err := c.attQuery(ctx, ReminderConfigPath, map[string]any{})
	if err != nil {
		return ReminderConfig{}, err
	}
	return ParseReminderConfig(envelope)
}
