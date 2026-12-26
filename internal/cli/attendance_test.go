package cli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

// censusFixture 造一份虚构统计响应（张三/技术部/示例园区，全部假值）。
func censusFixture() (map[string]any, []any) {
	summary := map[string]any{
		"absent": 0.5, "avgTimes": 7.75, "late": 1.0, "leaEarly": 0.0, "missCard": 2.0,
		"UserData": map[string]any{"userName": "张三", "departName": "技术部", "workDays": 20},
	}
	var days []any
	for index, date := range []string{"2026-12-01", "2026-12-02", "2026-12-03"} {
		state := api.ClockMissingCard
		if index == 0 {
			state = api.ClockLate
		}
		node := map[string]any{"id": "private-id", "clockAddress": "示例园区", "isNeedclock": 1, "clockState": state}
		slot := map[string]any{"censusNodes": []any{node}}
		shift := map[string]any{"times": []any{slot}}
		days = append(days, map[string]any{"dayOfMonth": date, "preOrNext": 2, "attShiftInfoList": []any{shift}})
	}
	return summary, []any{days}
}

// fakeCensus 注入假接口实现，并记录收到的 month 参数。
func fakeCensus(t *testing.T, wantMonth string, summary map[string]any, weeks []any) func() {
	t.Helper()
	originalClock := censusMonthOf
	censusMonthOf = func() time.Time { return time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { censusMonthOf = originalClock })
	originalSummary := attendanceSummaryOf
	originalDetails := attendanceDetailsOf
	originalToken := authEnsureToken
	attendanceSummaryOf = func(client *api.AttendanceClient, month string) (map[string]any, error) {
		if month != wantMonth {
			t.Errorf("month 参数 = %q，应为 %q", month, wantMonth)
		}
		return map[string]any{"success": true, "result": summary}, nil
	}
	attendanceDetailsOf = func(client *api.AttendanceClient, month string) ([]any, error) {
		if month != wantMonth {
			t.Errorf("明细 month 参数 = %q，应为 %q", month, wantMonth)
		}
		return weeks, nil
	}
	authEnsureToken = func(cfg *config.Config, probe bool) (string, error) {
		return "token", nil
	}
	return func() {
		attendanceSummaryOf = originalSummary
		attendanceDetailsOf = originalDetails
		authEnsureToken = originalToken
	}
}

func TestRunAttendanceTextOutput(t *testing.T) {
	summary, weeks := censusFixture()
	restore := fakeCensus(t, "2026-12", summary, weeks)
	defer restore()
	cfg := &config.Config{}
	output := captureStdout(t, func() {
		if code := RunAttendance(cfg, Options{Month: "2026-12"}); code != 0 {
			t.Errorf("该成功，实际 %d", code)
		}
	})
	if strings.Contains(output, "出勤天数") {
		t.Error("不应显示其他接口的指标")
	}
	for _, want := range []string{
		"个人月度考勤统计（2026-12）",
		"迟到：1 次",
		"早退：0 次",
		"缺卡：2 次",
		"旷工：0.5 天",
		"平均工时：7.75 小时",
		"有需打卡节点的天数：3 天",
		"缺卡：2 天（2 场次）",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("文本输出应包含 %q：%q", want, output)
		}
	}
}

func TestRunAttendanceJSONOutput(t *testing.T) {
	summary, weeks := censusFixture()
	restore := fakeCensus(t, "2026-12", summary, weeks)
	defer restore()
	cfg := &config.Config{}
	output := captureStdout(t, func() {
		if code := RunAttendance(cfg, Options{Month: "2026-12", JSONOut: true}); code != 0 {
			t.Errorf("该成功，实际 %d", code)
		}
	})
	for _, sensitive := range []string{"details_raw", "summary_raw", "张三", "技术部", "示例园区", "private-id"} {
		if strings.Contains(output, sensitive) {
			t.Error("JSON 不应包含原始记录或身份信息")
		}
	}
	var report api.CensusMonth
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatalf("JSON 输出该能解析：%v\n%s", err, output)
	}
	if report.Month != "2026-12" || !report.HasSummary || !report.HasDetails {
		t.Errorf("JSON 报告不完整：%+v", report)
	}
	if report.Summary.LateTimes == nil || *report.Summary.LateTimes != 1 {
		t.Errorf("迟到次数不对：%v", report.Summary.LateTimes)
	}
	if report.Stats == nil || report.Stats.MissingCount != 2 {
		t.Errorf("缺卡场次不对：%+v", report.Stats)
	}
}

