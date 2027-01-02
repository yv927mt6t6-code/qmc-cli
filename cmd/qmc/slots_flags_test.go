package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/analysis"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/cli"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
)

// 直接走 run，并把月历、鉴权和时钟换成本地桩。故意让状态文案与原始码不符。
func TestRunSlotCommands(t *testing.T) {
	emptyEnv(t)
	now := time.Date(2024, 3, 1, 0, 15, 0, 0, time.FixedZone("UTC+8", 8*3600))
	stubAnalysisFlags(t, now)
	verbose := log.VerboseEnabled
	t.Cleanup(func() { log.VerboseEnabled = verbose })
	var months []string
	cli.AuthEnsureToken = func(_ *config.Config, probe bool) (string, error) {
		if probe {
			t.Error("--no-probe 未生效")
		}
		log.Verbose("示例鉴权日志")
		return "fake-token", nil
	}
	cli.AttendanceHistoryOf = func(_ *api.AttendanceClient, month string) ([]any, error) {
		months = append(months, month)
		grid := analysisResponse(month, 29, now, 0)
		var nodes []any
		for _, state := range []int{-1, 0, 1, 2, 3, 4, 5, 6, 7, 8, 10, 11} {
			nodes = append(nodes, map[string]any{
				"id": fmt.Sprintf("private-node-%d", state), "clockState": state, "isNeedclock": 1,
				"clockStateText": "补卡审批中", "shiftType": "2", "shiftTypeText": "下班（张三）",
				"normalTime": "18:00", "clockTime": fmt.Sprintf("18:%02d", state+1),
				"address": "示例园区", "userName": "张三",
			})
		}
		grid[28].(map[string]any)["attShiftInfoList"] = []any{map[string]any{
			"times": []any{map[string]any{"censusNodes": nodes}},
		}}
		return grid, nil
	}
	for _, tc := range []struct {
		args   []string
		state  int
		status analysis.Status
	}{
		{[]string{"leave"}, 5, "请假"},
		{[]string{"corrected"}, 4, "补卡（正常）"},
		{[]string{"trip"}, 7, "出差"},
		{[]string{"outing"}, 6, "外出"},
		{[]string{"outing", "--field"}, 8, "外勤"},
	} {
		months = nil
		args := append([]string{"att"}, tc.args...)
		args = append(args, "--json", "--month", "2024-02", "--no-probe", "--verbose")
		var code int
		out, diag := captureBoth(t, func() { code = run(args) })
		if code != 0 || !slices.Equal(months, []string{"2024-02"}) || !strings.Contains(diag, "示例鉴权日志") {
			t.Fatalf("%v code=%d months=%v stderr=%q", args, code, months, diag)
		}
		var report analysis.SlotReport
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatalf("%v JSON 解析失败：%v\n%s", args, err, out)
		}
		want := analysis.ExportRecord{Date: "2024-02-29", Shift: "下班", Status: tc.status,
			NormalTime: "18:00", ActualTime: fmt.Sprintf("18:%02d", tc.state+1)}
		if report.Month != "2024-02" || report.Through != "2024-02-29" || report.ClockState != tc.state ||
			report.Status != tc.status || report.SlotCount != 1 || report.DateCount != 1 ||
			!slices.Equal(report.Items, []analysis.ExportRecord{want}) {
			t.Fatalf("%v 筛选错误：%s", args, out)
		}
		for _, forbidden := range []string{"private-node", "张三", "示例园区", "fake-token", "审批中"} {
			if strings.Contains(out+diag, forbidden) {
				t.Errorf("%v 输出了无关字段 %q", args, forbidden)
			}
		}
	}
	var code int
	out, diag := captureBoth(t, func() {
		code = run([]string{"att", "outing", "--field", "--month=2024-02", "--no-probe"})
	})
	if code != 0 || diag != "" || !strings.Contains(out, "2024-02-29  下班  外勤（正常时间 18:00，实际 18:09）") ||
		!strings.Contains(out, "共 1 个场次，涉及 1 个日期") || strings.Contains(out, "外出") || strings.Contains(out, "张三") {
		t.Fatalf("外勤文本错误 code=%d stdout=%q stderr=%q", code, out, diag)
	}
}

func TestRunSlotEmpty(t *testing.T) {
	emptyEnv(t)
	now := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)
	requested := stubAnalysisFlags(t, now)
	args := []string{"att", "outing", "--field", "--json"}
	var code int
	out, diag := captureBoth(t, func() { code = run(args) })
	var report analysis.SlotReport
	if code != 0 || diag != "" || !slices.Equal(*requested, []string{"2026-03"}) ||
		json.Unmarshal([]byte(out), &report) != nil || report.Through != "2026-03-05" || report.Status != "外勤" ||
		report.Items == nil || len(report.Items) != 0 || report.DateCount != 0 || report.SlotCount != 0 {
		t.Fatalf("当月空结果错误 code=%d stdout=%q stderr=%q", code, out, diag)
	}
}

