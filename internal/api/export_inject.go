package api

import "context"

// ExportMonthDetails 供外部包测试替换月历明细请求；生产用 AttendanceClient.CensusMonthEv。
// 测试替换后必须恢复，避免污染其他用例。
var ExportMonthDetails = func(client *AttendanceClient, month string) ([]any, error) {
	return client.CensusMonthEv(context.Background(), month)
}