// 省略月份时取当前月。
func TestAttendanceMonthDefaultsToCurrent(t *testing.T) {
	month, err := attendanceMonth("", time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC))
	if err != nil || month != "2026-12" {
		t.Errorf("默认月 = %q, %v", month, err)
	}
}

// 月份格式错误要给出明确提示；闰年 2 月合法。
func TestAttendanceMonthRejectsBadFormat(t *testing.T) {
	for _, value := range []string{"2026-13", "2026/12", "12月", "2026-12-01"} {
		if _, err := attendanceMonth(value, time.Time{}); err == nil {
			t.Errorf("格式 %q 该报错", value)
		}
	}
	if _, err := attendanceMonth("2026-02", time.Time{}); err != nil {
		t.Errorf("合法月份不该报错：%v", err)
	}
	if _, err := attendanceMonth("2000-02", time.Time{}); err != nil {
		t.Errorf("闰年 2 月该接受：%v", err)
	}
}

// 月份参数会去掉首尾空白。
func TestAttendanceMonthNormalizes(t *testing.T) {
	month, err := attendanceMonth(" 2024-02 ", time.Time{})
	if err != nil || month != "2024-02" {
		t.Errorf("规范化 = %q, %v", month, err)
	}
}

// 明细接口失败时统计照常输出。
func TestRunAttendanceSurvivesDetailFailure(t *testing.T) {
	defer fakeCensus(t, "2026-12", map[string]any{"late": 1.0}, nil)()
	attendanceDetailsOf = func(client *api.AttendanceClient, month string) ([]any, error) {
		return nil, errors.New("明细解析失败")
	}
	cfg := &config.Config{}
	output := captureStdout(t, func() {
		if code := RunAttendance(cfg, Options{Month: "2026-12"}); code != 0 {
			t.Errorf("明细失败时该照常成功，实际 %d", code)
		}
	})
	if !strings.Contains(output, "迟到：1 次") {
		t.Errorf("汇总该照常输出：%q", output)
	}
	if strings.Contains(output, "按每日明细核对") {
		t.Error("明细失败时不该有核对段")
	}
}

// 无数据月：汇总缺失时明确说明，不当 0。
func TestRunAttendanceWithoutData(t *testing.T) {
	restore := fakeCensus(t, "2025-01", map[string]any{}, []any{})
	defer restore()
	cfg := &config.Config{}
	output := captureStdout(t, func() {
		if code := RunAttendance(cfg, Options{Month: "2025-01"}); code != 0 {
			t.Errorf("无数据月该正常返回，实际 %d", code)
		}
	})
	if !strings.Contains(output, "未识别到服务端统计汇总") {
		t.Errorf("该说明无汇总：%q", output)
	}
}

// 未结算月（字段缺失）不当 0。
func TestRunAttendanceUnsettledFieldsNotZero(t *testing.T) {
	summary := map[string]any{"late": 0.0, "missCard": nil}
	restore := fakeCensus(t, "2026-12", summary, []any{})
	defer restore()
	cfg := &config.Config{}
	output := captureStdout(t, func() {
		if code := RunAttendance(cfg, Options{Month: "2026-12"}); code != 0 {
			t.Errorf("该成功，实际 %d", code)
		}
	})
	if strings.Contains(output, "缺卡：0 次") {
		t.Error("未结算的缺卡不该当 0 输出")
	}
	if !strings.Contains(output, "迟到：0 次") || strings.Contains(output, "未识别到服务端统计汇总") {
		t.Errorf("有值的字段该输出：%q", output)
	}
}

