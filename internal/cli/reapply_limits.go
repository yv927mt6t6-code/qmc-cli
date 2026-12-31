package cli

import (
	"context"
	"fmt"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

// runReapplyLimits 查补卡次数上限与已用次数（只读，不发起补卡申请）。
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
		return printJSONResult(options, limits)
	}
	printReapplyLimits(limits)
	return 0
}

// printReapplyLimits 打印补卡次数；剩余次数是本地算的，来源要写清楚。
func printReapplyLimits(limits api.ReapplyLimits) {
	fmt.Println("补卡次数（服务端口径）")
	if limits.Unlimited {
		fmt.Println("  上限：无限制")
		fmt.Printf("  已用：%d 次\n", limits.RecheckTimes)
		fmt.Println("  剩余：无限制")
		return
	}
	remaining := 0
	if limits.Remaining != nil {
		remaining = *limits.Remaining
	}
	fmt.Printf("  上限：%d 次\n", limits.LimitTimes)
	fmt.Printf("  已用：%d 次\n", limits.RecheckTimes)
	fmt.Printf("  剩余：%d 次（本地按「上限 - 已用」计算，服务端未单独给剩余）\n", remaining)
}
