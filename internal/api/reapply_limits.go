package api

import "context"

// ReapplyLimits 只保留 result.result 的两个原始整数，周期和扣减口径未核实。
type ReapplyLimits struct {
	LimitTimes   int `json:"limitTimes"`
	RecheckTimes int `json:"recheckTimes"`
}

func ParseReapplyLimits(envelope map[string]any) (ReapplyLimits, error) {
	outer, ok := envelope["result"].(map[string]any)
	if !ok || len(outer) == 0 {
		return ReapplyLimits{}, ErrAttQueryResponse
	}
	for _, layer := range []map[string]any{envelope, outer} {
		_, flag := layer["success"]
		_, code := layer["code"]
		if (flag || code) && attEnvelopeError(layer) != nil {
			return ReapplyLimits{}, ErrAttQueryResponse
		}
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
	return ReapplyLimits{LimitTimes: limit, RecheckTimes: used}, nil
}

// FetchReapplyLimits 只读查询补卡次数原始字段：恰好一次请求，不重试。
//
// 请求体是空对象，不带日期、场次或任何个人数据。
func (c *AttendanceClient) FetchReapplyLimits(ctx context.Context) (ReapplyLimits, error) {
	envelope, err := c.attQuery(ctx, ReapplyLimitsPath, map[string]any{})
	if err != nil {
		return ReapplyLimits{}, err
	}
	return ParseReapplyLimits(envelope)
}
