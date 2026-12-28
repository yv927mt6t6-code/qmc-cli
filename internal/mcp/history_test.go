package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

// historyMonthFixture 造一个月度考勤明细：每天两条班次记录，节点 id 用虚构值。
func historyMonthFixture(month string, start, end int, now time.Time) []any {
	var days []any
	monthStart, _ := time.ParseInLocation("2006-01", month, now.Location())
	for day := start; day <= end; day++ {
		date := time.Date(monthStart.Year(), monthStart.Month(), day, 0, 0, 0, 0, now.Location())
		first := map[string]any{"id": "node-1", "isNeedclock": 1.0, "clockState": 0.0,
			"clockTime": "08:18:01", "clockStateText": "正常", "shiftType": "1", "shiftTypeText": "上班"}
		second := map[string]any{"id": "node-2", "isNeedclock": 1.0, "clockState": 0.0,
			"clockTime": "18:02:00", "clockStateText": "正常", "shiftType": "2", "shiftTypeText": "下班"}
		days = append(days, map[string]any{
			"dayOfMonth": date.Format("2006-01-02"), "preOrNext": 2.0,
			"attShiftInfoList": []any{map[string]any{"times": []any{map[string]any{"censusNodes": []any{first, second}}}}},
		})
	}
	return days
}

// historyDaysInMonth 返回某个月份的真实天数，避免造出溢出到下个月的日期。
func historyDaysInMonth(month string, now time.Time) int {
	start, _ := time.ParseInLocation("2006-01", month, now.Location())
	return start.AddDate(0, 1, -1).Day()
}

func historyServer(t *testing.T, readOnly bool) *Server {
	server := newTestServer(t, "QMC_ATTENDANCE_TOKEN=test-token\n")
	server.readOnly = readOnly
	return server
}

// installHistoryFixture 把历史查询换成进程内 stub，并记下查询过的月份。
func installHistoryFixture(t *testing.T, now time.Time, requested *[]string) {
	t.Helper()
	originalQuery := historyQueryOf
	originalNow := historyNowOf
	historyQueryOf = func(_, _, month string) ([]any, error) {
		*requested = append(*requested, month)
		if month == now.AddDate(0, -1, 0).Format("2006-01") {
			return historyMonthFixture(month, 1, historyDaysInMonth(month, now), now), nil
		}
		return historyMonthFixture(month, 1, now.Day(), now), nil
	}
	historyNowOf = func() time.Time { return now }
	t.Cleanup(func() { historyQueryOf, historyNowOf = originalQuery, originalNow })
}

// stubHistoryToken 换掉鉴权，记录只读标志，避免测试碰到真实登录链。
func stubHistoryToken(t *testing.T, token string, readOnlySeen *[]bool) {
	t.Helper()
	original := historyTokenOf
	historyTokenOf = func(_ *config.Config, readOnly bool) (string, error) {
		if readOnlySeen != nil {
			*readOnlySeen = append(*readOnlySeen, readOnly)
		}
		return token, nil
	}
	t.Cleanup(func() { historyTokenOf = original })
}

func historyResponseText(t *testing.T, results []map[string]any) (string, bool) {
	t.Helper()
	result, ok := results[0]["result"].(map[string]any)
	if !ok {
		t.Fatalf("tools/call 该有 result：%v", results[0])
	}
	text, _ := result["content"].([]any)[0].(map[string]any)["text"].(string)
	isError, _ := result["isError"].(bool)
	return text, isError
}

