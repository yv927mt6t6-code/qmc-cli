package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"qmc-attendance/internal/log"
	"qmc-attendance/internal/notify"
	"strings"
	"testing"
	"time"
)

// captureStdout 抓一段标准输出；fn 执行完返回抓到的文本。
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("建管道失败: %v", err)
	}
	original := os.Stdout
	os.Stdout = writer
	fn()
	os.Stdout = original
	writer.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("读管道失败: %v", err)
	}
	reader.Close()
	return string(data)
}

// useStatusClock 固定 status 的时刻与工作日判定：
// 测试不联网，也不依赖跑测试那天是工作日还是休息日。
func useStatusClock(t *testing.T, now time.Time, isWorkday bool, dayType string) {
	t.Helper()
	originalNow, originalWorkday := statusNow, statusWorkday
	statusNow = func() time.Time { return now }
	statusWorkday = func(*config.Config, time.Time) (bool, string) { return isWorkday, dayType }
	t.Cleanup(func() { statusNow, statusWorkday = originalNow, originalWorkday })
}

func TestPrintCheckinRecordsProfileAndSummary(t *testing.T) {
	useStatusClock(t, time.Date(2026, 12, 21, 8, 20, 0, 0, time.UTC), true, "工作日")
	state := map[string]any{
		"userInfo": map[string]any{
			"realname": "张三", "departName": "接口技术部", "companyId": "org-0001",
		},
		"attCensusNodes": []any{
			map[string]any{"shiftType": float64(1), "shiftTypeText": "上班", "clockTime": "08:20:00"},
			map[string]any{"shiftType": float64(2), "shiftTypeText": "下班"},
		},
	}
	cfg := &config.Config{OrgID: "org-0001", OrgName: "示例科技", OwnContactID: "contact-self"}
	output := captureStdout(t, func() {
		printCheckinRecords(state, cfg, func(string) (contacts.Membership, bool) {
			return contacts.Membership{DepartmentID: "d-tech", DepartmentName: "技术部"}, true
		}, false)
	})
	for _, want := range []string{
		"用户 张三（单位：示例科技<org-0001>，部门：接口技术部<d-tech>）",
		"今日还需要签到（下班未签）。",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("文本输出应包含 %q：%q", want, output)
		}
	}
	if strings.Contains(output, "组织 id") {
		t.Errorf("att status 不应再展示组织 id：%q", output)
	}
}

func TestPrintCheckinRecordsJSON(t *testing.T) {
	useStatusClock(t, time.Date(2026, 12, 21, 8, 20, 0, 0, time.UTC), true, "工作日")
	state := map[string]any{
		"userInfo": map[string]any{"realname": "张三", "companyId": "org-0001"},
		"attCensusNodes": []any{
			map[string]any{"shiftType": float64(1), "shiftTypeText": "上班", "clockTime": "08:20:00"},
			map[string]any{"shiftType": float64(2), "shiftTypeText": "下班"},
		},
	}
	cfg := &config.Config{OrgID: "org-0001", OrgName: "示例科技", OwnContactID: "contact-self"}
	var payload map[string]any
	output := captureStdout(t, func() {
		printCheckinRecords(state, cfg, nil, true)
	})
	if err := json.Unmarshal([]byte(output), &payload); err != nil {
		t.Fatalf("状态 JSON 不合法: %v：%s", err, output)
	}
	profile := payload["profile"].(map[string]any)
	for _, key := range []string{"name", "phone", "depart", "group", "company", "orgId", "company_id", "depart_id"} {
		if _, ok := profile[key]; !ok {
			t.Errorf("profile 应保留并补齐键 %s：%v", key, profile)
		}
	}
	if profile["company"] != "示例科技" || profile["company_id"] != "org-0001" {
		t.Fatalf("profile 组织字段不对: %v", profile)
	}
	summary := payload["today_summary"].(map[string]any)
	if summary["need_checkin"] != true || summary["text"] != "今日还需要签到（下班未签）。" {
		t.Fatalf("today_summary 不对: %v", summary)
	}
}

// 没有 token 时必须提示「未登录」，并把用户引到 qmc login。
func TestNotLoggedInTellsUserToLogin(t *testing.T) {
	output := captureStdout(t, func() {
		printNotLoggedIn(&config.Config{}, "配置里还没有考勤 token。")
	})
	if !strings.Contains(output, "未登录") {
		t.Errorf("输出里应有「未登录」：%q", output)
	}
	if !strings.Contains(output, "qmc login") {
		t.Errorf("输出里应提示用 qmc login：%q", output)
	}
}

// 取状态失败时，只有「未登录」才换成登录指引，其他错误照原样打印。
func TestPrintFetchFailureBranchesOnNotLoggedIn(t *testing.T) {
	notLoggedIn := captureStdout(t, func() {
		printFetchFailure(&config.Config{}, fmt.Errorf("换 token 失败: %w", auth.ErrNotLoggedIn))
	})
	if !strings.Contains(notLoggedIn, "未登录") || !strings.Contains(notLoggedIn, "qmc login") {
		t.Errorf("未登录错误应给出登录指引：%q", notLoggedIn)
	}

	plain := captureStdout(t, func() {
		printFetchFailure(&config.Config{}, errors.New("网络不通"))
	})
	if !strings.Contains(plain, "网络不通") {
		t.Errorf("普通错误应原样打印：%q", plain)
	}
	if strings.Contains(plain, "未登录") {
		t.Errorf("普通错误不该被当成未登录：%q", plain)
	}
}

