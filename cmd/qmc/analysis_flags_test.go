package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/analysis"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/cli"
	"qmc-attendance/internal/config"
)

// analysisResponse 构造某个月的虚构月历：每天一对上下班节点，不含真实姓名、组织或地址。
func analysisResponse(month string, days int, now time.Time, missingDay int) []any {
	first, _ := time.ParseInLocation("2006-01", month, now.Location())
	var records []any
	for day := 1; day <= days; day++ {
		date := first.AddDate(0, 0, day-1).Format(time.DateOnly)
		out := map[string]any{"id": date + "-out", "isNeedclock": 1.0, "clockState": 0.0,
			"clockTime": "18:05", "clockStateText": "正常", "shiftType": "2", "shiftTypeText": "下班", "normalTime": "18:00"}
		if day == missingDay {
			out = map[string]any{"id": date + "-out", "isNeedclock": 1.0, "clockState": 3.0,
				"clockStateText": "缺卡", "shiftType": "2", "shiftTypeText": "下班", "normalTime": "18:00"}
		}
		in := map[string]any{"id": date + "-in", "isNeedclock": 1.0, "clockState": 0.0,
			"clockTime": "08:21", "clockStateText": "正常", "shiftType": "1", "shiftTypeText": "上班", "normalTime": "08:30"}
		records = append(records, map[string]any{"dayOfMonth": date, "preOrNext": 2.0,
			"attShiftInfoList": []any{map[string]any{"times": []any{map[string]any{"censusNodes": []any{in, out}}}}}})
	}
	return records
}

// stubAnalysisFlags 固定时钟、登录态与月历接口，并记录请求到的月份。
func stubAnalysisFlags(t *testing.T, now time.Time) *[]string {
	t.Helper()
	originalClock, originalToken, originalHistory := cli.CensusMonthOf, cli.AuthEnsureToken, cli.AttendanceHistoryOf
	t.Cleanup(func() {
		cli.CensusMonthOf, cli.AuthEnsureToken, cli.AttendanceHistoryOf = originalClock, originalToken, originalHistory
	})
	cli.CensusMonthOf = func() time.Time { return now }
	cli.AuthEnsureToken = func(*config.Config, bool) (string, error) { return "fake-token", nil }
	requested := &[]string{}
	cli.AttendanceHistoryOf = func(_ *api.AttendanceClient, month string) ([]any, error) {
		*requested = append(*requested, month)
		switch month {
		case "2026-03":
			return analysisResponse(month, now.Day(), now, 4), nil
		case "2026-02":
			return analysisResponse(month, 28, now, 0), nil
		default:
			return nil, fmt.Errorf("stub: 没有这个月的数据")
		}
	}
	return requested
}

// TestRunAnalysisFlagTransport 从 run() 入口验证四条分析命令的参数解析与成功路径。
func TestRunAnalysisFlagTransport(t *testing.T) {
	emptyEnv(t)
	now := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)
	requested := stubAnalysisFlags(t, now)

	stdout, stderr := captureBoth(t, func() {
		if code := run([]string{"att", "anomalies", "--days", "3"}); code != 0 {
			t.Fatalf("att anomalies code = %d", code)
		}
	})
	if !strings.Contains(stdout, "考勤异常检查（最近 3 天，截至 2026-03-05）") ||
		!strings.Contains(stdout, "2026-03-04  下班  缺卡（正常时间 18:00）") ||
		!strings.Contains(stdout, "不推送通知，也不自动补卡") || stderr != "" {
		t.Fatalf("att anomalies 输出错误：stdout=%q stderr=%q", stdout, stderr)
	}

	// 省略区间参数时取当前月。
	stdout, stderr = captureBoth(t, func() {
		if code := run([]string{"att", "anomalies"}); code != 0 {
			t.Fatalf("att anomalies 默认 code = %d", code)
		}
	})
	if !strings.Contains(stdout, "考勤异常检查（2026-03，截至 2026-03-05）") || stderr != "" {
		t.Fatalf("att anomalies 默认输出错误：stdout=%q stderr=%q", stdout, stderr)
	}

	stdout, _ = captureBoth(t, func() {
		if code := run([]string{"att", "report", "--month", "2026-03", "--compare", "--deduct", "60", "--json"}); code != 0 {
			t.Fatalf("att report code = %d", code)
		}
	})
	var stats analysis.Stats
	if err := json.Unmarshal([]byte(stdout), &stats); err != nil {
		t.Fatalf("att report JSON 解析失败：%v\n%s", err, stdout)
	}
	if stats.Label != "2026-03" || stats.ExpectedDays != 5 || stats.MissingSlots != 1 || stats.PairedDays != 4 ||
		stats.NetMinutes == nil || stats.Compare == nil || stats.Compare.Previous.Label != "2026-02" {
		t.Fatalf("att report JSON 错误：%+v", stats)
	}

	stdout, _ = captureBoth(t, func() {
		if code := run([]string{"att", "calendar", "--month", "2026-03", "--no-color"}); code != 0 {
			t.Fatalf("att calendar code = %d", code)
		}
	})
	if strings.Contains(stdout, "\x1b") || !strings.Contains(stdout, "图例：") || !strings.Contains(stdout, "04缺") {
		t.Fatalf("att calendar 输出错误：%s", stdout)
	}

	stdout, _ = captureBoth(t, func() {
		if code := run([]string{"att", "export", "--month", "2026-03", "--format", "csv"}); code != 0 {
			t.Fatalf("att export code = %d", code)
		}
	})
	if !strings.HasPrefix(stdout, "date,shift,status,actual_time,normal_time\n") || !strings.Contains(stdout, "2026-03-04,下班,缺卡,,18:00") {
		t.Fatalf("att export 输出错误：%s", stdout)
	}
	if !slices.Contains(*requested, "2026-03") || !slices.Contains(*requested, "2026-02") {
		t.Fatalf("请求月份错误：%v", *requested)
	}
}

