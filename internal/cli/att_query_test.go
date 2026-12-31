package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
)

// fakeAttQuery 是三个只读查询的假实现。
type fakeAttQuery struct {
	limits   api.ReapplyLimits
	items    []api.AttApplication
	reminder api.ReminderConfig
	err      error
	day      string
}

func (fake *fakeAttQuery) FetchReapplyLimits(context.Context) (api.ReapplyLimits, error) {
	return fake.limits, fake.err
}

func (fake *fakeAttQuery) FetchApplications(_ context.Context, day string) ([]api.AttApplication, error) {
	fake.day = day
	return fake.items, fake.err
}

func (fake *fakeAttQuery) FetchReminderConfig(context.Context) (api.ReminderConfig, error) {
	return fake.reminder, fake.err
}

// stubAttQuery 把客户端换成假的，并记录打开次数（用来证明参数错误时一个请求都不发）。
func stubAttQuery(t *testing.T, reader AttQueryReader, openErr error) *int {
	t.Helper()
	previous := OpenAttQuery
	opened := 0
	OpenAttQuery = func(*config.Config, bool) (AttQueryReader, error) {
		opened++
		if openErr != nil {
			return nil, openErr
		}
		return reader, nil
	}
	t.Cleanup(func() { OpenAttQuery = previous })
	return &opened
}

// captureAttQuery 同时抓标准输出与标准错误。
func captureAttQuery(t *testing.T, fn func()) (string, string) {
	t.Helper()
	var stdout string
	stderr := captureStderr(t, func() { stdout = captureStdout(t, fn) })
	return stdout, stderr
}

// 补卡次数：文本与 JSON 都要对；无限制时不给剩余次数。
func TestRunAttQueryReapplyLimits(t *testing.T) {
	remaining := 2
	reader := &fakeAttQuery{limits: api.ReapplyLimits{
		LimitTimes: 3, RecheckTimes: 1, Remaining: &remaining,
	}}
	stubAttQuery(t, reader, nil)
	stdout, stderr := captureAttQuery(t, func() {
		if code := RunAttQuery(&config.Config{}, Options{}, "reapply-limits"); code != 0 {
			t.Fatalf("code = %d", code)
		}
	})
	for _, want := range []string{"补卡次数", "上限：3 次", "已用：1 次", "剩余：2 次", "本地"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("文本输出里该有 %q：%q", want, stdout)
		}
	}
	if stderr != "" {
		t.Errorf("成功时标准错误该是空的：%q", stderr)
	}

	stubAttQuery(t, &fakeAttQuery{limits: api.ReapplyLimits{
		LimitTimes: -1, RecheckTimes: 4, Unlimited: true,
	}}, nil)
	stdout, _ = captureAttQuery(t, func() {
		if code := RunAttQuery(&config.Config{}, Options{JSONOut: true}, "reapply-limits"); code != 0 {
			t.Fatalf("code = %d", code)
		}
	})
	var parsed struct {
		LimitTimes   int  `json:"limitTimes"`
		RecheckTimes int  `json:"recheckTimes"`
		Unlimited    bool `json:"unlimited"`
		Remaining    *int `json:"remaining"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("JSON 输出解析失败：%v\n%s", err, stdout)
	}
	if !parsed.Unlimited || parsed.LimitTimes != -1 || parsed.RecheckTimes != 4 || parsed.Remaining != nil {
		t.Errorf("无限制的 JSON 不对：%+v", parsed)
	}
}

// 当日申请：日期原样透传；空列表的 JSON 是 []，文本说清是「没有」。
func TestRunAttQueryApplications(t *testing.T) {
	reader := &fakeAttQuery{items: []api.AttApplication{{Text: "补卡申请 上班卡 审批中"}}}
	stubAttQuery(t, reader, nil)
	stdout, stderr := captureAttQuery(t, func() {
		if code := RunAttQuery(&config.Config{}, Options{Date: " 2026-12-30 "}, "applications"); code != 0 {
			t.Fatalf("code = %d", code)
		}
	})
	if reader.day != "2026-12-30" {
		t.Errorf("日期应去掉首尾空白后透传，实际 %q", reader.day)
	}
	if !strings.Contains(stdout, "2026-12-30 已提交的申请（1 条）") || !strings.Contains(stdout, "补卡申请 上班卡 审批中") {
		t.Errorf("文本输出不对：%q", stdout)
	}
	if stderr != "" {
		t.Errorf("成功时标准错误该是空的：%q", stderr)
	}

	stubAttQuery(t, &fakeAttQuery{items: []api.AttApplication{}}, nil)
	stdout, _ = captureAttQuery(t, func() {
		if code := RunAttQuery(&config.Config{}, Options{Date: "2026-12-30", JSONOut: true}, "applications"); code != 0 {
			t.Fatalf("code = %d", code)
		}
	})
	var parsed struct {
		Date  string               `json:"date"`
		Count int                  `json:"count"`
		Items []api.AttApplication `json:"items"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("JSON 输出解析失败：%v\n%s", err, stdout)
	}
	if parsed.Date != "2026-12-30" || parsed.Count != 0 || parsed.Items == nil || len(parsed.Items) != 0 {
		t.Errorf("空列表的 JSON 不对：%+v", parsed)
	}
	if !strings.Contains(stdout, `"items": []`) {
		t.Errorf("空列表该输出 []：%s", stdout)
	}

	stubAttQuery(t, &fakeAttQuery{items: []api.AttApplication{}}, nil)
	stdout, _ = captureAttQuery(t, func() {
		if code := RunAttQuery(&config.Config{}, Options{Date: "2026-12-30"}, "applications"); code != 0 {
			t.Fatalf("code = %d", code)
		}
	})
	if !strings.Contains(stdout, "当天没有已提交的申请") {
		t.Errorf("空列表的文本该说清是「没有」：%q", stdout)
	}
}

