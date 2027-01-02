package main

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// 帮助只宣传唯一的完整流程入口 qmc att auto，手动签到只写 qmc att checkin；
// 兼容入口 qmc auto 与已搬走的老名字都不再出现。
func TestUsageListsCurrentEntrypoints(t *testing.T) {
	emptyEnv(t)
	text := runHelp(t)
	for _, want := range []string{"qmc att auto", "qmc att checkin --at"} {
		if !strings.Contains(text, want) {
			t.Errorf("帮助里应有 %q", want)
		}
	}
	for _, absent := range []string{
		"qmc auto", "qmc checkin", "qmc status", "qmc list", "qmc reapply", "qmc attendance",
		"qmc get", "qmc points", "qmc locations", "qmc query", "qmc check ",
	} {
		if strings.Contains(text, absent) {
			t.Errorf("帮助里不该再出现旧入口 %q", absent)
		}
	}
}

// 敲老名字只有提示：绝不能当成新命令跑业务，也不能当成未知命令。
func TestOldMovedCommandsOnlyPointToNewOnes(t *testing.T) {
	emptyEnv(t)
	forbidRequests(t)
	for old, target := range map[string]string{
		"checkin": "att checkin", "status": "att status", "list": "att list",
		"reapply": "att request", "attendance": "att",
	} {
		examples := []string{"", "--json", "--submit --date 2026-01", "--month 2026-11"}
		switch old {
		case "checkin":
			examples = append(examples, "--at 示例园区", "--dry-run")
		case "attendance":
			examples = append(examples, "--month 2026-01")
		}
		for _, example := range examples {
			args := append([]string{old}, strings.Fields(example)...)
			var code int
			out, diag := captureBoth(t, func() { code = run(args) })
			notice, hint, _ := strings.Cut(strings.TrimSpace(diag), "\n")
			announced, hasOld := strings.CutPrefix(notice, "qmc "+old+" 已经改成 qmc ")
			suggested, hasHint := strings.CutPrefix(hint, "请改用：qmc ")
			announced, noticeOnly := strings.CutSuffix(announced, " 了，老入口不再执行任何操作。")
			suggested, hintOnly := strings.CutSuffix(suggested, "（参数原样照抄）")
			if code != 2 || out != "" || !hasOld || !hasHint || !noticeOnly || !hintOnly || announced != target || suggested != target {
				t.Errorf("run(%v) 应只提示 qmc %s，退出码 %d，两处目标 %q/%q，输出 %q %q", args, target, code, announced, suggested, out, diag)
			}
		}
	}
}

// 老定时任务仍会裸调 auto。用临时库里的全天暂停规则止于第一步。
func TestBareAutoRespectsPause(t *testing.T) {
	emptyEnv(t)
	forbidRequests(t)
	t.Setenv("QMC_PHONE", "example-account")
	synctest.Test(t, func(t *testing.T) {
		var code int
		captureBoth(t, func() { code = run([]string{"schedule", "pause", "--today"}) })
		if code != 0 {
			t.Fatal("无法在临时库中暂停自动签到")
		}
		out, diag := captureBoth(t, func() { code = run([]string{"auto"}) })
		if code != 0 || !strings.Contains(out, "已暂停自动签到") || diag != "" {
			t.Errorf("裸 auto 应按暂停规则跳过，退出码 %d，输出 %q %q", code, out, diag)
		}
		// 暂停时正式执行和演练都跳过签到，记录中的通知结果可以区分两者。
		history := stdoutOf(t, []string{"schedule", "history", "--last", "--json"})
		var report struct {
			Runs []struct{ Status, Reason, Notify string }
		}
		if json.Unmarshal([]byte(history), &report) != nil || len(report.Runs) != 1 ||
			report.Runs[0].Status != "skipped" || !strings.Contains(report.Runs[0].Reason, "已暂停") ||
			report.Runs[0].Notify != "未发送（配置不可用）" {
			t.Error("裸 auto 应记录一次正式运行因暂停而跳过，通知未配置")
		}
	})
}

// 兼容入口必须还能跑：老定时任务调的是它，升级后不能因此漏签。
// 演练模式空配置下停在「未登录」，绝不提交任何记录。
func TestAutoCompatEntryStillRunsWithNewEntrypoint(t *testing.T) {
	emptyEnv(t)
	forbidRequests(t)
	synctest.Test(t, func(t *testing.T) {
		// 把虚拟时钟推进到本地周一下午，避开周末和上班卡截止时间。
		time.Sleep(time.Until(time.Date(2000, time.January, 3, 15, 0, 0, 0, time.Local)))
		for _, args := range [][]string{{"auto", "--dry-run", "--no-delay"}, {"att", "auto", "--dry-run", "--no-delay"}} {
			var code int
			out, diag := captureBoth(t, func() { code = run(args) })
			text := out + diag
			if code != 1 || !strings.Contains(text, "量子密信命令行工具") || !strings.Contains(text, "未登录") {
				t.Errorf("run(%v) 应在完整流程中停在未登录，退出码 %d，输出 %q", args, code, text)
			}
			if strings.Contains(text, "签到成功") || strings.Contains(text, "提交考勤") {
				t.Errorf("run(%v) 演练模式不该签到：%q", args, text)
			}
		}
	})
}