func historyCall(t *testing.T, server *Server, arguments string) (string, bool) {
	t.Helper()
	results := run(t, server, fmt.Sprintf(
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"qmc_att_history","arguments":%s}}`, arguments))
	return historyResponseText(t, results)
}

func decodeHistoryReport(t *testing.T, text string) api.HistoryToolReport {
	t.Helper()
	var report api.HistoryToolReport
	if err := json.Unmarshal([]byte(text), &report); err != nil {
		t.Fatalf("结果该是合法 JSON：%v（%q）", err, text)
	}
	return report
}

// 普通模式与 --read-only 模式都要注册并能调用，readOnlyHint 必须为 true。
func TestHistoryToolListedAndCallableInBothModes(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	for _, readOnly := range []bool{false, true} {
		server := historyServer(t, readOnly)
		var requested []string
		var readOnlySeen []bool
		stubHistoryToken(t, "test-token", &readOnlySeen)
		installHistoryFixture(t, now, &requested)
		results := run(t, server,
			`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"qmc_att_history","arguments":{}}}`)
		result, ok := results[0]["result"].(map[string]any)
		if !ok {
			t.Fatalf("tools/list 该有 result：%v", results[0])
		}
		found := false
		for _, item := range result["tools"].([]any) {
			tool := item.(map[string]any)
			if tool["name"] != "qmc_att_history" {
				continue
			}
			found = true
			annotations, _ := tool["annotations"].(map[string]any)
			if annotations["readOnlyHint"] != true {
				t.Fatalf("qmc_att_history readOnlyHint = %v", annotations["readOnlyHint"])
			}
			if tool["description"] == "" {
				t.Fatal("qmc_att_history 该有说明")
			}
			schema, _ := tool["inputSchema"].(map[string]any)
			properties, _ := schema["properties"].(map[string]any)
			days, _ := properties["days"].(map[string]any)
			if days["type"] != "integer" {
				t.Fatalf("days 该声明为 integer：%v", properties)
			}
		}
		if !found {
			t.Fatalf("tools/list 里该有 qmc_att_history：%v", result["tools"])
		}
		text, isError := historyResponseText(t, results[1:])
		if isError {
			t.Fatalf("两种模式都不该失败：%q", text)
		}
		report := decodeHistoryReport(t, text)
		if report.Days != 7 || len(report.Items) != 7 || report.AsOf != "2026-12-02" {
			t.Fatalf("默认 7 天结果不对：%+v", report)
		}
		if report.Items[0].Date != "2026-11-26" || report.Items[len(report.Items)-1].Date != "2026-12-02" {
			t.Fatalf("默认窗口应含今天并跨月：%+v", report.Items)
		}
		for _, item := range report.Items {
			if item.CheckIn != "08:18:01" || item.CheckOut != "18:02:00" {
				t.Fatalf("该给出实际上下班时间：%+v", item)
			}
			if item.Status != "正常 / 正常" || item.WorkMinutes == nil || *item.WorkMinutes != 583 {
				t.Fatalf("工时应相减后截到整分钟：%+v", item)
			}
		}
		for _, sensitive := range []string{"node-1", "node-2", "\"id\""} {
			if strings.Contains(text, sensitive) {
				t.Fatalf("结果不该泄露节点标识 %q：%q", sensitive, text)
			}
		}
		if strings.Join(requested, ",") != "2026-11,2026-12" {
			t.Fatalf("默认查询月份错误：%v", requested)
		}
		if len(readOnlySeen) != 1 || readOnlySeen[0] != readOnly {
			t.Fatalf("鉴权应按模式走：%v（模式 %v）", readOnlySeen, readOnly)
		}
	}
}

// days 必须真的传到查询层：月份列表与窗口长度都跟着 days 变。
func TestHistoryToolPassesDaysToQueryLayer(t *testing.T) {
	cases := []struct {
		days      int
		now       time.Time
		firstDate string
	}{
		{days: 1, now: time.Date(2026, 3, 2, 10, 0, 0, 0, time.Local), firstDate: "2026-03-02"},
		{days: 5, now: time.Date(2026, 3, 2, 10, 0, 0, 0, time.Local), firstDate: "2026-02-26"},
		{days: 31, now: time.Date(2026, 3, 5, 10, 0, 0, 0, time.Local), firstDate: "2026-02-03"},
	}
	for _, readOnly := range []bool{false, true} {
		for _, testCase := range cases {
			t.Run(fmt.Sprintf("只读=%v/days=%d", readOnly, testCase.days), func(t *testing.T) {
				server := historyServer(t, readOnly)
				var requested []string
				stubHistoryToken(t, "test-token", nil)
				installHistoryFixture(t, testCase.now, &requested)
				text, isError := historyCall(t, server, fmt.Sprintf(`{"days":%d}`, testCase.days))
				if isError {
					t.Fatalf("days=%d 不该失败：%q", testCase.days, text)
				}
				report := decodeHistoryReport(t, text)
				if report.Days != testCase.days || len(report.Items) != testCase.days {
					t.Fatalf("days=%d 结果不对：%+v", testCase.days, report)
				}
				if report.Items[0].Date != testCase.firstDate {
					t.Fatalf("days=%d 窗口起点应为 %s：%+v", testCase.days, testCase.firstDate, report.Items[0])
				}
				if report.Items[len(report.Items)-1].Date != testCase.now.Format(time.DateOnly) {
					t.Fatalf("days=%d 窗口应含今天：%+v", testCase.days, report.Items)
				}
				want := strings.Join(api.RequiredHistoryMonths(testCase.days, testCase.now), ",")
				if strings.Join(requested, ",") != want {
					t.Fatalf("days=%d 查询月份应为 %s，实际 %v", testCase.days, want, requested)
				}
			})
		}
	}
}

// 非法 days 必须在鉴权和请求之前拒绝。
func TestHistoryToolRejectsInvalidDaysBeforeAuth(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{`{"days":0}`, "1-31 的整数"},
		{`{"days":32}`, "1-31 的整数"},
		{`{"days":-1}`, "1-31 的整数"},
		{`{"days":0.5}`, "1-31 的整数"},
		{`{"days":"7"}`, "必须为整数"},
		{`{"days":"seven"}`, "必须为整数"},
		{`{"days":true}`, "必须为整数"},
	}
	originalToken, originalQuery := historyTokenOf, historyQueryOf
	t.Cleanup(func() { historyTokenOf, historyQueryOf = originalToken, originalQuery })
	for _, readOnly := range []bool{false, true} {
		server := newTestServer(t, "")
		server.readOnly = readOnly
		historyTokenOf = func(*config.Config, bool) (string, error) {
			t.Fatalf("非法 days 不该走到鉴权（只读=%v）", readOnly)
			return "", nil
		}
		historyQueryOf = func(_, _, month string) ([]any, error) {
			t.Fatalf("非法 days 不该发查询（只读=%v，月份 %s）", readOnly, month)
			return nil, nil
		}
		for _, testCase := range cases {
			text, isError := historyCall(t, server, testCase.raw)
			if !isError || !strings.Contains(text, testCase.want) {
				t.Fatalf("%s 该提前拒绝并提示 %q（只读=%v）：%q", testCase.raw, testCase.want, readOnly, text)
			}
		}
	}
}

// 只读模式的工具清单里，qmc_contacts 不该再声明会写本地状态的 refresh。
func TestReadOnlyToolListDropsContactRefresh(t *testing.T) {
	for _, item := range toolDefinitions(true) {
		if item["name"] != contactsToolName {
			continue
		}
		schema, _ := item["inputSchema"].(map[string]any)
		properties, _ := schema["properties"].(map[string]any)
		if _, ok := properties["refresh"]; ok {
			t.Fatalf("只读模式不该声明 refresh：%v", properties)
		}
		if _, ok := properties["show_phone"]; !ok {
			t.Fatalf("只读模式仍该保留 show_phone：%v", properties)
		}
		return
	}
	t.Fatal("只读清单里该有 qmc_contacts")
}

// token 要真的传到查询层，且按模式取不同的凭据入口。
func TestHistoryToolUsesModeAwareTokenForQuery(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		server := historyServer(t, readOnly)
		token := "mode-token"
		if readOnly {
			token = "read-only-token"
		}
		var readOnlySeen []bool
		stubHistoryToken(t, token, &readOnlySeen)
		now := time.Date(2026, 5, 2, 9, 0, 0, 0, time.Local)
		originalQuery := historyQueryOf
		originalNow := historyNowOf
		var tokens []string
		var months []string
		historyQueryOf = func(gotToken, _, month string) ([]any, error) {
			tokens = append(tokens, gotToken)
			months = append(months, month)
			return historyMonthFixture(month, 1, now.Day(), now), nil
		}
		historyNowOf = func() time.Time { return now }
		t.Cleanup(func() { historyQueryOf, historyNowOf = originalQuery, originalNow })

		text, isError := historyCall(t, server, `{"days":1}`)
		if isError {
			t.Fatalf("只读=%v 调用不该失败：%q", readOnly, text)
		}
		if len(tokens) != 1 || tokens[0] != token {
			t.Fatalf("查询层该拿到 %q：%v", token, tokens)
		}
		if len(readOnlySeen) != 1 || readOnlySeen[0] != readOnly {
			t.Fatalf("鉴权入口该按模式走：%v", readOnlySeen)
		}
		if strings.Join(months, ",") != "2026-05" {
			t.Fatalf("查询月份错误：%v", months)
		}
	}
}

// 缺卡、无需打卡与无效打卡不虚构时间或工时，结果不带节点标识。
func TestHistoryToolReportsMissingAndInvalidPunches(t *testing.T) {
	now := time.Date(2026, 3, 2, 10, 0, 0, 0, time.Local)
	server := historyServer(t, true)
	stubHistoryToken(t, "test-token", nil)
	originalQuery := historyQueryOf
	originalNow := historyNowOf
	historyQueryOf = func(_, _, month string) ([]any, error) {
		groups := historyMonthFixture(month, 1, now.Day(), now)
		rest := groups[0].(map[string]any)
		restNodes := rest["attShiftInfoList"].([]any)[0].(map[string]any)["times"].([]any)[0].(map[string]any)["censusNodes"].([]any)
		for _, node := range restNodes {
			node.(map[string]any)["isNeedclock"] = 0.0
		}
		day := groups[1].(map[string]any)
		nodes := day["attShiftInfoList"].([]any)[0].(map[string]any)["times"].([]any)[0].(map[string]any)["censusNodes"].([]any)
		first := nodes[0].(map[string]any)
		second := nodes[1].(map[string]any)
		first["clockTime"] = ""
		first["clockState"] = 3.0
		first["clockStateText"] = "缺卡"
		second["clockTime"] = "25:00"
		second["clockState"] = 10.0
		second["clockStateText"] = "异常"
		return groups, nil
	}
	historyNowOf = func() time.Time { return now }
	t.Cleanup(func() { historyQueryOf, historyNowOf = originalQuery, originalNow })

	text, isError := historyCall(t, server, `{"days":2}`)
	if isError {
		t.Fatalf("异常打卡仍该返回结果：%q", text)
	}
	report := decodeHistoryReport(t, text)
	if len(report.Items) != 2 {
		t.Fatalf("该返回两天：%+v", report)
	}
	rest := report.Items[0]
	if rest.CheckIn != "-" || rest.CheckOut != "-" || rest.WorkMinutes != nil {
		t.Fatalf("无需打卡不该虚构时间或工时：%+v", rest)
	}
	broken := report.Items[1]
	if broken.CheckIn != "-" || broken.CheckOut != "-" || broken.WorkMinutes != nil || broken.Status != "缺卡 / 异常" {
		t.Fatalf("缺卡与无效记录不该虚构数据：%+v", broken)
	}
	for _, sensitive := range []string{"node-1", "node-2", "\"id\""} {
		if strings.Contains(text, sensitive) {
			t.Fatalf("结果不该泄露节点标识 %q：%q", sensitive, text)
		}
	}
}