func TestAttendanceSkipDetails(t *testing.T) {
	defer fakeCensus(t, "2026-12", nil, nil)()
	calls := 0
	attendanceSummaryOf = func(client *api.AttendanceClient, month string) (map[string]any, error) {
		calls++
		return map[string]any{"success": true, "result": map[string]any{"missCard": 0.0}}, nil
	}
	attendanceDetailsOf = func(client *api.AttendanceClient, month string) ([]any, error) {
		t.Fatal("--no-details 不应请求明细")
		return nil, nil
	}
	output := captureStdout(t, func() {
		if code := RunAttendance(&config.Config{}, Options{JSONOut: true, SkipDetails: true}); code != 0 {
			t.Errorf("退出码 = %d", code)
		}
	})
	var report api.CensusMonth
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || !report.HasSummary || report.Summary.MissTimes == nil || *report.Summary.MissTimes != 0 ||
		report.HasDetails || report.Stats != nil || len(report.Details) != 0 || strings.Contains(output, "late_times") {
		t.Errorf("汇总请求数 = %d，输出 = %s", calls, output)
	}
}

func TestAttendanceSummaryError(t *testing.T) {
	defer fakeCensus(t, "2026-12", nil, nil)()
	attendanceSummaryOf = func(client *api.AttendanceClient, month string) (map[string]any, error) {
		return nil, errors.New("汇总查询失败")
	}
	attendanceDetailsOf = func(client *api.AttendanceClient, month string) ([]any, error) {
		t.Fatal("汇总请求失败后不应继续请求明细")
		return nil, nil
	}
	output := captureStdout(t, func() {
		if code := RunAttendance(&config.Config{}, Options{}); code != 1 {
			t.Errorf("退出码 = %d", code)
		}
	})
	if !strings.Contains(output, "汇总查询失败") || strings.Contains(output, "统计汇总") {
		t.Errorf("请求失败不应当作空汇总：%s", output)
	}
}

func TestAttendanceMissingResultPreservesJSONDetails(t *testing.T) {
	_, groups := censusFixture()
	defer fakeCensus(t, "2026-12", nil, groups)()
	for _, payload := range []map[string]any{
		{"success": true}, {"success": true, "result": nil}, {"success": true, "result": map[string]any{}},
		{"success": true, "result": []any{}}, {"success": true, "result": map[string]any{"unknown": 0}},
	} {
		attendanceSummaryOf = func(client *api.AttendanceClient, month string) (map[string]any, error) {
			return payload, nil
		}
		output := captureStdout(t, func() {
			if code := RunAttendance(&config.Config{}, Options{JSONOut: true}); code != 0 {
				t.Errorf("退出码 = %d", code)
			}
		})
		var report api.CensusMonth
		if err := json.Unmarshal([]byte(output), &report); err != nil {
			t.Fatal(err)
		}
		if report.HasSummary || report.Summary != (api.CensusSummary{}) || !report.HasDetails ||
			report.Stats == nil || report.Stats.MissingCount != 2 || len(report.Details) != 3 {
			t.Errorf("未识别汇总时应保留有效明细：%s", output)
		}
	}
}

func TestAttendanceNoSummaryStillShowsNodeStats(t *testing.T) {
	_, groups := censusFixture()
	defer fakeCensus(t, "2026-12", nil, groups)()
	output := captureStdout(t, func() {
		RunAttendance(&config.Config{}, Options{})
	})
	if !strings.Contains(output, "截至 2026-12-03") || !strings.Contains(output, "缺卡：2 天（2 场次）") {
		t.Errorf("缺少独立的明细核对：%s", output)
	}
}

func TestAttendanceIncompleteJSON(t *testing.T) {
	_, groups := censusFixture()
	defer fakeCensus(t, "2026-12", nil, groups[0].([]any)[:1])()
	output := captureStdout(t, func() {
		RunAttendance(&config.Config{}, Options{JSONOut: true})
	})
	var report api.CensusMonth
	if json.Unmarshal([]byte(output), &report) != nil || report.HasDetails || strings.Contains(output, "\"stats\"") {
		t.Errorf("不完整明细不应有统计：%s", output)
	}
}
