package flow

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/notify"
	"qmc-attendance/internal/runstore"
)

// testRunStore 给 runAuto 一个临时目录里的记录库，用例不碰真实的 ~/.config/qmc。
func testRunStore(t *testing.T) func(*config.Config) (*runstore.Store, error) {
	t.Helper()
	return func(*config.Config) (*runstore.Store, error) {
		return runstore.Open(filepath.Join(t.TempDir(), ".env"))
	}
}

// pauseEnv 收集一次 runAuto 的通知与提交次数，记录库在临时目录里。
// 全部是虚构数据：账号、时间、理由都不是真实的。
type pauseEnv struct {
	now      time.Time
	rule     *runstore.PauseRule
	storeErr error
	onWait   func(*runstore.Store)
	sent     []notify.Message
	client   *changingStateClient
	store    *runstore.Store
	path     string
}

func (env *pauseEnv) config() *config.Config {
	return &config.Config{Phone: "13800000000", MorningSlotEndHour: 12, MorningDeadline: "08:30"}
}

func (env *pauseEnv) openStore(t *testing.T) func(*config.Config) (*runstore.Store, error) {
	return func(cfg *config.Config) (*runstore.Store, error) {
		if env.storeErr != nil {
			return nil, env.storeErr
		}
		if env.store == nil {
			env.path = filepath.Join(t.TempDir(), ".env")
			store, err := runstore.Open(env.path)
			if err != nil {
				return nil, err
			}
			env.store = store
		}
		return env.store, nil
	}
}

func (env *pauseEnv) services(t *testing.T) autoServices {
	t.Helper()
	if env.client == nil {
		env.client = &changingStateClient{}
		// 提交前的查询都还没打卡；提交后的复查能读到刚打的记录。
		env.client.query = func(call int) (map[string]any, error) {
			if env.client.submits > 0 {
				return reviewState(1, env.now.Format(time.TimeOnly), ""), nil
			}
			return reviewState(1, "", ""), nil
		}
	}
	return autoServices{
		now:       func() time.Time { return env.now },
		waitUntil: func(time.Time) {}, retrySleep: func(time.Duration) {},
		workday: func(*config.Config) (bool, string) { return true, "工作日（示例）" },
		warmup:  func(*config.Config, float64) (string, string) { return "", "" },
		token:   func(*config.Config, bool) (string, error) { return "example", nil },
		client:  func(*config.Config, string) CheckinClient { return env.client },
		notify: func(_ *config.Config, message notify.Message) notify.Outcome {
			env.sent = append(env.sent, message)
			return notify.OutcomeSent
		},
		openStore: env.openStore(t),
	}
}

