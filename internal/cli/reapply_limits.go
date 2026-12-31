package cli

import (
	"context"
	"fmt"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

// runReapplyLimits 查补卡次数原始字段（只读，不发起补卡申请）。
func runReapplyLimits(cfg *config.Config, options Options) int {
	client, code, ok := attQueryClient(cfg, options)
	if !ok {
		return code
	}
	limits, err := client.FetchReapplyLimits(context.Background())
	if err != nil {
		return attQueryProblem(err)
	}
	if options.JSONOut {
		return printJSONResult(options, map[string]any{"limitTimes": limits.LimitTimes, "recheckTimes": limits.RecheckTimes, "source": "result.result", "verified": false})
	}
	printReapplyLimits(limits)
	return 0
}

func printReapplyLimits(limits api.ReapplyLimits) {
	fmt.Printf("补卡次数（result.result，统计口径未核实）\n  limitTimes: %d\n  recheckTimes: %d\n", limits.LimitTimes, limits.RecheckTimes)
}
