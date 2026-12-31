package api

import "context"

// ReapplyLimits 是补卡次数的上限与已用次数。
//
// 字段名来自前端源码：getLimitAndRecheckTimes 的业务数据在 result.result 里，
// 键是 limitTimes（上限）与 recheckTimes（已用）。
// 服务端没有单独给「剩余次数」，Remaining 是本地按「上限 - 已用」算出来的。
type ReapplyLimits struct {
	// LimitTimes 是服务端给的上限；-1 表示无限制。
	LimitTimes int `json:"limitTimes"`
	// RecheckTimes 是已经用掉的补卡次数。
	RecheckTimes int `json:"recheckTimes"`
	// Unlimited 表示服务端给的是「无限制」。
	Unlimited bool `json:"unlimited"`
	// Remaining 是本地算出来的剩余次数；无限制时为 nil。
	Remaining *int `json:"remaining"`
}

// ParseReapplyLimits 解析 getLimitAndRecheckTimes 的响应。
//
// 业务数据套了两层 result：result.result。少一层、缺键、键不是整数、
// 或者出现没核实过的取值（上限小于 -1、已用为负）都按响应格式错误处理。
func ParseReapplyLimits(envelope map[string]any) (ReapplyLimits, error) {
	outer, ok := envelope["result"].(map[string]any)
	if !ok || len(outer) == 0 {
		return ReapplyLimits{}, ErrAttQueryResponse
	}
	inner, ok := outer["result"].(map[string]any)
	if !ok || len(inner) == 0 {
		return ReapplyLimits{}, ErrAttQueryResponse
	}
	limit, hasLimit := attInt(inner["limitTimes"])
	used, hasUsed := attInt(inner["recheckTimes"])
	if !hasLimit || !hasUsed || limit < -1 || used < 0 {
		return ReapplyLimits{}, ErrAttQueryResponse
	}
	limits := ReapplyLimits{LimitTimes: limit, RecheckTimes: used, Unlimited: limit == -1}
	if !limits.Unlimited {
		remaining := limit - used
		if remaining < 0 {
			remaining = 0
		}
		limits.Remaining = &remaining
	}
	return limits, nil
}

// FetchReapplyLimits 只读查询补卡次数上限与已用次数：恰好一次请求，不重试。
//
// 请求体是空对象，不带日期、场次或任何个人数据。
func (c *AttendanceClient) FetchReapplyLimits(ctx context.Context) (ReapplyLimits, error) {
	envelope, err := c.attQuery(ctx, ReapplyLimitsPath, map[string]any{})
	if err != nil {
		return ReapplyLimits{}, err
	}
	return ParseReapplyLimits(envelope)
}
