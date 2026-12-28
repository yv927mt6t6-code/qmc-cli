package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

func historyFixture(now time.Time) []any {
	previous := now.AddDate(0, -1, 0).Format("2006-01")
	current := now.Format("2006-01")
	return []any{
		historyMonthFixture(current, now.Day(), now.Day(), now),
		historyMonthFixture(previous, 1, 1, now),
	}
}

func historyMonthFixture(month string, start, end int, now time.Time) []any {
	var days []any
	for day := start; day <= end; day++ {
		monthStart, _ := time.ParseInLocation("2006-01", month, now.Location())
		date := time.Date(monthStart.Year(), monthStart.Month(), day, 0, 0, 0, 0, now.Location())
		first := map[string]any{"id": "node-1", "isNeedclock": 1.0, "clockState": 0.0,
			"clockTime": "08:21", "clockStateText": "正常", "shiftType": "1", "shiftTypeText": "上班"}
		second := map[string]any{"id": "node-2", "isNeedclock": 1.0, "clockState": -1.0,
			"shiftType": "2", "shiftTypeText": "下班"}
		days = append(days, map[string]any{
			"dayOfMonth": date.Format("2006-01-02"), "preOrNext": 2.0,
			"attShiftInfoList": []any{map[string]any{"times": []any{map[string]any{
				"censusNodes": []any{first, second},
			}}}},
		})
	}
	return days
}

func TestRunHistoryJSONShowsActualTimesOnly(t *testing.T) {
	now := time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)
	originalClock := censusMonthOf
	censusMonthOf = func() time.Time { return now }
	t.Cleanup(func() { censusMonthOf = originalClock })
	originalHistory := attendanceHistoryOf
	var requested []string
	attendanceHistoryOf = func(_ *api.AttendanceClient, month string) ([]any, error) {
		requested = append(requested, month)
		if month == "2026-01" {
			return historyMonthFixture("2026-01", 1, 31, now), nil
		}
		return historyMonthFixture("2026-02", 1, 1, now), nil
	}
	t.Cleanup(func() { attendanceHistoryOf = originalHistory })
	originalToken := authEnsureToken
	authEnsureToken = func(_ *config.Config, _ bool) (string, error) { return "token", nil }
	t.Cleanup(func() { authEnsureToken = originalToken })

	var output string
	stdout := captureStdout(t, func() {
		if code := RunHistory(&config.Config{}, Options{Days: 3, JSONOut: true}); code != 0 {
			t.Fatalf("RunHistory code = %d", code)
		}
	})
	output = stdout
	if strings.Join(requested, ",") != "2026-01,2026-02" {
		t.Fatalf("月份请求错误：%v", requested)
	}
	var report api.HistoryReport
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatalf("JSON 输出不该解析失败：%v\n%s", err, output)
	}
	if report.Days != 3 || len(report.Items) != 3 || report.Items[0].Date != "2026-01-30" {
		t.Fatalf("历史跨月截取错误：%+v", report)
	}
	if report.AsOf != "2026-02-01" {
		t.Fatalf("JSON 截止日期错误：%q", report.AsOf)
	}
	if report.Items[0].Records[0].ActualTime == "" || report.Items[0].Records[1].ActualTime != "" {
		t.Fatalf("只应展示实打卡时间：%+v", report.Items[0])
	}
	for _, sensitive := range []string{"node-1", "node-2", "private"} {
		if strings.Contains(output, sensitive) {
			t.Fatalf("JSON 不该泄漏原始节点标识：%s", output)
		}
	}
}

func TestRunHistoryValidatesDays(t *testing.T) {
	originalToken := authEnsureToken
	authEnsureToken = func(_ *config.Config, _ bool) (string, error) {
		t.Fatal("参数无效时不应请求 token")
		return "", nil
	}
	t.Cleanup(func() { authEnsureToken = originalToken })
	for _, days := range []int{0, 32, -1} {
		output := captureStdout(t, func() {
			if code := RunHistory(&config.Config{}, Options{Days: days}); code != 2 {
				t.Fatalf("days=%d code = %d", days, code)
			}
		})
		if !strings.Contains(output, "1-31") {
			t.Fatalf("参数错误提示缺失：%s", output)
		}
	}
}

func TestHistoryMonthsSpansBoundary(t *testing.T) {
	now := time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC)
	if got := api.RequiredHistoryMonths(3, now); strings.Join(got, ",") != "2026-03" {
		t.Fatalf("current-only months = %v", got)
	}
	if got := api.RequiredHistoryMonths(3, now); got[0] != "2026-03" {
		t.Fatalf("first month = %s", got[0])
	}
	now = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	if got := api.RequiredHistoryMonths(3, now); strings.Join(got, ",") != "2026-02,2026-03" {
		t.Fatalf("boundary months = %v", got)
	}
}
