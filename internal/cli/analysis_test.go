package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/analysis"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
)

// analysisNode 造一个需打卡的场次节点，标识与文案都是虚构的。
func analysisNode(shift string, state float64, clockTime, normal, text string) map[string]any {
	label := "上班"
	if shift == "2" {
		label = "下班"
	}
	node := map[string]any{"id": "private-node-" + shift, "isNeedclock": 1.0, "clockState": state,
		"shiftType": shift, "shiftTypeText": label, "normalTime": normal}
	if clockTime != "" {
		node["clockTime"] = clockTime
	}
	if text != "" {
		node["clockStateText"] = text
	}
	return node
}

// withNodeID 换掉节点标识；同一天的两个节点标识必须不同，否则月历会被判为冲突。
func withNodeID(node map[string]any, id string) map[string]any {
	node["id"] = id
	return node
}

func analysisDay(date string, nodes ...any) map[string]any {
	return map[string]any{"dayOfMonth": date, "preOrNext": 2.0,
		"attShiftInfoList": []any{map[string]any{"times": []any{map[string]any{"censusNodes": nodes}}}}}
}

// analysisMonthOf 铺出某个截至今天完整的月份；没点名的日期无需打卡。
func analysisMonthOf(t *testing.T, now time.Time, month string, byDate map[string]map[string]any) []any {
	t.Helper()
	first, err := time.ParseInLocation("2006-01", month, now.Location())
	if err != nil {
		t.Fatal(err)
	}
	last := first.AddDate(0, 1, -1)
	if month == now.Format("2006-01") {
		last = now
	}
	var days []any
	for current := first; !current.After(last); current = current.AddDate(0, 0, 1) {
		date := current.Format(time.DateOnly)
		if day, ok := byDate[date]; ok {
			days = append(days, day)
			continue
		}
		days = append(days, map[string]any{"dayOfMonth": date, "preOrNext": 2.0, "attShiftInfoList": []any{}})
	}
	return days
}

// stubAnalysis 固定时钟、登录态与月历接口；返回记录到的请求月份。
func stubAnalysis(t *testing.T, now time.Time, months map[string][]any) *[]string {
	t.Helper()
	originalClock, originalToken, originalHistory := CensusMonthOf, AuthEnsureToken, AttendanceHistoryOf
	t.Cleanup(func() {
		CensusMonthOf, AuthEnsureToken, AttendanceHistoryOf = originalClock, originalToken, originalHistory
	})
	CensusMonthOf = func() time.Time { return now }
	AuthEnsureToken = func(*config.Config, bool) (string, error) { return "fake-token", nil }
	requested := &[]string{}
	AttendanceHistoryOf = func(_ *api.AttendanceClient, month string) ([]any, error) {
		*requested = append(*requested, month)
		data, ok := months[month]
		if !ok {
			return nil, fmt.Errorf("stub: 没有这个月的数据")
		}
		return data, nil
	}
	return requested
}

var analysisNow = time.Date(2026, 3, 5, 10, 0, 0, 0, time.UTC)

