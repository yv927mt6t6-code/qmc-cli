package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/flow"
)

// historyNowOf 是历史查询用时钟；测试里换成假时钟。
var historyNowOf = time.Now

// historyQueryOf 是历史月份查询注入点；测试里换成假实现。
var historyQueryOf = func(token, referer, month string) ([]any, error) {
	client := api.NewAttendanceClient(referer, token, flow.APITimeout)
	return client.CensusMonthEv(context.Background(), month)
}

// validateHistoryArguments 在鉴权和请求前校验 days。
func validateHistoryArguments(arguments map[string]any) (int, string, bool) {
	value, given := arguments["days"]
	if !given || value == nil {
		return 7, "", true
	}
	switch typed := value.(type) {
	case float64:
		if typed != float64(int(typed)) {
			return 0, "days 必须为 1-31 的整数", false
		}
		days := int(typed)
		if days < 1 || days > 31 {
			return 0, "days 必须为 1-31 的整数", false
		}
		return days, "", true
	case string:
		return 0, "days 必须为整数，不能是字符串", false
	default:
		return 0, "days 必须为整数", false
	}
}

// historyTokenOf 是凭据入口；只读模式不自动续期，测试里可注入。
var historyTokenOf = func(cfg *config.Config, readOnly bool) (string, error) {
	if readOnly {
		if _, err := auth.ExistingToken(cfg, false); err != nil {
			return "", fmt.Errorf("只读模式需要现有考勤 token，请先运行 qmc login")
		}
		return cfg.Token, nil
	}
	token, err := auth.EnsureToken(cfg, true)
	if err != nil {
		return "", fmt.Errorf("拿不到可用的考勤 token: %v", err)
	}
	return token, nil
}

// toolHistory 查最近 N 天考勤，输出只含日期、实际打卡、状态与工时。
func (s *Server) toolHistory(arguments map[string]any) (string, bool) {
	days, message, ok := validateHistoryArguments(arguments)
	if !ok {
		return message, true
	}
	token, err := historyTokenOf(s.cfg, s.readOnly)
	if err != nil {
		return err.Error(), true
	}
	now := historyNowOf()
	var groups []any
	for _, month := range api.RequiredHistoryMonths(days, now) {
		monthGroups, err := historyQueryOf(token, s.cfg.Referer, month)
		if err != nil {
			return "考勤历史查询失败", true
		}
		groups = append(groups, monthGroups...)
	}
	parsed, ok := api.ParseHistoryDays(groups, days, now)
	if !ok {
		return "考勤历史明细不完整或存在冲突", true
	}
	report := api.HistoryReport{AsOf: now.Format(time.DateOnly), Days: days, Items: parsed}
	result, err := json.Marshal(api.BuildHistoryToolReport(report))
	if err != nil {
		return "考勤历史结果组装失败", true
	}
	return string(result), false
}