// 日期缺失或写坏：退出码 2，且一个客户端都不该打开（不发请求、不碰凭据）。
func TestRunAttQueryApplicationsRejectsBadDate(t *testing.T) {
	for _, day := range []string{"", "2026-1-5", "2026-02-30", "2026/01/15", "今天"} {
		opened := stubAttQuery(t, &fakeAttQuery{}, nil)
		stdout, stderr := captureAttQuery(t, func() {
			if code := RunAttQuery(&config.Config{}, Options{Date: day}, "applications"); code != 2 {
				t.Fatalf("%q: code 应为 2", day)
			}
		})
		if *opened != 0 {
			t.Errorf("%q：不该打开客户端，实际 %d 次", day, *opened)
		}
		if stdout != "" || !strings.Contains(stderr, "YYYY-MM-DD") {
			t.Errorf("%q：该只在标准错误里报参数错误：stdout=%q stderr=%q", day, stdout, stderr)
		}
	}
}

// 提醒配置：四个键照打，未核实的键原样列出。
func TestRunAttQueryReminderConfig(t *testing.T) {
	reminder := api.ReminderConfig{
		WorkReminderTime: "08:30", WorkReminderTimeDesc: "上班前 10 分钟",
		OffDutyReminderTimeDesc: "未设置",
		Extra:                   []api.AttField{{Key: "unknownKey", Value: "示例值"}},
	}
	stubAttQuery(t, &fakeAttQuery{reminder: reminder}, nil)
	stdout, _ := captureAttQuery(t, func() {
		if code := RunAttQuery(&config.Config{}, Options{}, "reminder-config"); code != 0 {
			t.Fatalf("code = %d", code)
		}
	})
	for _, want := range []string{"打卡提醒配置", "上班提醒：上班前 10 分钟（08:30）", "下班提醒：未设置", "unknownKey：示例值", "未核实"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("文本输出里该有 %q：%q", want, stdout)
		}
	}

	stubAttQuery(t, &fakeAttQuery{reminder: reminder}, nil)
	stdout, _ = captureAttQuery(t, func() {
		if code := RunAttQuery(&config.Config{}, Options{JSONOut: true}, "reminder-config"); code != 0 {
			t.Fatalf("code = %d", code)
		}
	})
	var parsed api.ReminderConfig
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("JSON 输出解析失败：%v\n%s", err, stdout)
	}
	if parsed.WorkReminderTime != "08:30" || len(parsed.Extra) != 1 || parsed.Extra[0].Key != "unknownKey" {
		t.Errorf("JSON 输出不对：%+v", parsed)
	}
}