func TestRunSlotsPreservesMultipleShifts(t *testing.T) {
	leave := func(id, shift, normal string) map[string]any {
		return withNodeID(analysisNode(shift, 5, "", normal, "请假"), id)
	}
	morning := leave("morning", "1", "08:30")
	off := leave("off", "1", "07:00")
	off["isNeedclock"] = 0
	first := analysisDay("2026-03-01", morning, morning, leave("noon", "2", "12:00"), off)
	first["attShiftInfoList"] = append(first["attShiftInfoList"].([]any), map[string]any{
		"times": []any{map[string]any{"censusNodes": []any{leave("afternoon", "1", "13:30")}}},
	})
	today := analysisDay("2026-03-05", leave("today", "2", "18:00"))
	grid := analysisMonthOf(t, analysisNow, "2026-03", map[string]map[string]any{
		"2026-03-01": first, "2026-03-05": today,
	})
	padding := analysisDay("2026-03-02", morning)
	padding["preOrNext"] = 3
	grid = append(grid, first, padding, analysisDay("2026-02-28", morning), analysisDay("2026-03-06", morning))
	requested := stubAnalysis(t, analysisNow, map[string][]any{"2026-03": {grid}})
	var code int
	out := captureStdout(t, func() { code = RunSlots(&config.Config{}, Options{}, api.ClockAskForLeave) })
	if code != 0 || !slices.Equal(*requested, []string{"2026-03"}) {
		t.Fatalf("code=%d months=%v output=%s", code, *requested, out)
	}
	for _, want := range []string{
		"请假场次（2026-03，截至 2026-03-05）", "2026-03-01  上班  请假（正常时间 08:30）",
		"2026-03-01  上班  请假（正常时间 13:30）", "2026-03-01  下班  请假（正常时间 12:00）",
		"2026-03-05  下班  请假（正常时间 18:00）", "共 4 个场次，涉及 2 个日期。",
	} {
		if strings.Count(out, want) != 1 {
			t.Errorf("应只出现一次 %q：%s", want, out)
		}
	}
	if strings.Contains(out, "实际") || strings.Contains(out, "天") {
		t.Errorf("不应虚构实打时间或假期天数：%s", out)
	}
}

func TestRunSlotsRejectsIncompleteCalendar(t *testing.T) {
	now := time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)
	node := analysisNode("1", 7, "", "08:30", "出差")
	first := analysisDay("2026-01-01", node)
	conflict := analysisNode("1", 7, "", "08:30", "出差")
	conflict["shiftTypeText"] = "下班"
	for name, second := range map[string]any{
		"缺日":     nil,
		"未知状态":   analysisDay("2026-01-02", analysisNode("1", 9, "", "", "出差")),
		"缺少状态":   analysisDay("2026-01-02", map[string]any{"isNeedclock": 1, "shiftType": "1"}),
		"未知场次":   analysisDay("2026-01-02", analysisNode("9", 7, "", "", "出差")),
		"场次冲突":   analysisDay("2026-01-02", conflict),
		"重复节点冲突": analysisDay("2026-01-02", node, analysisNode("1", 5, "", "", "请假")),
	} {
		t.Run(name, func(t *testing.T) {
			stubAnalysis(t, now, map[string][]any{"2026-01": {first, second}})
			for _, jsonOut := range []bool{false, true} {
				var code int
				var out string
				diag := captureStderr(t, func() {
					out = captureStdout(t, func() {
						code = RunSlots(&config.Config{}, Options{JSONOut: jsonOut}, api.ClockBusinessTrip)
					})
				})
				if code != 1 || out != "" || !strings.Contains(diag, "不完整") || !strings.Contains(diag, "2026-01") {
					t.Fatalf("不完整时不能返回部分统计 json=%t code=%d stdout=%q stderr=%q", jsonOut, code, out, diag)
				}
			}
		})
	}
}

// 今天未到正常时间的缺卡标记不算异常；同一场次的重复节点只提醒一次。
func TestRunAnomaliesSkipsNotDueAndDeduplicates(t *testing.T) {
	missing := func(id string) map[string]any {
		return withNodeID(analysisNode("2", float64(api.ClockMissingCard), "", "18:00", "缺卡"), id)
	}
	march := analysisMonthOf(t, analysisNow, "2026-03", map[string]map[string]any{
		"2026-03-04": analysisDay("2026-03-04",
			analysisNode("1", 0, "08:21", "08:30", "正常"), missing("a"), missing("b")),
		"2026-03-05": analysisDay("2026-03-05",
			analysisNode("1", float64(api.ClockLate), "08:41", "08:30", "迟到"),
			missing("c"),
			withNodeID(analysisNode("2", float64(api.ClockNotClockedIn), "", "", ""), "d")),
		"2026-03-03": analysisDay("2026-03-03", analysisNode("1", 0, "08:21", "08:30", "正常")),
	})
	requested := stubAnalysis(t, analysisNow, map[string][]any{"2026-03": march})

	output := captureStdout(t, func() {
		if code := RunAnomalies(&config.Config{Phone: "00000000000"}, Options{Days: 3}); code != 0 {
			t.Fatalf("RunAnomalies code = %d", code)
		}
	})
	if strings.Join(*requested, ",") != "2026-03" {
		t.Fatalf("请求月份错误：%v", *requested)
	}
	for _, want := range []string{"最近 3 天", "已检查 3 天", "2026-03-04  下班  缺卡（正常时间 18:00）",
		"2026-03-05  上班  迟到（正常时间 08:30，实际 08:41）"} {
		if !strings.Contains(output, want) {
			t.Errorf("异常提醒缺少 %q：\n%s", want, output)
		}
	}
	if strings.Count(output, "缺卡") != 1 {
		t.Errorf("同一场次的重复缺卡节点应去重：%s", output)
	}
	if strings.Contains(output, "private-node") || strings.Contains(output, "00000000000") {
		t.Fatalf("异常提醒不该带节点标识或账号：%s", output)
	}
	t.Logf("异常提醒示例：\n%s", output)
}