func (env *pauseEnv) runs(t *testing.T) []runstore.Run {
	t.Helper()
	// 流程结束后它自己的连接已经关了；另开一条连接读，顺便验证记录跨进程可见。
	store, err := runstore.Open(env.path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	runs, err := store.ListRuns(env.config().AccountKey(), runstore.RunFilter{Since: env.now.Add(-time.Hour)}, env.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

// 暂停时在等待前就跳过：不提交，通知是「跳过」而不是成功；演练不发通知。
func TestAutoSkipsWhenPausedBeforeStart(t *testing.T) {
	for _, dry := range []bool{false, true} {
		env := &pauseEnv{now: time.Date(2026, 12, 30, 19, 21, 0, 0, time.UTC),
			rule: &runstore.PauseRule{From: "2026-12-30", To: "2026-12-30", Reason: "示例理由"}}
		services := env.services(t)
		services.openStore = func(cfg *config.Config) (*runstore.Store, error) {
			store, err := env.openStore(t)(cfg)
			if err == nil && env.rule != nil {
				if _, _, err := store.AddPause(cfg.AccountKey(), *env.rule, env.now.Format(time.DateOnly)); err != nil {
					t.Fatal(err)
				}
			}
			return store, err
		}
		options := AutoOptions{NoDelay: true, Version: "v1.9.0-example"}
		if dry {
			options.DryRun = true
		}
		code := runAuto(env.config(), options, services)
		if code != 0 || env.client.submits != 0 {
			t.Fatalf("dry=%v 暂停时不应提交：code %d submits %d", dry, code, env.client.submits)
		}
		if dry {
			if len(env.sent) != 0 {
				t.Fatal("演练不发通知")
			}
			continue
		}
		if len(env.sent) != 1 || env.sent[0].Title != "⏸️ 量子密信签到跳过" || !strings.Contains(notify.RenderPlain(env.sent[0]), "示例理由") {
			t.Fatalf("应发一条带理由的暂停跳过通知，不是成功通知：%+v", env.sent)
		}
		runs := env.runs(t)
		if len(runs) != 1 || runs[0].Outcome != runstore.StatusSkipped || runs[0].Slot != runstore.ShiftOffDuty ||
			runs[0].Version != "v1.9.0-example" || runs[0].Notify != "已发送" || !strings.Contains(runs[0].Reason, "已暂停") {
			t.Fatalf("跳过应记成暂停：%+v", runs)
		}
	}
}

// 等待期间新增的暂停，在实际提交前复查到，同样跳过。
func TestAutoRechecksPauseAfterWait(t *testing.T) {
	now := time.Date(2026, 12, 30, 8, 15, 0, 0, time.UTC)
	env := &pauseEnv{now: now, rule: &runstore.PauseRule{From: "2026-12-30", To: "2026-12-30", Shift: runstore.ShiftOnDuty}}
	cfg := &config.Config{Phone: "13800000000", MorningSlotEndHour: 12, MorningDeadline: "08:30",
		MorningStart: "08:18", MorningEnd: "08:25", WindowLead: 600, RandomStart: true}
	services := env.services(t)
	services.token = func(*config.Config, bool) (string, error) {
		t.Fatal("等待后暂停应拦在登录前")
		return "", nil
	}
	waited := false
	// 等待时新增暂停规则：相当于另一个进程执行了 qmc schedule pause。
	services.waitUntil = func(target time.Time) {
		waited = true
		env.now = target
		if _, _, err := env.store.AddPause(cfg.AccountKey(), *env.rule, env.now.Format(time.DateOnly)); err != nil {
			t.Fatal(err)
		}
	}
	code := runAuto(cfg, AutoOptions{Version: "v1.9.0-example"}, services)
	if !waited || code != 0 || env.client.submits != 0 {
		t.Fatalf("等待后新增暂停仍应跳过：waited %v code %d submits %d", waited, code, env.client.submits)
	}
	if len(env.sent) != 1 || !strings.Contains(notify.RenderPlain(env.sent[0]), "已暂停自动签到") {
		t.Fatalf("跳过通知的说明错了：%+v", env.sent)
	}
	runs := env.runs(t)
	if len(runs) != 1 || runs[0].Outcome != runstore.StatusSkipped || runs[0].WaitSeconds <= 0 || runs[0].PlannedAt.IsZero() {
		t.Fatalf("等待与跳过都该记下：%+v", runs)
	}
}

// 只暂停下班时上班场次照常提交；别的账号的暂停规则对本账号无效。
func TestAutoPauseIsShiftSpecificAndAccountScoped(t *testing.T) {
	now := time.Date(2026, 12, 30, 8, 20, 0, 0, time.UTC)
	env := &pauseEnv{now: now, rule: &runstore.PauseRule{From: "2026-12-30", To: "2026-12-30", Shift: runstore.ShiftOffDuty}}
	services := env.services(t)
	services.openStore = func(cfg *config.Config) (*runstore.Store, error) {
		store, err := env.openStore(t)(cfg)
		if err == nil {
			if _, _, err := store.AddPause(cfg.AccountKey(), *env.rule, env.now.Format(time.DateOnly)); err != nil {
				t.Fatal(err)
			}
			if _, _, err := store.AddPause("other-account", runstore.PauseRule{From: "2026-12-30", To: "2026-12-31"}, env.now.Format(time.DateOnly)); err != nil {
				t.Fatal(err)
			}
		}
		return store, err
	}
	code := runAuto(env.config(), AutoOptions{NoDelay: true}, services)
	if code != 0 || env.client.submits != 1 || len(env.sent) != 1 || !strings.Contains(env.sent[0].Title, "成功") {
		t.Fatalf("只暂停下班、或别的账号暂停，都不该影响本次上班签到：code %d submits %d sent %+v", code, env.client.submits, env.sent)
	}
}

// 规则读不出来时不能静默提交：停下并通知；演练本来就不提交，照常继续。
func TestAutoFailsClosedWhenStoreUnavailable(t *testing.T) {
	for _, dry := range []bool{false, true} {
		env := &pauseEnv{now: time.Date(2026, 12, 30, 8, 20, 0, 0, time.UTC), storeErr: errors.New("示例：记录库损坏")}
		code := runAuto(env.config(), AutoOptions{DryRun: dry, NoDelay: true}, env.services(t))
		if env.client.submits != 0 {
			t.Fatalf("dry=%v 记录库不可用时不得提交", dry)
		}
		if dry {
			if code != 0 || len(env.sent) != 0 {
				t.Fatalf("演练应继续且不通知：code %d sent %d", code, len(env.sent))
			}
			continue
		}
		if code != 1 || len(env.sent) != 1 || !strings.Contains(notify.RenderPlain(env.sent[0]), "本次未提交") {
			t.Fatalf("记录库打不开必须停下：code %d sent %+v", code, env.sent)
		}
	}
}

// 成功、未确认与失败的结果连同提交 / 复查情况一起写进执行记录。
func TestAutoRecordsOutcomes(t *testing.T) {
	for _, mode := range []string{"success", "unconfirmed", "failed"} {
		now := time.Date(2026, 12, 30, 8, 20, 0, 0, time.UTC)
		env := &pauseEnv{now: now}
		switch mode {
		case "unconfirmed":
			// 提交成功但复查认不出：按已提交收尾，绝不重试。
			env.client = &changingStateClient{}
			env.client.query = func(int) (map[string]any, error) {
				if env.client.submits > 0 {
					return nil, errors.New("复查查询失败")
				}
				return reviewState(1, "", ""), nil
			}
		case "failed":
			env.client = &changingStateClient{fakeCheckinClient: fakeCheckinClient{submitErr: &api.SubmitRejected{Message: "示例提交失败 13800000001 示例园区"}}}
			env.client.query = func(int) (map[string]any, error) {
				return reviewState(1, "", ""), nil
			}
		}
		code := runAuto(env.config(), AutoOptions{NoDelay: true, Version: "v1.9.0-example"}, env.services(t))
		runs := env.runs(t)
		if len(runs) != 1 {
			t.Fatalf("%s: 应记下一条执行记录：%+v", mode, runs)
		}
		run := runs[0]
		raw, readErr := os.ReadFile(filepath.Join(filepath.Dir(env.path), "runs.data"))
		if readErr != nil || bytes.Contains(raw, []byte("13800000001")) || bytes.Contains(raw, []byte("示例园区")) || run.Detail != "" {
			t.Fatalf("持久化了原始考勤信息或读取失败 %v", readErr)
		}
		wantStatus, wantCode, wantSubmit, wantReview := runstore.StatusSuccess, 0, "已提交", ""
		if mode == "success" {
			wantReview = "复查已确认"
		}
		switch mode {
		case "unconfirmed":
			wantStatus, wantReview = runstore.StatusUnconfirmed, "复查未确认"
		case "failed":
			wantStatus, wantCode, wantSubmit = runstore.StatusFailed, 1, "提交失败"
		}
		if run.Status(now, nil) != wantStatus || run.Submit != wantSubmit || run.Review != wantReview || code != wantCode {
			t.Fatalf("%s: 记录为 %+v（code %d）", mode, run, code)
		}
		if run.Version != "v1.9.0-example" || run.PID == 0 || run.Slot != runstore.ShiftOnDuty || run.Notify != "已发送" {
			t.Fatalf("%s: 版本、进程、场次或通知没记下：%+v", mode, run)
		}
	}
}

// 暂停规则只管自动签到：手动签到（flow.Checkin）不看规则库，照常可用。
func TestManualCheckinIgnoresPauseRules(t *testing.T) {
	now := time.Date(2026, 12, 30, 8, 20, 0, 0, time.UTC)
	env := &pauseEnv{now: now}
	store, err := env.openStore(t)(env.config())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.AddPause(env.config().AccountKey(), runstore.PauseRule{From: "2026-12-30", To: "2026-12-30"}, "2026-12-30"); err != nil {
		t.Fatal(err)
	}
	state := reviewState(1, "", "")
	state["userInfo"] = map[string]any{"groupPlaceList": []any{map[string]any{"placeName": "示例园区", "lng": "121.4", "lat": "30.9"}}}
	client := &fakeCheckinClient{queryState: state}
	options := CheckinOptions{Now: now, Client: client, SendResult: func(*config.Config, notify.Message) notify.Outcome { return notify.OutcomeSent }}
	result, err := Checkin(context.Background(), env.config(), "", state, options)
	if err != nil || client.submits != 1 {
		t.Fatalf("手动签到不应受暂停规则影响：%v %v", result, err)
	}
}

type rejectingClient struct {
	*changingStateClient
	onPost func()
}

func (c *rejectingClient) SubmitClock(context.Context, float64, float64, string, string, string) (map[string]any, error) {
	c.submits++
	c.onPost()
	return nil, &api.SubmitRejected{Message: "示例拒绝"}
}

func TestAutoChecksPauseBeforeRetry(t *testing.T) {
	for _, broken := range []bool{false, true} {
		env := &pauseEnv{now: time.Date(2026, 12, 30, 8, 20, 0, 0, time.UTC)}
		cfg := env.config()
		services := env.services(t)
		client := &rejectingClient{env.client, func() {
			if broken {
				if err := env.store.Close(); err != nil {
					t.Fatal(err)
				}
				return
			}
			other, err := runstore.Open(env.path)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			day := env.now.Format(time.DateOnly)
			if _, _, err := other.AddPause(cfg.AccountKey(), runstore.PauseRule{From: day, To: day}, day); err != nil {
				t.Fatal(err)
			}
		}}
		services.client = func(*config.Config, string) CheckinClient { return client }
		waits := 0
		services.retrySleep = func(d time.Duration) {
			if d <= 0 {
				t.Fatal("缺少退避")
			}
			waits++
		}
		code := runAuto(cfg, AutoOptions{NoDelay: true}, services)
		if client.submits != 1 || waits != 1 || len(env.sent) != 1 {
			t.Fatalf("重试未拦截，提交 %d 等待 %d 通知 %v", client.submits, waits, env.sent)
		}
		if broken {
			if code != 1 || !strings.Contains(notify.RenderPlain(env.sent[0]), "无法确认暂停") {
				t.Fatal("读取失败必须停下")
			}
		} else if runs := env.runs(t); code != 0 || len(runs) != 1 || runs[0].Outcome != runstore.StatusSkipped || !strings.Contains(runs[0].Reason, "暂停") {
			t.Fatalf("暂停未收尾 %+v", runs)
		}
	}
}

func TestAutoUncertainPostNeverRetries(t *testing.T) {
	for _, postErr := range []error{context.DeadlineExceeded, errors.New("响应损坏")} {
		for _, confirmed := range []bool{false, true} {
			env := &pauseEnv{now: time.Date(2026, 12, 30, 8, 20, 0, 0, time.UTC)}
			services := env.services(t)
			env.client.submitErr = postErr
			if !confirmed {
				env.client.query = func(int) (map[string]any, error) { return reviewState(1, "", ""), nil }
			}
			code := runAuto(env.config(), AutoOptions{NoDelay: true}, services)
			runs := env.runs(t)
			if code != 0 || env.client.submits != 1 || len(runs) != 1 || len(env.sent) != 1 {
				t.Fatalf("code=%d 提交=%d 记录=%v", code, env.client.submits, runs)
			}
			r := runs[0]
			if confirmed {
				if r.Outcome != runstore.StatusSuccess {
					t.Fatal(r)
				}
				continue
			}
			if r.Outcome != runstore.StatusUnconfirmed || r.Submit != "受理状态未知" || r.Review != "复查未确认" || !strings.Contains(notify.RenderPlain(env.sent[0]), "qmc att status") {
				t.Fatalf("应先核实 %+v %v", r, env.sent)
			}
		}
	}
}

func TestAutoRecordsBusyLocks(t *testing.T) {
	for _, identity := range []bool{false, true} {
		env := &pauseEnv{now: time.Date(2026, 12, 30, 8, 20, 0, 0, time.UTC)}
		cfg := env.config()
		var unlock func()
		var err error
		if identity {
			unlock, err = lockAttendance(cfg, reviewState(1, "", ""))
		} else {
			unlock, err = BeginCheckin(cfg, false)
		}
		if err != nil {
			t.Fatal(err)
		}
		code := runAuto(cfg, AutoOptions{NoDelay: true}, env.services(t))
		unlock()
		runs := env.runs(t)
		if code != 1 || env.client.submits != 0 || len(runs) != 1 || runs[0].Outcome != runstore.StatusSkipped || runs[0].Reason == "" || runs[0].Slot != api.ShiftOnDuty || runs[0].EndedAt.IsZero() {
			t.Fatalf("冲突记录错误 %+v", runs)
		}
	}
}

// 通知结果要分清四种情况：发出去了、渠道没配凭据、尝试了但失败、压根没尝试发送。
// 跳过的运行没提交，但跳过通知如果发了失败，也得留下失败痕迹。
func TestAutoNotifyOutcomeDistinguishesAttempt(t *testing.T) {
	for _, mode := range []string{"holiday failed", "holiday sent", "holiday unconfigured", "paused failed", "lock", "submitted failed"} {
		t.Run(mode, func(t *testing.T) {
			env := &pauseEnv{now: time.Date(2026, 12, 30, 8, 20, 0, 0, time.UTC)}
			services := env.services(t)
			attempts := 0
			services.notify = func(_ *config.Config, message notify.Message) notify.Outcome {
				env.sent = append(env.sent, message)
				attempts++
				switch mode {
				case "holiday failed", "paused failed", "submitted failed":
					return notify.OutcomeFailed
				case "holiday unconfigured":
					// 渠道没配凭据：一个请求都没发出去，不能记成发送失败。
					return notify.OutcomeNotConfigured
				default:
					return notify.OutcomeSent
				}
			}
			var unlock func()
			switch mode {
			case "holiday failed", "holiday sent", "holiday unconfigured":
				services.workday = func(*config.Config) (bool, string) { return false, "节假日（示例节日）" }
			case "paused failed":
				services.openStore = func(cfg *config.Config) (*runstore.Store, error) {
					store, err := env.openStore(t)(cfg)
					if err == nil {
						day := env.now.Format(time.DateOnly)
						if _, _, err := store.AddPause(cfg.AccountKey(), runstore.PauseRule{From: day, To: day}, day); err != nil {
							t.Fatal(err)
						}
					}
					return store, err
				}
			case "lock":
				var err error
				unlock, err = BeginCheckin(env.config(), false)
				if err != nil {
					t.Fatal(err)
				}
				defer unlock()
			}
			runAuto(env.config(), AutoOptions{NoDelay: true}, services)
			runs := env.runs(t)
			if len(runs) != 1 {
				t.Fatalf("应记下一条执行记录：%+v", runs)
			}
			wantNotify, wantAttempts := "发送失败", 1
			switch mode {
			case "holiday sent":
				wantNotify = "已发送"
			case "holiday unconfigured":
				wantNotify = "未发送（配置不可用）"
			case "lock":
				// 锁被占用：压根没尝试发送，不该记成发送失败。
				wantNotify, wantAttempts = "未发送（跳过）", 0
			}
			if runs[0].Notify != wantNotify {
				t.Fatalf("%s: 通知该记 %q，实际 %+v", mode, wantNotify, runs[0])
			}
			if attempts != wantAttempts {
				t.Fatalf("%s: 通知尝试次数应为 %d，实际 %d", mode, wantAttempts, attempts)
			}
			if mode != "submitted failed" && runs[0].Outcome != runstore.StatusSkipped {
				t.Fatalf("%s: 应记成跳过：%+v", mode, runs[0])
			}
		})
	}
}
