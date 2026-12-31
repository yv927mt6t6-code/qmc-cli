package cli

import (
	"context"
	"fmt"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

// runReminderConfig 查打卡提醒配置（只读，不改提醒设置）。
func runReminderConfig(cfg *config.Config, options Options) int {
	client, code, ok := attQueryClient(cfg, options)
	if !ok {
		return code
	}
	reminder, err := client.FetchReminderConfig(context.Background())
	if err != nil {
		return attQueryProblem(err)
	}
	if options.JSONOut {
		return printJSONResult(options, reminder)
	}
	printReminderConfig(reminder)
	return 0
}

// printReminderConfig 打印提醒配置；未核实的键只计数。
func printReminderConfig(reminder api.ReminderConfig) {
	fmt.Println("打卡提醒配置")
	fmt.Printf("  上班提醒：%s\n", reminderLine(reminder.WorkReminderTimeDesc, reminder.WorkReminderTime))
	fmt.Printf("  下班提醒：%s\n", reminderLine(reminder.OffDutyReminderTimeDesc, reminder.OffDutyReminderTime))
	if reminder.Hidden > 0 {
		fmt.Printf("  已隐藏 %d 个未核实字段\n", reminder.Hidden)
	}
}

// reminderLine 把「文案 + 取值」拼成一行；都没有就是「未设置」。
func reminderLine(desc, value string) string {
	switch {
	case desc != "" && value != "":
		return fmt.Sprintf("%s（%s）", desc, value)
	case desc != "":
		return desc
	case value != "":
		return value
	default:
		return "未设置"
	}
}
