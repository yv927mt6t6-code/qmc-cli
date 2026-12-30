package flow

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		waitUntil: func(time.Time) {},
		workday:   func(*config.Config) (bool, string) { return true, "工作日（示例）" },
		warmup:    func(*config.Config, float64) (string, string) { return "", "" },
		token:     func(*config.Config, bool) (string, error) { return "example", nil },
		client:    func(*config.Config, string) CheckinClient { return env.client },
		notify: func(_ *config.Config, message notify.Message) bool {
			env.sent = append(env.sent, message)
			return true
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
			env.client = &changingStateClient{fakeCheckinClient: fakeCheckinClient{submitErr: errors.New("示例提交失败")}}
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
		wantStatus, wantCode, wantSubmit, wantReview := runstore.StatusSuccess, 0, "已提交", ""
		if mode == "success" {
			wantReview = "复查已确认（" + now.Format(time.TimeOnly) + "）"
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
	options := CheckinOptions{Now: now, Client: client, SendResult: func(*config.Config, notify.Message) bool { return true }}
	result, err := Checkin(context.Background(), env.config(), "", state, options)
	if err != nil || client.submits != 1 {
		t.Fatalf("手动签到不应受暂停规则影响：%v %v", result, err)
	}
}
