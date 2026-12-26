package flow

import (
	"errors"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/notify"
	"testing"
	"time"
)

func TestAutoDryRunAllBranches(test *testing.T) {
	for _, branch := range []string{"holiday", "deadline", "token", "query", "duplicate", "place", "ready"} {
		test.Run(branch, func(test *testing.T) {
			cfg := &config.Config{Phone: test.TempDir(), MorningSlotEndHour: 12, MorningDeadline: "08:30"}
			now := time.Date(2026, 12, 21, 8, 20, 0, 0, time.UTC)
			if branch == "deadline" {
				now = now.Add(time.Hour)
			}
			client := &fakeCheckinClient{queryState: reviewState(1, "", "")}
			if branch == "duplicate" {
				client.queryState = reviewState(1, "08:12:00", "")
			}
			if branch == "query" {
				client.queryErr = errors.New("查询失败")
			}
			if branch == "place" {
				client.pickErr = errors.New("地点错误")
			}
			sent, warmed := 0, 0
			services := autoServices{
				now:     func() time.Time { return now },
				workday: func(*config.Config) (bool, string) { return branch != "holiday", "示例" },
				warmup:  func(*config.Config, float64) (string, string) { warmed++; return "", "" },
				token: func(*config.Config, bool) (string, error) {
					if branch == "token" {
						return "", errors.New("未登录")
					}
					return "example", nil
				},
				client: func(*config.Config, string) CheckinClient { return client },
				notify: func(*config.Config, notify.Message) bool { sent++; return true },
			}
			code := runAuto(cfg, AutoOptions{DryRun: true, NoDelay: true}, services)
			if sent != 0 || warmed != 0 || client.submits != 0 {
				test.Fatal("演练不得提交、保活或通知")
			}
			if (code == 1) != (branch == "token" || branch == "query" || branch == "place") {
				test.Fatal("分支返回码错误")
			}
			runAuto(cfg, AutoOptions{NoDelay: true}, services)
			if sent != 1 || (client.submits == 1) != (branch == "ready") || (warmed == 1) != (branch == "holiday") {
				test.Fatal("正常模式仍需按既有流程提交和通知")
			}
		})
	}
}