// 文本与 JSON 都只把结果写到 stdout，日志、报错与登录指引统一走 stderr。
func TestRunSlotDiagnostics(t *testing.T) {
	emptyEnv(t)
	stubAnalysisFlags(t, time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC))
	for _, tc := range []struct {
		err  error
		want []string
	}{
		{nil, []string{"2026-03", "月历查询失败"}},
		{errors.New("private-failure"), []string{"身份验证失败"}},
		{auth.ErrNotLoggedIn, []string{"未登录", "qmc login"}},
		{fmt.Errorf("private-failure: %w", auth.ErrWrongPassword), []string{"账号或密码错误", "别连续重试", "锁账号"}},
	} {
		cli.AuthEnsureToken = func(*config.Config, bool) (string, error) {
			log.Info("示例鉴权日志")
			return "fake-token", tc.err
		}
		cli.AttendanceHistoryOf = func(*api.AttendanceClient, string) ([]any, error) {
			if tc.err != nil {
				t.Error("鉴权失败后仍然请求月历")
			}
			return nil, errors.New("private-failure")
		}
		for _, args := range [][]string{{"att", "outing", "--field"}, {"att", "outing", "--field", "--json"}} {
			var code int
			out, diag := captureBoth(t, func() { code = run(args) })
			// 未登录提示包含配置路径，macOS 的临时目录可能位于 /private/tmp。
			withoutPath := strings.ReplaceAll(diag, os.Getenv("QMC_ENV_FILE"), "")
			if code != 1 || out != "" || strings.Contains(withoutPath, "private") || !strings.Contains(diag, "示例鉴权日志") {
				t.Fatalf("%v code=%d stdout=%q stderr=%q", args, code, out, diag)
			}
			for _, want := range tc.want {
				if !strings.Contains(diag, want) {
					t.Errorf("%v 缺少提示 %q：%q", args, want, diag)
				}
			}
		}
	}
}

func TestRunSlotConfigErrorIsRedacted(t *testing.T) {
	emptyEnv(t)
	stubAnalysisFlags(t, time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC))
	cli.AuthEnsureToken = func(*config.Config, bool) (string, error) {
		t.Fatal("配置错误时不该鉴权")
		return "", nil
	}
	path := os.Getenv("QMC_ENV_FILE")
	if err := os.WriteFile(path, []byte("# example\nINVALID$=private-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"att", "leave"}, {"att", "leave", "--json"}} {
		var code int
		out, diag := captureBoth(t, func() { code = run(args) })
		if code != 1 || out != "" || !strings.Contains(diag, "加载配置失败") || !strings.Contains(diag, path) ||
			!strings.Contains(diag, "第 2 行") || !strings.Contains(diag, "非法字符 \"$\"") ||
			strings.Contains(diag, "INVALID") || strings.Contains(diag, "private-value") {
			t.Errorf("%v 配置错误应只显示位置和原因 code=%d stdout=%q stderr=%q", args, code, out, diag)
		}
	}
}

func TestSlotHelpAndBadArgsBeforeAuth(t *testing.T) {
	emptyEnv(t)
	stubAnalysisFlags(t, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	cli.AuthEnsureToken = func(*config.Config, bool) (string, error) {
		t.Error("帮助和参数错误不应鉴权")
		return "", errors.New("unexpected auth")
	}
	var code int
	attHelp := captureOutput(t, func() { code = run([]string{"att", "--help"}) })
	for _, sub := range []string{"leave", "corrected", "trip", "outing"} {
		out := captureOutput(t, func() { code = run([]string{"att", sub, "--help"}) })
		if code != 0 || !strings.Contains(attHelp, "qmc att "+sub) || !strings.Contains(out, "--month") ||
			!strings.Contains(out, "--json") || strings.Contains(out, "--field") != (sub == "outing") {
			t.Errorf("帮助错误 %s：%q", sub, out)
		}
	}
	for _, month := range []string{"2026-1", "2026-13", "2026-03-01", "private-value", "2026-02"} {
		for _, args := range [][]string{{"att", "trip", "--month", month}, {"att", "corrected", "--json", "--month=" + month}} {
			out, diag := captureBoth(t, func() { code = run(args) })
			future := month == "2026-02"
			if code != 2 || out != "" || strings.Contains(diag, month) ||
				strings.Contains(diag, "未来月份") != future || strings.Contains(diag, "YYYY-MM") == future {
				t.Errorf("%v 月份错误分类或脱敏不正确 code=%d stdout=%q stderr=%q", args, code, out, diag)
			}
		}
	}
	for _, input := range [][]string{
		{"corrected", "--month="}, {"trip", "--month", " "}, {"leave", "--month"},
		{"outing", "--month=2025-11", "--month", "2025-12"}, {"leave", "--json"},
		{"leave", "--field"}, {"corrected", "--submit"}, {"trip", "--days", "7"},
		{"outing", "extra"}, {"outing", "--field=invalid"},
	} {
		args := append([]string{"att", input[0], "--json"}, input[1:]...)
		out, diag := captureBoth(t, func() { code = run(args) })
		if code != 2 || out != "" || diag == "" || strings.Contains(diag, "private-value") {
			t.Errorf("%v code=%d stdout=%q stderr=%q", args, code, out, diag)
		}
	}
}
