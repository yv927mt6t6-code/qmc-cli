package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/cli"
	"qmc-attendance/internal/config"
)

// fakeAttQueryEntry 是入口测试用的假客户端。
type fakeAttQueryEntry struct {
	limits   api.ReapplyLimits
	items    []api.AttApplication
	reminder api.ReminderConfig
	err      error
	day      string
}

func (fake *fakeAttQueryEntry) FetchReapplyLimits(context.Context) (api.ReapplyLimits, error) {
	return fake.limits, fake.err
}

func (fake *fakeAttQueryEntry) FetchApplications(_ context.Context, day string) ([]api.AttApplication, error) {
	fake.day = day
	return fake.items, fake.err
}

func (fake *fakeAttQueryEntry) FetchReminderConfig(context.Context) (api.ReminderConfig, error) {
	return fake.reminder, fake.err
}

// stubAttQueryEntry 把登录态与客户端都换成假的。
func stubAttQueryEntry(t *testing.T, reader *fakeAttQueryEntry) {
	t.Helper()
	original := cli.AuthEnsureToken
	originalOpen := cli.OpenAttQuery
	t.Cleanup(func() { cli.AuthEnsureToken, cli.OpenAttQuery = original, originalOpen })
	cli.AuthEnsureToken = func(*config.Config, bool) (string, error) { return "", nil }
	cli.OpenAttQuery = func(*config.Config, bool) (cli.AttQueryReader, error) { return reader, nil }
}

// 三个入口都要真的走到各自的业务入口：路径、参数与脱敏输出。
func TestRunAttQueryCommands(t *testing.T) {
	emptyEnv(t)

	reader := &fakeAttQueryEntry{
		limits: api.ReapplyLimits{LimitTimes: 3, RecheckTimes: 1},
		items:  []api.AttApplication{{Text: "补卡申请 上班卡 审批中 138****1111"}},
		reminder: api.ReminderConfig{
			WorkReminderTime: "08:30", WorkReminderTimeDesc: "上班前 10 分钟",
		},
	}
	stubAttQueryEntry(t, reader)
	stdout, stderr := captureBoth(t, func() {
		if code := run([]string{"att", "reapply-limits"}); code != 0 {
			t.Fatalf("reapply-limits code = %d", code)
		}
	})
	if !strings.Contains(stdout, "limitTimes: 3") || !strings.Contains(stdout, "recheckTimes: 1") || stderr != "" {
		t.Fatalf("reapply-limits 输出错误：stdout=%q stderr=%q", stdout, stderr)
	}

	stdout, stderr = captureBoth(t, func() {
		if code := run([]string{"att", "applications", "--date", "2026-12-30", "--json"}); code != 0 {
			t.Fatalf("applications code = %d", code)
		}
	})
	if stderr != "" {
		t.Errorf("applications 不应输出到 stderr：%q", stderr)
	}
	if reader.day != "2026-12-30" {
		t.Errorf("--date 应透传到业务层，实际 %q", reader.day)
	}
	var parsed struct {
		Date  string               `json:"date"`
		Count int                  `json:"count"`
		Items []api.AttApplication `json:"items"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("applications JSON 解析失败：%v\n%s", err, stdout)
	}
	if parsed.Date != "2026-12-30" || parsed.Count != 1 || len(parsed.Items) != 1 || parsed.Items[0].Text == "" {
		t.Fatalf("applications JSON 不对：%+v", parsed)
	}
	if strings.Contains(stdout, "13800001111") || !strings.Contains(stdout, "138****1111") {
		t.Fatalf("applications JSON 没有统一脱敏：%s", stdout)
	}

	stdout, stderr = captureBoth(t, func() {
		if code := run([]string{"att", "reminder-config"}); code != 0 {
			t.Fatalf("reminder-config code = %d", code)
		}
	})
	if !strings.Contains(stdout, "打卡提醒配置") || !strings.Contains(stdout, "上班前 10 分钟（08:30）") || stderr != "" {
		t.Fatalf("reminder-config 输出错误：stdout=%q stderr=%q", stdout, stderr)
	}
}

// 参数错误要在鉴权之前挡住：不发请求、不碰登录态。
func TestRunAttQueryRejectsInvalidInputBeforeAuth(t *testing.T) {
	emptyEnv(t)
	ensureCalls := 0
	openCalls := 0
	originalEnsure, originalOpen := cli.AuthEnsureToken, cli.OpenAttQuery
	t.Cleanup(func() { cli.AuthEnsureToken, cli.OpenAttQuery = originalEnsure, originalOpen })
	cli.AuthEnsureToken = func(*config.Config, bool) (string, error) { ensureCalls++; return "stub-token", nil }
	cli.OpenAttQuery = func(*config.Config, bool) (cli.AttQueryReader, error) {
		openCalls++
		return nil, errors.New("不应打开")
	}
	for _, args := range [][]string{
		{"att", "reapply-limits", "多余的参数"},
		{"att", "reapply-limits", "--json", "--json=false"},
		{"att", "reapply-limits", "--json", "--json"},
		{"att", "applications"},
		{"att", "applications", "--date"},
		{"att", "applications", "--date", "2026-12-3"},
		{"att", "applications", "--date", "2026-12-30", "多余的参数"},
		{"att", "reminder-config", "--json="},
		{"att", "reminder-config", "--json", "--json"},
		{"att", "reminder-config", "--不存在的参数"},
	} {
		var code int
		stdout, stderr := captureBoth(t, func() { code = run(args) })
		if code != 2 || stdout != "" || stderr == "" {
			t.Errorf("%v 应在参数层拒绝（退出码 2）：stdout=%q stderr=%q", args, stdout, stderr)
		}
	}
	if ensureCalls != 0 || openCalls != 0 {
		t.Errorf("参数错误不应触发鉴权或打开客户端：ensure=%d open=%d", ensureCalls, openCalls)
	}
}

// 没登录时空配置下停在「未登录」，全程不联网。
func TestRunAttQueryWithoutTokenSaysNotLoggedIn(t *testing.T) {
	emptyEnv(t)
	for _, args := range [][]string{
		{"att", "reapply-limits"},
		{"att", "applications", "--date", "2026-12-30"},
		{"att", "reminder-config"},
	} {
		var code int
		stdout, stderr := captureBoth(t, func() { code = run(args) })
		if code != 1 || stdout != "" || !strings.Contains(stderr, "未登录") || !strings.Contains(stderr, "qmc login") {
			t.Errorf("%v 该提示未登录：stdout=%q stderr=%q", args, stdout, stderr)
		}
	}
}
