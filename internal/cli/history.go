package cli

import (
	"context"
	"fmt"
	"os"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

// AttendanceHistoryOf 是历史明细接口注入点；测试里换成假实现。
var AttendanceHistoryOf = func(client *api.AttendanceClient, month string) ([]any, error) {
	return client.CensusMonthEv(context.Background(), month)
}

// RunHistory 查最近 N 天考勤记录，只展示服务端实打卡时间。
// 没有实打卡的场次显示短横线，状态缺失时标记待核实。
func RunHistory(cfg *config.Config, options Options) int {
	now := CensusMonthOf()
	if options.Days <= 0 || options.Days > 31 {
		message := "--days 应为 1-31"
		if options.JSONOut {
			fmt.Fprintln(os.Stderr, message)
		} else {
			fmt.Println(message)
		}
		return 2
	}
	token, err := AuthEnsureToken(cfg, !options.NoProbe)
	if err != nil {
		return historyProblem(options, err.Error())
	}
	client := clientFor(cfg, token)
	var groups []any
	months := api.RequiredHistoryMonths(options.Days, now)
	for _, month := range months {
		monthGroups, err := AttendanceHistoryOf(client, month)
		if err != nil {
			return historyProblem(options, "考勤历史查询失败")
		}
		groups = append(groups, monthGroups...)
	}
	days, ok := api.ParseHistoryDays(groups, options.Days, now)
	if !ok {
		return historyProblem(options, "考勤历史明细不完整或存在冲突")
	}
	report := api.HistoryReport{AsOf: now.Format(time.DateOnly), Days: options.Days, Items: days}
	if options.JSONOut {
		printJSON(report)
		return 0
	}
	fmt.Println(api.FormatHistoryText(report))
	return 0
}

func historyProblem(options Options, message string) int {
	if options.JSONOut {
		fmt.Fprintln(os.Stderr, message)
	} else {
		fmt.Println(message)
	}
	return 1
}