// 文本与 JSON 走同一份脱敏结果：原始号码与编号在两个输出里都不该出现。
func TestRunAttQueryMasksIdenticallyInTextAndJSON(t *testing.T) {
	items, err := api.ParseApplications(map[string]any{"result": []any{
		"补卡申请 13800001111 1234567890123456789",
	}})
	if err != nil {
		t.Fatalf("ParseApplications: %v", err)
	}
	stubAttQuery(t, &fakeAttQuery{items: items}, nil)
	text, _ := captureAttQuery(t, func() {
		if code := RunAttQuery(&config.Config{}, Options{Date: "2026-12-30"}, "applications"); code != 0 {
			t.Fatalf("code = %d", code)
		}
	})
	stubAttQuery(t, &fakeAttQuery{items: items}, nil)
	encoded, _ := captureAttQuery(t, func() {
		if code := RunAttQuery(&config.Config{}, Options{Date: "2026-12-30", JSONOut: true}, "applications"); code != 0 {
			t.Fatalf("code = %d", code)
		}
	})
	for _, output := range []string{text, encoded} {
		for _, forbidden := range []string{"13800001111", "1234567890123456789"} {
			if strings.Contains(output, forbidden) {
				t.Errorf("输出泄露了 %s：%q", forbidden, output)
			}
		}
		if !strings.Contains(output, "138****1111") {
			t.Errorf("两个输出都该是同一份打码结果：%q", output)
		}
	}
}

// 没登录：退出码 1，提示去 qmc login。
func TestRunAttQueryNotLoggedIn(t *testing.T) {
	for _, action := range []string{"reapply-limits", "reminder-config"} {
		stubAttQuery(t, nil, auth.ErrNotLoggedIn)
		stdout, stderr := captureAttQuery(t, func() {
			if code := RunAttQuery(&config.Config{}, Options{}, action); code != 1 {
				t.Fatalf("%s: code 应为 1", action)
			}
		})
		if stdout != "" || !strings.Contains(stderr, "未登录") || !strings.Contains(stderr, "qmc login") {
			t.Errorf("%s：该提示未登录并给出登录命令：stdout=%q stderr=%q", action, stdout, stderr)
		}
	}
}

// 查询失败：退出码 1，标准输出为空，标准错误只有受控文案。
func TestRunAttQueryFailureIsControlled(t *testing.T) {
	for _, action := range []string{"reapply-limits", "applications", "reminder-config"} {
		stubAttQuery(t, &fakeAttQuery{err: api.ErrAttQueryResponse}, nil)
		stdout, stderr := captureAttQuery(t, func() {
			if code := RunAttQuery(&config.Config{}, Options{Date: "2026-12-30", JSONOut: true}, action); code != 1 {
				t.Fatalf("%s: code 应为 1", action)
			}
		})
		if stdout != "" {
			t.Errorf("%s：失败时标准输出该是空的：%q", action, stdout)
		}
		if !strings.Contains(stderr, "响应格式错误") || strings.Contains(stderr, "private-test-secret") {
			t.Errorf("%s：标准错误该是受控文案：%q", action, stderr)
		}
	}
}

// 未知动作不猜：直接报错。
func TestRunAttQueryRejectsUnknownAction(t *testing.T) {
	opened := stubAttQuery(t, &fakeAttQuery{}, nil)
	stdout, stderr := captureAttQuery(t, func() {
		if code := RunAttQuery(&config.Config{}, Options{}, "bogus"); code != 2 {
			t.Fatalf("code 应为 2")
		}
	})
	if *opened != 0 || stdout != "" || !strings.Contains(stderr, "未知的 qmc att 只读查询子命令") {
		t.Errorf("未知动作该直接报错：opened=%d stdout=%q stderr=%q", *opened, stdout, stderr)
	}
}

// 取消与超时各有各的说法，不都糊成一句「查询失败」。
func TestRunAttQueryCancellationMessages(t *testing.T) {
	for err, want := range map[error]string{
		context.Canceled:         "查询已取消",
		context.DeadlineExceeded: "查询超时",
	} {
		stubAttQuery(t, &fakeAttQuery{err: err}, nil)
		_, stderr := captureAttQuery(t, func() {
			if code := RunAttQuery(&config.Config{}, Options{}, "reapply-limits"); code != 1 {
				t.Fatalf("code 应为 1")
			}
		})
		if !strings.Contains(stderr, want) {
			t.Errorf("%v 该报 %q，实际 %q", err, want, stderr)
		}
	}
	if !errors.Is(context.Canceled, context.Canceled) {
		t.Fatal("errors.Is 不可用")
	}
}