// doctor 在没有 token 时按「未登录」处理；有 token 时才说 token 的问题。
func TestPrintCredentialProblem(t *testing.T) {
	noToken := captureStdout(t, func() {
		printCredentialProblem(&config.Config{}, "没有配置考勤 token")
	})
	if !strings.Contains(noToken, "未登录") {
		t.Errorf("没有 token 时应提示未登录：%q", noToken)
	}

	withToken := captureStdout(t, func() {
		printCredentialProblem(&config.Config{Token: "abc"}, "token 已过期")
	})
	if !strings.Contains(withToken, "token 已过期") {
		t.Errorf("有 token 时应说明 token 的问题：%q", withToken)
	}
	if strings.Contains(withToken, "未登录") {
		t.Errorf("有 token 时不该提示未登录：%q", withToken)
	}
}

// qmc doctor 在没有 token 时退出码为 1，并打印未登录指引。
func TestRunActionDoctorWithoutToken(t *testing.T) {
	code := 0
	output := captureStdout(t, func() {
		code = RunAction(&config.Config{}, "doctor", Options{})
	})
	if code != 1 {
		t.Errorf("没有 token 时 doctor 应返回 1，实际 %d", code)
	}
	if !strings.Contains(output, "未登录") || !strings.Contains(output, "qmc login") {
		t.Errorf("doctor 的输出应提示未登录并给出 qmc login：%q", output)
	}
}

// 签到记录要一行一条地打出来，缺字段也不能崩。
func TestPrintCheckinRecords(t *testing.T) {
	useStatusClock(t, time.Date(2026, 12, 21, 8, 20, 0, 0, time.UTC), true, "工作日")
	state := map[string]any{
		"userInfo": map[string]any{"realname": "张三", "departName": "技术部"},
		"attCensusNodes": []any{
			map[string]any{
				"shiftType": float64(1), "shiftTypeText": "上班",
				"clockTime": "08:20:00", "normalTime": "08:30:00",
				"clockStateText": "正常", "clockAddress": "某地",
			},
		},
	}
	output := captureStdout(t, func() {
		printCheckinRecords(state, &config.Config{}, nil, false)
	})
	for _, want := range []string{"张三", "上班", "08:20:00", "正常", "某地"} {
		if !strings.Contains(output, want) {
			t.Errorf("记录里该有 %q：%q", want, output)
		}
	}

	// 一天没签到时要说明白，别打一个空列表。
	empty := captureStdout(t, func() {
		printCheckinRecords(map[string]any{"userInfo": map[string]any{"realname": "李四"}}, &config.Config{}, nil, false)
	})
	if !strings.Contains(empty, "还没有签到记录") {
		t.Errorf("没有记录时该说明白：%q", empty)
	}
}

// 法定节假日当天：服务端没有未签场次时说不需要签到，
// 仍有未签场次（公司节假日排班）时如实说明，不劝用户不签。
func TestPrintCheckinRecordsOnHoliday(t *testing.T) {
	useStatusClock(t, time.Date(2027, 1, 1, 8, 20, 0, 0, time.UTC), false, "节假日（示例节日）")
	pending := map[string]any{
		"userInfo": map[string]any{"realname": "张三", "departName": "技术部", "companyId": "org-0001"},
		"attCensusNodes": []any{
			map[string]any{"shiftType": float64(1), "shiftTypeText": "上班", "normalTime": "08:30:00"},
			map[string]any{"shiftType": float64(2), "shiftTypeText": "下班", "normalTime": "17:30:00"},
		},
	}
	clocked := map[string]any{
		"userInfo": map[string]any{"realname": "张三", "departName": "技术部", "companyId": "org-0001"},
		"attCensusNodes": []any{
			map[string]any{"shiftType": float64(1), "shiftTypeText": "上班", "clockTime": "08:20:00", "normalTime": "08:30:00"},
			map[string]any{"shiftType": float64(2), "shiftTypeText": "下班", "clockTime": "18:05:00", "normalTime": "17:30:00"},
		},
	}
	cfg := &config.Config{OrgID: "org-0001", OrgName: "示例科技"}

	// 服务端仍有未签场次：如实说明，不能劝用户不签。
	output := captureStdout(t, func() { printCheckinRecords(pending, cfg, nil, false) })
	if !strings.Contains(output, "今日为节假日（示例节日），考勤组仍有未签场次（上班、下班），如需签到请自行确认。") {
		t.Errorf("节假日有未签场次时应如实说明：%q", output)
	}
	if strings.Contains(output, "不需要签到") {
		t.Errorf("有未签场次时不该说不需要签到：%q", output)
	}

	// 服务端没有未签场次：可以说不需要签到。
	done := captureStdout(t, func() { printCheckinRecords(clocked, cfg, nil, false) })
	if !strings.Contains(done, "今日为节假日（示例节日），不需要签到。") {
		t.Errorf("节假日没有未签场次时应说明不需要签到：%q", done)
	}
	if strings.Contains(done, "还需要签到") {
		t.Errorf("节假日不该再提示还需要签到：%q", done)
	}

	// 一条记录都没有时要说「今日暂无打卡记录」，不能说「已全部完成」。
	empty := captureStdout(t, func() {
		printCheckinRecords(map[string]any{"userInfo": map[string]any{"realname": "张三"}}, cfg, nil, false)
	})
	if !strings.Contains(empty, "今日暂无打卡记录。") {
		t.Errorf("节假日没有记录时应给中性摘要：%q", empty)
	}
	if strings.Contains(empty, "不需要签到") {
		t.Errorf("零记录时不该断言不需要签到：%q", empty)
	}
	if strings.Contains(empty, "已全部完成") {
		t.Errorf("没有记录时不该说已全部完成：%q", empty)
	}

	var payload map[string]any
	jsonOutput := captureStdout(t, func() { printCheckinRecords(pending, cfg, nil, true) })
	if err := json.Unmarshal([]byte(jsonOutput), &payload); err != nil {
		t.Fatalf("状态 JSON 不合法: %v：%s", err, jsonOutput)
	}
	summary := payload["today_summary"].(map[string]any)
	if summary["need_checkin"] != true || !strings.Contains(summary["text"].(string), "仍有未签场次") {
		t.Fatalf("节假日的 today_summary 不对: %v", summary)
	}
}

