package api

import "context"

// ReminderConfig 是打卡提醒配置。
//
// 键名来自考勤 H5 的前端源码：它只读 workReminderTime、offDutyReminderTime
// 与两个 *Desc 文案键。其它键前端没读过、语义未核实，一律原样键名放进 Extra，
// 不给它们起中文名、不猜含义。
type ReminderConfig struct {
	WorkReminderTime        string `json:"workReminderTime,omitempty"`
	OffDutyReminderTime     string `json:"offDutyReminderTime,omitempty"`
	WorkReminderTimeDesc    string `json:"workReminderTimeDesc,omitempty"`
	OffDutyReminderTimeDesc string `json:"offDutyReminderTimeDesc,omitempty"`
	// Extra 是前端没读过的其它键（键升序）。
	Extra []AttField `json:"extra,omitempty"`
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
	for _, field := range attGenericFields(result) {
		switch field.Key {
		case "workReminderTime":
			config.WorkReminderTime = field.Value
		case "offDutyReminderTime":
			config.OffDutyReminderTime = field.Value
		case "workReminderTimeDesc":
			config.WorkReminderTimeDesc = field.Value
		case "offDutyReminderTimeDesc":
			config.OffDutyReminderTimeDesc = field.Value
		default:
			config.Extra = append(config.Extra, field)
		}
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