// JSON 输出同样结论；缺的月份如实标注，全部缺失时报错退出。
func TestRunAnomaliesJSONAndPartialData(t *testing.T) {
	now := time.Date(2026, 3, 5, 10, 0, 0, 0, time.UTC)
	january := analysisMonthOf(t, now, "2026-01", map[string]map[string]any{
		"2026-01-05": analysisDay("2026-01-05", analysisNode("2", float64(api.ClockMissingCard), "", "18:00", "缺卡")),
	})
	march := analysisMonthOf(t, now, "2026-03", nil)
	stubAnalysis(t, now, map[string][]any{"2026-01": january, "2026-03": march}) // 2026-02 没有数据

	output := captureStdout(t, func() {
		if code := RunAnomalies(&config.Config{}, Options{Days: 6, JSONOut: true}); code != 0 {
			t.Fatalf("RunAnomalies code = %d", code)
		}
	})
	var result analysis.Anomalies
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		t.Fatalf("JSON 解析失败：%v\n%s", err, output)
	}
	if len(result.Items) != 0 || result.DataComplete || strings.Join(result.MissingMonths, ",") != "2026-02" ||
		result.Range != "最近 6 天" {
		t.Fatalf("缺的月份不该推断缺卡：%+v", result)
	}
	if strings.Contains(output, "private-node") {
		t.Fatalf("JSON 不该带节点标识：%s", output)
	}

	output = captureStdout(t, func() {
		if code := RunAnomalies(&config.Config{}, Options{Month: "2026-02"}); code != 1 {
			t.Fatalf("整月缺失应返回 1，实际 %d", code)
		}
	})
	if !strings.Contains(output, "考勤明细查询失败或不完整") {
		t.Fatalf("整月缺失应有说明：%s", output)
	}
}

// 区间参数互斥，非法值在取登录态之前拒绝。
func TestAnalysisRejectsConflictingOptions(t *testing.T) {
	originalToken := AuthEnsureToken
	AuthEnsureToken = func(*config.Config, bool) (string, error) {
		t.Fatal("参数错误时不该请求登录态")
		return "", nil
	}
	t.Cleanup(func() { AuthEnsureToken = originalToken })
	originalClock := CensusMonthOf
	CensusMonthOf = func() time.Time { return analysisNow }
	t.Cleanup(func() { CensusMonthOf = originalClock })

	cases := []struct {
		run     func(*config.Config, Options) int
		options Options
		want    string
	}{
		{RunAnomalies, Options{Month: "2026-03", Days: 3}, "参数冲突"},
		{RunReport, Options{Month: "2026-03", Week: "2026-03-02"}, "参数冲突"},
		{RunReport, Options{Year: "2026", Days: 7}, "参数冲突"},
		{RunExport, Options{Month: "2026-03", Week: "2026-03-02"}, "参数冲突"},
		{RunAnomalies, Options{Month: "2026-13"}, "月份格式"},
		{RunAnomalies, Options{Month: "2026-04"}, "还没开始"},
		{RunAnomalies, Options{Days: 32}, "--days"},
		{RunReport, Options{Week: "2026-03-09"}, "还没开始"},
		{RunReport, Options{Year: "2027"}, "还没开始"},
		{RunReport, Options{Deduct: -1}, "--deduct"},
		{RunCalendar, Options{Month: "2026-1"}, "月份格式"},
		{RunExport, Options{Format: "xlsx"}, "--format"},
	}
	for _, item := range cases {
		output := captureStdout(t, func() {
			if code := item.run(&config.Config{}, item.options); code != 2 {
				t.Fatalf("%+v: code 应为 2", item.options)
			}
		})
		if !strings.Contains(output, item.want) {
			t.Errorf("%+v: 应提示 %q，实际 %s", item.options, item.want, output)
		}
	}
}

