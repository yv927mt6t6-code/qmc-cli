package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/cli"
	"qmc-attendance/internal/config"
)

// historyResponse 构造某个月的虚构历史日历，不包含真实姓名、组织或地址。
func historyResponse(month string, start, end int, now time.Time) []any {
	var records []any
	monthNumber := 3
	if month == "2026-02" {
		monthNumber = 2
	}
	for day := start; day <= end; day++ {
		date := time.Date(now.Year(), time.Month(monthNumber), day, 0, 0, 0, 0, now.Location()).Format("2006-01-02")
		node := map[string]any{
			"id": "history-node", "isNeedclock": 1.0, "clockState": 0.0,
			"clockTime": "08:21", "clockStateText": "正常",
			"shiftType": "1", "shiftTypeText": "上班",
		}
		records = append(records, map[string]any{
			"dayOfMonth": date, "preOrNext": 2.0,
			"attShiftInfoList": []any{map[string]any{"times": []any{map[string]any{
				"censusNodes": []any{node},
			}}}},
		})
	}
	return records
}

// TestRunHistoryFlagTransport 从 run() 入口验证 --days 的解析、透传、
// 校验与查询层使用的天数；成功路径用注入的虚构数据。
func TestRunHistoryFlagTransport(t *testing.T) {
	emptyEnv(t)
	now := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)
	originalClock := cli.CensusMonthOf
	originalHistory := cli.AttendanceHistoryOf
	originalToken := cli.AuthEnsureToken
	cli.AttendanceHistoryOf = func(*api.AttendanceClient, string) ([]any, error) {
		return nil, fmt.Errorf("unexpected history query")
	}
	cli.CensusMonthOf = func() time.Time { return now }
	cli.AuthEnsureToken = func(*config.Config, bool) (string, error) { return "fake-token", nil }
	t.Cleanup(func() {
		cli.CensusMonthOf = originalClock
		cli.AttendanceHistoryOf = originalHistory
		cli.AuthEnsureToken = originalToken
	})
	for _, item := range []struct {
		args     []string
		code     int
		days     int
		useJSON  bool
		useError bool
	}{
		{args: []string{"att", "history"}, code: 0, days: 7},
		{args: []string{"att", "history", "--days", "1"}, code: 0, days: 1},
		{args: []string{"att", "history", "--days", "3"}, code: 0, days: 3},
		{args: []string{"att", "history", "--days", "7"}, code: 0, days: 7},
		{args: []string{"att", "history", "--days", "31"}, code: 0, days: 31},
		{args: []string{"att", "history", "--days=3"}, code: 0, days: 3},
		{args: []string{"att", "history", "--days=3", "--json"}, code: 0, days: 3, useJSON: true},
		{args: []string{"att", "history", "--days", "0"}, code: 2, useError: true},
		{args: []string{"att", "history", "--days", "-1"}, code: 2, useError: true},
		{args: []string{"att", "history", "--days", "32"}, code: 2, useError: true},
		{args: []string{"att", "history", "--days", "abc"}, code: 2, useError: true},
		{args: []string{"att", "history", "--days"}, code: 2, useError: true},
	} {
		var requests []int
		cli.AttendanceHistoryOf = func(client *api.AttendanceClient, month string) ([]any, error) {
			expected := []string{"2026-03"}
			if item.days > now.Day() {
				expected = []string{"2026-02", "2026-03"}
			}
			if !slices.Contains(expected, month) {
				t.Errorf("%v: history month = %q, want one of %v", item.args, month, expected)
			}
			requests = append(requests, item.days)
			if month == "2026-02" {
				return historyResponse(month, 1, 28, now), nil
			}
			return historyResponse(month, 1, now.Day(), now), nil
		}
		var stdout, stderr string
		var code int
		stdout, stderr = captureBoth(t, func() { code = run(item.args) })
		output := stdout + stderr
		if code != item.code {
			t.Fatalf("%v: code = %d, want %d (stdout %q, stderr %q)", item.args, code, item.code, stdout, stderr)
		}
		if item.useError {
			if !strings.Contains(output, "--days 应为 1-31") &&
				!strings.Contains(output, "flag needs an argument") &&
				!strings.Contains(output, `invalid value "abc"`) {
				t.Fatalf("%v: validation output = %q", item.args, output)
			}
			if len(requests) != 0 {
				t.Fatalf("%v: invalid days queried history: %v", item.args, requests)
			}
			continue
		}
		expectedRequests := 1
		if item.days > now.Day() {
			expectedRequests = 2
		}
		if len(requests) != expectedRequests || !slices.Equal(requests, slices.Repeat([]int{item.days}, expectedRequests)) {
			t.Fatalf("%v: requested days = %v, want %v", item.args, requests, slices.Repeat([]int{item.days}, expectedRequests))
		}
		if !item.useJSON {
			if !strings.Contains(stdout, "2026-03-05") {
				t.Fatalf("%v: history output = %q", item.args, stdout)
			}
			continue
		}
		var report api.HistoryReport
		if err := json.Unmarshal([]byte(stdout), &report); err != nil {
			t.Fatalf("%v: decode JSON: %v (output %q)", item.args, err, stdout)
		}
		if report.Days != item.days || len(report.Items) != item.days {
			t.Fatalf("%v: report = %+v, want days %d", item.args, report, item.days)
		}
	}
}
