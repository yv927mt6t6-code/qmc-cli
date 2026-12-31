package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

// runApplications 查某一天已提交的申请（只读，不提交、不审批）。
func runApplications(cfg *config.Config, options Options) int {
	day := strings.TrimSpace(options.Date)
	if !api.ValidAttDay(day) {
		fmt.Fprintln(os.Stderr, "参数错误：--date 应为 YYYY-MM-DD（例如 2026-01-15）")
		return 2
	}
	client, code, ok := attQueryClient(cfg, options)
	if !ok {
		return code
	}
	items, err := client.FetchApplications(context.Background(), day)
	if err != nil {
		return attQueryProblem(err)
	}
	if items == nil {
		items = []api.AttApplication{}
	}
	if options.JSONOut {
		return printJSONResult(options, map[string]any{
			"date": day, "count": len(items), "items": items,
		})
	}
	printApplications(day, items)
	return 0
}

// printApplications 打印当天的申请；空列表说清楚是「没有」，不是「没查到」。
func printApplications(day string, items []api.AttApplication) {
	fmt.Printf("%s 已提交的申请（%d 条）\n", day, len(items))
	if len(items) == 0 {
		fmt.Println("  （当天没有已提交的申请）")
		return
	}
	for index, item := range items {
		if item.Text != "" {
			fmt.Printf("  %d. %s\n", index+1, item.Text)
			continue
		}
		fmt.Printf("  %d.\n", index+1)
		for _, field := range item.Fields {
			fmt.Printf("     %s：%s\n", field.Key, field.Value)
		}
	}
}