// reportFixture 造 2026-03 与 2026-02 两个月的虚构月历。
func reportFixture(t *testing.T, now time.Time) map[string][]any {
	t.Helper()
	pair := func(date, in, out string) map[string]any {
		return analysisDay(date,
			withNodeID(analysisNode("1", 0, in, "08:30", "正常"), date+"-in"),
			withNodeID(analysisNode("2", 0, out, "18:00", "正常"), date+"-out"))
	}
	march := analysisMonthOf(t, now, "2026-03", map[string]map[string]any{
		"2026-03-02": pair("2026-03-02", "08:20", "18:10"),
		"2026-03-03": pair("2026-03-03", "08:30", "20:30"),
		"2026-03-04": analysisDay("2026-03-04",
			withNodeID(analysisNode("1", 0, "08:25", "08:30", "正常"), "m4-in"),
			withNodeID(analysisNode("2", float64(api.ClockMissingCard), "", "18:00", "缺卡"), "m4-out")),
		"2026-03-05": analysisDay("2026-03-05",
			withNodeID(analysisNode("1", 0, "08:22", "08:30", "正常"), "m5-in"),
			withNodeID(analysisNode("2", float64(api.ClockNotClockedIn), "", "18:00", ""), "m5-out")),
	})
	february := analysisMonthOf(t, now, "2026-02", map[string]map[string]any{
		"2026-02-27": pair("2026-02-27", "08:20", "18:00"),
		"2026-02-28": pair("2026-02-28", "08:30", "18:30"),
	})
	return map[string][]any{"2026-03": march, "2026-02": february}
}

// 月报口径：跨度只算有效配对；今天未到时间的场次不算缺卡；扣休与对比各自生效。
func TestRunReportMonthWithDeductAndCompare(t *testing.T) {
	now := analysisNow
	requested := stubAnalysis(t, now, reportFixture(t, now))
	output := captureStdout(t, func() {
		if code := RunReport(&config.Config{}, Options{Month: "2026-03", Deduct: 60, Compare: true}); code != 0 {
			t.Fatalf("RunReport code = %d", code)
		}
	})
	if strings.Join(*requested, ",") != "2026-03,2026-02" {
		t.Fatalf("请求月份错误：%v", *requested)
	}
	for _, want := range []string{
		"考勤报表（2026-03，2026-03-01 至 2026-03-05，截至 2026-03-05）",
		"应出勤：4 天", "打卡完整：2 天", "缺卡：1 天（1 场次）", "未到时间、未打卡或待核实：1 场次",
		"有效配对：2 天，累计跨度 21 小时 50 分", "平均上班 08:25 / 平均下班 19:20",
		"最长一天：2026-03-03，12 小时 0 分", "超过 10 小时：1 天 / 超过 11 小时：1 天 / 超过 12 小时：0 天",
		"净时长估算（每个有效配对日扣休 60 分钟，单日不低于 0）：19 小时 50 分",
		"区间包含今天", "不代表官方工时或加班", "对比上一期（2026-02）",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("报表缺少 %q：\n%s", want, output)
		}
	}
	t.Logf("报表示例：\n%s", output)
}