// TestRunAnalysisFailurePaths 参数冲突、非法值、未知参数与数据缺失都要走失败路径且不发请求。
func TestRunAnalysisFailurePaths(t *testing.T) {
	emptyEnv(t)
	now := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)
	requested := stubAnalysisFlags(t, now)
	before := len(*requested)

	cases := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"att", "anomalies", "--month", "2026-03", "--days", "3"}, 2, "参数冲突"},
		{[]string{"att", "report", "--month", "2026-03", "--week", "2026-03-02"}, 2, "参数冲突"},
		{[]string{"att", "report", "--month", "2026-03", "--year", "2026"}, 2, "参数冲突"},
		{[]string{"att", "anomalies", "--days", "0"}, 2, "--days"},
		{[]string{"att", "anomalies", "--days", "abc"}, 2, "invalid value"},
		{[]string{"att", "anomalies", "--month", "2026-13"}, 2, "月份格式"},
		{[]string{"att", "report", "--year", "2027"}, 2, "还没开始"},
		{[]string{"att", "report", "--deduct", "-5"}, 2, "--deduct"},
		{[]string{"att", "calendar", "--color"}, 2, "flag provided but not defined"},
		{[]string{"att", "export", "--format", "xlsx"}, 2, "--format"},
		{[]string{"att", "export", "--month", "2026-03", "extra"}, 2, "不接受位置参数"},
		{[]string{"att", "anomalies", "--month", "2026-01"}, 1, "考勤明细查询失败或不完整"},
		{[]string{"att", "calendar", "--month", "2026-01"}, 1, "考勤月历查询失败或不完整"},
	}
	for _, item := range cases {
		stdout, stderr := captureBoth(t, func() {
			if code := run(item.args); code != item.code {
				t.Fatalf("%v: code = %d, want %d", item.args, code, item.code)
			}
		})
		if !strings.Contains(stdout+stderr, item.want) {
			t.Errorf("%v: 应提示 %q，实际 stdout=%q stderr=%q", item.args, item.want, stdout, stderr)
		}
	}
	if len(*requested) != before+2 {
		t.Fatalf("只有两个数据缺失的用例该发请求：%v", *requested)
	}
}

// 帮助与用法要列出四条分析命令。
func TestAnalysisCommandsInUsage(t *testing.T) {
	for _, command := range []string{"anomalies", "report", "calendar", "export"} {
		if !isKnownAttCommand(command) {
			t.Errorf("attCommands 里少了 %s", command)
		}
		var builder strings.Builder
		usageTo(&builder)
		attUsageTo(&builder)
		if !strings.Contains(builder.String(), "qmc att "+command) {
			t.Errorf("用法里没有 qmc att %s", command)
		}
		stdout, _ := captureBoth(t, func() {
			if code := run([]string{"att", command, "--help"}); code != 0 {
				t.Fatalf("qmc att %s --help code = %d", command, code)
			}
		})
		if !strings.Contains(stdout, "qmc att "+command+" 的参数") {
			t.Errorf("qmc att %s --help 没有参数说明：%s", command, stdout)
		}
	}
}
