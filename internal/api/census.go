package api

import "context"

// CensusMonthUser 查个人月度考勤统计汇总。
// 对应考勤 H5 统计页的 /census/month/user，参数 {month:"YYYY-MM"}，
func (c *AttendanceClient) CensusMonthUser(ctx context.Context, month string) (map[string]any, error) {
	return c.post(ctx, CensusMonthUserPath, map[string]any{"month": month})
}

func (c *AttendanceClient) CensusMonthEv(ctx context.Context, month string) ([]any, error) {
	result, err := c.post(ctx, CensusMonthEvPath, map[string]any{"month": month})
	if err != nil {
		return nil, err
	}
	days, _ := result["result"].([]any)
	return days, nil
}