// JSON 报表给脚本：字段齐全，今天的未到时间场次不计缺卡。
func TestRunReportJSON(t *testing.T) {
	now := analysisNow
	stubAnalysis(t, now, reportFixture(t, now))
	output := captureStdout(t, func() {
		if code := RunReport(&config.Config{}, Options{Month: "2026-03", JSONOut: true}); code != 0 {
			t.Fatalf("RunReport code = %d", code)
		}
	})
	var stats analysis.Stats
	if err := json.Unmarshal([]byte(output), &stats); err != nil {
		t.Fatalf("JSON 解析失败：%v\n%s", err, output)
	}
	if stats.ExpectedDays != 4 || stats.CompleteDays != 2 || stats.MissingSlots != 1 || stats.PairedDays != 2 ||
		stats.TotalSpanMinutes != 1310 || stats.LongestDate != "2026-03-03" || stats.NetMinutes != nil || !stats.DataComplete {
		t.Fatalf("JSON 报表错误：%+v", stats)
	}
	if strings.Contains(output, "private-node") || strings.Contains(output, "fake-token") {
		t.Fatalf("JSON 不该带节点标识或凭据：%s", output)
	}
}

// 全年报表跨年裁剪到今天；部分月份缺失时如实标注而不是报错。
func TestRunReportYearMarksMissingMonths(t *testing.T) {
	now := time.Date(2026, 3, 5, 10, 0, 0, 0, time.UTC)
	months := reportFixture(t, now)
	stubAnalysis(t, now, months) // 2026-01 没有数据
	output := captureStdout(t, func() {
		if code := RunReport(&config.Config{}, Options{Year: "2026"}); code != 0 {
			t.Fatalf("RunReport code = %d", code)
		}
	})
	if !strings.Contains(output, "2026-01-01 至 2026-03-05") || !strings.Contains(output, "数据不完整：2026-01") {
		t.Fatalf("全年报表应裁剪到今天并标注缺失月份：\n%s", output)
	}
}

// 月历：图例齐全、无色模式不含转义序列，JSON 逐日给状态。
func TestRunCalendarTextAndJSON(t *testing.T) {
	now := analysisNow
	stubAnalysis(t, now, reportFixture(t, now))
	output := captureStdout(t, func() {
		if code := RunCalendar(&config.Config{}, Options{Month: "2026-03", NoColor: true}); code != 0 {
			t.Fatalf("RunCalendar code = %d", code)
		}
	})
	if strings.Contains(output, "\x1b") || !strings.Contains(output, "考勤月历（2026-03，截至 2026-03-05）") ||
		!strings.Contains(output, "图例：") || !strings.Contains(output, "03正  04缺  05正") {
		t.Fatalf("月历文本错误：\n%s", output)
	}
	t.Logf("月历示例：\n%s", output)

	output = captureStdout(t, func() {
		if code := RunCalendar(&config.Config{}, Options{Month: "2026-03", JSONOut: true}); code != 0 {
			t.Fatalf("RunCalendar JSON code = %d", code)
		}
	})
	var calendar analysis.Calendar
	if err := json.Unmarshal([]byte(output), &calendar); err != nil {
		t.Fatalf("JSON 解析失败：%v\n%s", err, output)
	}
	if len(calendar.Items) != 31 || calendar.Items[30].Date != "2026-03-31" {
		t.Fatalf("月历应铺满整月：%d", len(calendar.Items))
	}
	if calendar.Items[3].Status != analysis.StatusMissing || calendar.Items[4].Status != analysis.StatusNormal ||
		calendar.Items[5].Status != analysis.StatusFuture || calendar.Items[5].Shifts != nil {
		t.Fatalf("月历状态错误：%+v", calendar.Items[3:6])
	}
	if strings.Contains(output, "private-node") || strings.Contains(output, "\x1b") {
		t.Fatalf("月历 JSON 不该带节点标识或颜色：%s", output)
	}
}

// 月历数据不全时报错退出，不拿半份月历充数。
func TestRunCalendarRejectsIncompleteMonth(t *testing.T) {
	now := analysisNow
	stubAnalysis(t, now, map[string][]any{})
	output := captureStdout(t, func() {
		if code := RunCalendar(&config.Config{}, Options{Month: "2026-03"}); code != 1 {
			t.Fatalf("RunCalendar code 应为 1")
		}
	})
	if !strings.Contains(output, "考勤月历查询失败或不完整") {
		t.Fatalf("应有失败说明：%s", output)
	}
}