// 工作日但服务端零记录时：只说今天暂无打卡记录，不能出现「已全部完成」。
func TestPrintCheckinRecordsWithoutRecords(t *testing.T) {
	useStatusClock(t, time.Date(2026, 12, 21, 8, 20, 0, 0, time.UTC), true, "工作日")
	cfg := &config.Config{OrgID: "org-0001", OrgName: "示例科技"}
	output := captureStdout(t, func() {
		printCheckinRecords(map[string]any{"userInfo": map[string]any{"realname": "张三"}}, cfg, nil, false)
	})
	if strings.Contains(output, "已全部完成") {
		t.Errorf("零记录时不该说已全部完成：%q", output)
	}
	if !strings.Contains(output, "今日暂无打卡记录。") {
		t.Errorf("零记录时应说明暂无打卡记录：%q", output)
	}

	var payload map[string]any
	jsonOutput := captureStdout(t, func() {
		printCheckinRecords(map[string]any{"userInfo": map[string]any{"realname": "张三"}}, cfg, nil, true)
	})
	if err := json.Unmarshal([]byte(jsonOutput), &payload); err != nil {
		t.Fatalf("状态 JSON 不合法: %v：%s", err, jsonOutput)
	}
	summary := payload["today_summary"].(map[string]any)
	if summary["need_checkin"] != false || summary["text"] != "今日暂无打卡记录。" {
		t.Fatalf("零记录的 today_summary 不对: %v", summary)
	}
}

// status 的 JSON 分支临时把日志改到标准错误，结束后要恢复调用者原来的目标。
func TestPrintCheckinRecordsRestoresLogTarget(t *testing.T) {
	buffer := &bytes.Buffer{}
	previous := log.Current()
	log.SetOutput(buffer)
	t.Cleanup(func() { log.SetOutput(previous) })

	printCheckinRecords(map[string]any{"userInfo": map[string]any{"realname": "张三"}}, &config.Config{}, nil, true)
	if log.Current() != buffer {
		t.Fatal("JSON 分支结束后该恢复调用者的日志目标")
	}
	log.Info("恢复之后这一行")
	if !strings.Contains(buffer.String(), "恢复之后这一行") {
		t.Fatalf("日志该回到调用者的目标：%q", buffer.String())
	}
}

func TestNotifyPreviewUsesInjectedClock(t *testing.T) {
	cfg := &config.Config{MorningSlotEndHour: 12, MorningDeadline: "08:30", MorningStart: "08:17", MorningEnd: "08:23", EveningStart: "18:15", EveningEnd: "18:35"}
	now := time.Date(2026, 12, 21, 8, 20, 0, 0, time.UTC)
	for _, tc := range []struct {
		at                time.Time
		slot, day, window string
	}{
		{now, "需要打上班卡", "工作日", "上班卡窗口 08:17 - 08:23"},
		{now.AddDate(0, 0, -2).Add(10 * time.Hour), "需要打下班卡", "周末", "下班卡窗口 18:15 - 18:35"},
	} {
		message := notify.RenderPlain(notifyPreview(cfg, "", nil, tc.at))
		if !strings.Contains(message, tc.slot) || !strings.Contains(message, tc.day) || !strings.Contains(message, tc.window) {
			t.Fatalf("场次与日期应使用注入时刻，实际 %q", message)
		}
	}
}
