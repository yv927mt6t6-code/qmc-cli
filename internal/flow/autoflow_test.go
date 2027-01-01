package flow

import (
	"context"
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
				now:       func() time.Time { return now },
				workday:   func(*config.Config) (bool, string) { return branch != "holiday", "示例" },
				warmup:    func(*config.Config, float64) (string, string) { warmed++; return "", "" },
				openStore: testRunStore(test),
				token: func(*config.Config, bool) (string, error) {
					if branch == "token" {
						return "", errors.New("未登录")
					}
					return "example", nil
				},
				client: func(*config.Config, string) CheckinClient { return client },
				notify: func(*config.Config, notify.Message) notify.Outcome { sent++; return notify.OutcomeSent },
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

type changingStateClient struct {
	fakeCheckinClient
	query func(int) (map[string]any, error)
}

func (client *changingStateClient) QueryClock(context.Context) (map[string]any, error) {
	client.queries++
	state, err := client.query(client.queries)
	return map[string]any{"result": state}, err
}

func TestAutoWaitAndRecheckUnderLock(t *testing.T) {
	for _, mode := range []string{"morning", "lost morning", "evening", "during wait", "during first query", "changed account", "query failure", "same evening", "unconfirmed"} {
		t.Run(mode, func(t *testing.T) {
			cfg := &config.Config{Phone: t.TempDir(), MorningSlotEndHour: 12, MorningDeadline: "08:30",
				MorningStart: "08:18", MorningEnd: "08:25", EveningStart: "18:18", EveningEnd: "18:25",
				WindowLead: 600, RandomStart: true}
			hour, slot := 8, 1
			noDelay := mode == "during first query"
			if mode == "evening" || mode == "during wait" || mode == "same evening" || mode == "unconfirmed" {
				hour, slot = 18, 2
			}
			now := time.Date(2026, 12, 21, hour, 15, 0, 0, time.UTC)
			waited := false
			client := &changingStateClient{}
			client.query = func(call int) (map[string]any, error) {
				if !waited && !noDelay {
					t.Fatal("不应在随机等待前查询")
				}
				if release, err := BeginCheckin(cfg, false); !errors.Is(err, ErrConcurrentCheckin) {
					if err == nil {
						release()
					}
					t.Fatal("查询前须持有凭据锁")
				}
				stamp := ""
				switch mode {
				case "lost morning":
					if call == 1 {
						stamp = "08:10:00"
					}
				case "same evening":
					stamp = "18:00"
				case "during wait":
					stamp = "18:17:00"
				case "during first query":
					now = now.Add(2 * time.Second)
					stamp = "18:15:01"
				case "unconfirmed":
					// 提交成功但复查失败：结果不明。auto 须按已提交收尾，绝不重试。
					if client.submits > 0 {
						return nil, errors.New("复查查询失败")
					}
				default:
					if call > 1 {
						stamp = now.Format(time.TimeOnly)
					}
				}
				state := reviewState(float64(slot), stamp, "")
				if call == 2 {
					if release, err := lockAttendance(cfg, state); !errors.Is(err, ErrConcurrentCheckin) {
						if err == nil {
							release()
						}
						t.Fatal("复查时须持有考勤身份锁")
					}
					switch mode {
					case "changed account":
						state["userInfo"] = map[string]any{"userId": "other"}
					case "query failure":
						return nil, errors.New("查询失败")
					}
				}
				return state, nil
			}
			services := autoServices{
				now: func() time.Time { return now },
				waitUntil: func(target time.Time) {
					release, err := BeginCheckin(cfg, false)
					if err != nil {
						t.Fatal("随机等待时不应挡住手动签到")
					}
					release()
					now, waited = target, true
				},
				openStore: testRunStore(t),
				workday:   func(*config.Config) (bool, string) { return true, "示例" },
				token:     func(*config.Config, bool) (string, error) { return "example", nil },
				client:    func(*config.Config, string) CheckinClient { return client },
				notify: func(*config.Config, notify.Message) notify.Outcome {
					release, err := BeginCheckin(cfg, false)
					if err != nil {
						t.Fatal("发送通知时不应占用凭据锁")
					}
					defer release()
					unlock, err := lockAttendance(cfg, nil)
					if err != nil {
						t.Fatal("发送通知时不应占用考勤身份锁")
					}
					unlock()
					return notify.OutcomeSent
				},
			}
			code := runAuto(cfg, AutoOptions{NoDelay: noDelay}, services)
			wantError := mode == "changed account" || mode == "query failure"
			if (code != 0) != wantError || client.queries < 2 || (client.submits == 1) != (mode == "same evening" || mode == "unconfirmed") {
				t.Fatalf("退出码 %d，查询 %d，提交 %d", code, client.queries, client.submits)
			}
		})
	}
}