// 导出：CSV 表头与行数正确、字段最小化；JSON 标注区间与缺失月份。
func TestRunExportCSVAndJSON(t *testing.T) {
	now := analysisNow
	stubAnalysis(t, now, reportFixture(t, now))
	output := captureStdout(t, func() {
		if code := RunExport(&config.Config{}, Options{Month: "2026-03"}); code != 0 {
			t.Fatalf("RunExport code = %d", code)
		}
	})
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	if lines[0] != "date,shift,status,actual_time,normal_time" || len(lines) != 9 {
		t.Fatalf("CSV 表头或行数错误：%q", lines)
	}
	if !slices.Contains(lines, "2026-03-04,下班,缺卡,,18:00") || !slices.Contains(lines, "2026-03-05,下班,未到时间,,18:00") {
		t.Fatalf("CSV 内容错误：%q", lines)
	}
	for _, forbidden := range []string{"private-node", "fake-token", "00000000000", "姓名", "address"} {
		if strings.Contains(output, forbidden) {
			t.Fatalf("CSV 不该含 %q：%s", forbidden, output)
		}
	}

	output = captureStdout(t, func() {
		if code := RunExport(&config.Config{}, Options{Month: "2026-03", Format: "JSON"}); code != 0 {
			t.Fatalf("RunExport JSON code = %d", code)
		}
	})
	var result analysis.Export
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		t.Fatalf("JSON 解析失败：%v\n%s", err, output)
	}
	if result.Label != "2026-03" || result.Start != "2026-03-01" || result.End != "2026-03-05" ||
		!result.DataComplete || len(result.Items) != 8 || result.Items[0].Shift != "上班" {
		t.Fatalf("JSON 导出错误：%+v", result)
	}
}

// 导出的认证日志必须留在标准错误：标准输出只装格式化数据。
func TestExportKeepsAuthLogOffStdout(t *testing.T) {
	originalClock := CensusMonthOf
	CensusMonthOf = func() time.Time { return analysisNow }
	t.Cleanup(func() { CensusMonthOf = originalClock })
	saved := AttendanceHistoryOf
	AttendanceHistoryOf = func(*api.AttendanceClient, string) ([]any, error) {
		return reportFixture(t, analysisNow)["2026-03"], nil
	}
	t.Cleanup(func() { AttendanceHistoryOf = saved })
	t.Setenv("QMC_LOG_DIR", t.TempDir())
	originalToken := AuthEnsureToken
	AuthEnsureToken = func(*config.Config, bool) (string, error) {
		log.Info("token 检查：示例续期日志")
		return "fake-token", nil
	}
	t.Cleanup(func() { AuthEnsureToken = originalToken })
	cfg := &config.Config{Token: "example.invalid"}
	var stdout, stderr bytes.Buffer
	log.SetOutput(&stderr)
	t.Cleanup(func() { log.SetOutput(nil) })
	old := os.Stdout
	oldErr := os.Stderr
	reader, writer, _ := os.Pipe()
	collected := make(chan string, 1)
	errCollected := make(chan string, 1)
	go func() { data, _ := io.ReadAll(reader); collected <- string(data) }()
	errorReader, errorWriter, _ := os.Pipe()
	go func() { data, _ := io.ReadAll(errorReader); errCollected <- string(data) }()
	os.Stdout = writer
	os.Stderr = errorWriter
	code := RunExport(cfg, Options{Format: "json", Month: "2026-03", JSONOut: true, NoProbe: true})
	os.Stdout = old
	os.Stderr = oldErr
	_ = writer.Close()
	_ = errorWriter.Close()
	stdout.WriteString(<-collected)
	stderr.WriteString(<-errCollected)
	var report analysis.Export
	if code != 0 || json.NewDecoder(&stdout).Decode(&report) != nil || len(report.Items) != 8 {
		t.Fatalf("导出解析失败 code=%d %q", code, stdout.String())
	}
	if !strings.Contains(stderr.String(), "token 检查") {
		t.Fatalf("认证日志应在标准错误 %q", stderr.String())
	}
}
