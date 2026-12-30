package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// historyReportOf 解析 qmc schedule history --json 的输出。
func historyReportOf(t *testing.T, output string) map[string]any {
	t.Helper()
	var report map[string]any
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatalf("不是合法 JSON：%v\n%s", err, output)
	}
	return report
}

// TestRunScheduleAutomationFlagTransport 从 run() 入口验证五个自动化子命令：
// 参数真的传到 schedule 包、输出与退出码符合预期，并且只动隔离目录里的 runs.data。
func TestRunScheduleAutomationFlagTransport(t *testing.T) {
	emptyEnv(t)
	t.Setenv("QMC_PHONE", "account-a")

	stdout, stderr := captureBoth(t, func() { run([]string{"schedule", "history", "--json"}) })
	report := historyReportOf(t, stdout)
	if stderr != "" || report["days"] != float64(7) || len(report["runs"].([]any)) != 0 {
		t.Fatalf("history --json 默认 7 天且为空：%s %q", stdout, stderr)
	}
	stdout, _ = captureBoth(t, func() { run([]string{"schedule", "history", "--days", "3", "--last", "--failed"}) })
	if !strings.Contains(stdout, "最近 3 天") || !strings.Contains(stdout, "没有符合条件") {
		t.Fatalf("--days/--last/--failed 没传到位：%s", stdout)
	}

	// 未安装定时任务：next 必须明说计划未知，退出码 1，不猜默认时刻。
	var code int
	stdout, _ = captureBoth(t, func() { code = run([]string{"schedule", "next", "--json"}) })
	if code != 1 || !strings.Contains(stdout, `"plan_known": false`) || strings.Contains(stdout, `"next": {`) {
		t.Fatalf("未安装时 next 应明确计划未知：%d %s", code, stdout)
	}

	stdout, _ = captureBoth(t, func() { code = run([]string{"schedule", "pause", "--today", "--reason", "示例理由"}) })
	if code != 0 || !strings.Contains(stdout, "示例理由") {
		t.Fatalf("pause --today --reason：%d %s", code, stdout)
	}
	stdout, _ = captureBoth(t, func() { code = run([]string{"schedule", "pause", "--tomorrow", "--shift", "上班"}) })
	if code != 0 || !strings.Contains(stdout, "（上班）") {
		t.Fatalf("pause --tomorrow --shift：%d %s", code, stdout)
	}
	stdout, _ = captureBoth(t, func() { code = run([]string{"schedule", "rules", "--json"}) })
	var rules struct {
		Rules []map[string]any `json:"rules"`
	}
	if code != 0 || json.Unmarshal([]byte(stdout), &rules) != nil || len(rules.Rules) != 2 {
		t.Fatalf("rules --json 应列出 2 条：%d %s", code, stdout)
	}

	stdout, _ = captureBoth(t, func() { code = run([]string{"schedule", "resume", "--tomorrow", "--shift", "上班"}) })
	if code != 0 || !strings.Contains(stdout, "已解除 1 条") {
		t.Fatalf("resume --tomorrow --shift 上班：%d %s", code, stdout)
	}

	// 非法参数：退出码 2，且不写库。
	for _, args := range [][]string{
		{"schedule", "pause", "--from", "2026-13-01"},
		{"schedule", "pause", "--today", "--tomorrow"},
		{"schedule", "pause", "--shift", "午休"},
		{"schedule", "history", "--days", "91"},
		{"schedule", "next", "--days", "32"},
		{"schedule", "status", "--json"},
	} {
		var bad int
		stdout, _ = captureBoth(t, func() { bad = run(args) })
		if bad != 2 || !strings.Contains(stdout, "用法") {
			t.Errorf("%v 应是参数错误：%d %s", args, bad, stdout)
		}
	}
	stdout, _ = captureBoth(t, func() { code = run([]string{"schedule", "rules", "--json"}) })
	if code != 0 || json.Unmarshal([]byte(stdout), &rules) != nil || len(rules.Rules) != 1 {
		t.Fatalf("非法参数不该改变规则：%d %s", code, stdout)
	}

	// 记录库落在隔离的 .env 旁，不是真实的 ~/.config/qmc。
	if _, err := os.Stat(filepath.Join(os.Getenv("QMC_PROJECT_DIR"), "runs.data")); err != nil {
		t.Fatalf("记录库应在隔离目录：%v", err)
	}
}

// 兼容入口 qmc auto 与 qmc att auto 都走同一条流程：演练会留下「跳过」的执行记录，
// 不提交、不通知；规则库对演练同样生效。
func TestRunAutoCompatEntryRecordsRun(t *testing.T) {
	emptyEnv(t)
	t.Setenv("QMC_PHONE", "account-a")
	var code int
	var stdout string
	if run([]string{"schedule", "pause", "--today"}) != 0 {
		t.Fatal("pause")
	}
	captureBoth(t, func() { code = run([]string{"auto", "--dry-run", "--no-delay"}) })
	// 全天暂停与星期、时区和截止时刻无关。
	if code != 0 {
		t.Fatalf("兼容入口演练退出码 %d", code)
	}
	runs := historyReportOf(t, stdoutOf(t, []string{"schedule", "history", "--last", "--json"}))["runs"].([]any)
	if len(runs) != 1 || runs[0].(map[string]any)["status"] != "skipped" || runs[0].(map[string]any)["version"] != "dev" {
		t.Fatalf("兼容入口应记下暂停的执行：%v", runs)
	}
	captureBoth(t, func() { code = run([]string{"schedule", "pause", "--today"}) })
	if code != 0 {
		t.Fatalf("pause：%d", code)
	}
	// 暂停后新入口的演练在第一步就跳过，记成「跳过 / 已暂停」。
	captureBoth(t, func() { code = run([]string{"att", "auto", "--dry-run", "--no-delay"}) })
	runs = historyReportOf(t, stdoutOf(t, []string{"schedule", "history", "--last", "--json"}))["runs"].([]any)
	last := runs[0].(map[string]any)
	if code != 0 || len(runs) != 1 || last["status"] != "skipped" || !strings.Contains(last["reason"].(string), "已暂停") ||
		last["version"] != "dev" || last["notify"] == "" {
		t.Fatalf("暂停中的演练应记为跳过：%s", stdout)
	}
	if strings.Contains(last["reason"].(string), "成功") {
		t.Fatalf("暂停不是成功：%s", stdout)
	}
}

// stdoutOf 跑一条命令并返回标准输出。
func stdoutOf(t *testing.T, args []string) string {
	t.Helper()
	stdout, stderr := captureBoth(t, func() { run(args) })
	if stderr != "" {
		t.Fatalf("%v 不该写标准错误：%q", args, stderr)
	}
	return stdout
}
