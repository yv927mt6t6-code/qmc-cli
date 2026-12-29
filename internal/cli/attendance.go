package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
)

// CensusMonthOf 是个变量：测试里换成假时钟，避免测试依赖真实时间。
var CensusMonthOf = time.Now

// attendanceSummaryOf / attendanceDetailsOf 是接口调用变量，测试里换成假实现。
var attendanceSummaryOf = func(client *api.AttendanceClient, month string) (map[string]any, error) {
	return client.CensusMonthUser(context.Background(), month)
}

var attendanceDetailsOf = func(client *api.AttendanceClient, month string) ([]any, error) {
	return client.CensusMonthEv(context.Background(), month)
}

// AuthEnsureToken 是凭据续期入口变量，测试里换成假的。
var AuthEnsureToken = auth.EnsureToken

// RunAttendance 查个人月度考勤统计：统计主源是服务端 /census/month/user；
// /census/month/ev 的每日明细按可证实状态补一组缺卡/迟到/早退天数。
// 月份省略时取当前月；字段缺失或未结算不当 0。
func RunAttendance(cfg *config.Config, options Options) int {
	now := CensusMonthOf()
	month, err := attendanceMonth(options.Month, now)
	if err != nil {
		reportAttendanceProblem(options, err.Error())
		return 2
	}
	token, err := AuthEnsureToken(cfg, !options.NoProbe)
	if err != nil {
		reportAttendanceProblem(options, err.Error())
		return 1
	}
	client := clientFor(cfg, token)
	result, err := attendanceSummaryOf(client, month)
	if err != nil {
		reportAttendanceProblem(options, err.Error())
		return 1
	}
	summary, hasSummary := api.ParseCensusSummary(mapResultOf(result))
	report := api.CensusMonth{Month: month, AsOf: now.Format(time.DateOnly), HasSummary: hasSummary, Summary: summary}
	if !options.SkipDetails {
		groups, err := attendanceDetailsOf(client, month)
		if err != nil {
			log.Verbose("明细查询失败")
		} else {
			report.Details, report.Stats = api.ParseCensusDetails(groups, month, now)
			report.HasDetails = report.Stats != nil
		}
	}
	if options.JSONOut {
		printJSON(report)
		return 0
	}
	printAttendanceMonth(report, !options.SkipDetails)
	return 0
}

// attendanceMonth 规范月份参数；空时取当前月（本地时区）。
func attendanceMonth(value string, now time.Time) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return now.Format("2006-01"), nil
	}
	parsed, err := time.ParseInLocation("2006-01", value, time.Local)
	if err != nil {
		return "", fmt.Errorf("月份格式应为 YYYY-MM（例如 2026-12），实际 %q", value)
	}
	return parsed.Format("2006-01"), nil
}

// mapResultOf 取响应的 result 对象。
func mapResultOf(payload map[string]any) map[string]any {
	result, _ := payload["result"].(map[string]any)
	if result == nil {
		return map[string]any{}
	}
	return result
}

// printAttendanceMonth 打印文本报告；月中提示统计范围。
func printAttendanceMonth(report api.CensusMonth, requestedDetails bool) {
	fmt.Printf("个人月度考勤统计（%s）\n", report.Month)
	if strings.HasPrefix(report.AsOf, report.Month) {
		fmt.Printf("  本月查询日期：%s，汇总以服务端已结算数据为准\n", report.AsOf)
	}
	if report.HasSummary {
		printAttendanceSummary(report.Summary)
	} else {
		fmt.Println("  未识别到服务端统计汇总")
	}
	if report.Stats != nil {
		printAttendanceStats(*report.Stats)
	} else if requestedDetails {
		fmt.Println("  暂无完整的已过日期明细可供核对")
	}
}

// printAttendanceSummary 按服务端页面文案的口径打印。
func printAttendanceSummary(summary api.CensusSummary) {
	if value := summary.LateTimes; value != nil {
		fmt.Printf("  迟到：%d 次\n", *value)
	}
	if value := summary.EarlyTimes; value != nil {
		fmt.Printf("  早退：%d 次\n", *value)
	}
	if value := summary.MissTimes; value != nil {
		fmt.Printf("  缺卡：%d 次\n", *value)
	}
	if value := summary.AbsentDays; value != nil {
		fmt.Printf("  旷工：%g 天\n", *value)
	}
	if value := summary.AvgHours; value != nil {
		fmt.Printf("  平均工时：%g 小时\n", *value)
	}
}

// printAttendanceStats 打印按明细核对的天数统计。
func printAttendanceStats(stats api.CensusMonthStats) {
	fmt.Printf("  按每日明细核对（截至 %s，不含查询当天）：\n", stats.Through)
	fmt.Printf("    有需打卡节点的天数：%d 天\n", stats.WorkDays)
	fmt.Printf("    迟到：%d 天 / 早退：%d 天 / 缺卡：%d 天（%d 场次）\n",
		stats.LateDays, stats.EarlyDays, stats.MissingDays, stats.MissingCount)
}

// reportAttendanceProblem 统一处理查询类失败。
func reportAttendanceProblem(options Options, message string) {
	if options.JSONOut {
		fmt.Fprintln(os.Stderr, message)
		return
	}
	fmt.Println(message)
}
