package flow

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/notify"
	"testing"
	"time"
)

func reviewState(slot float64, clock, date string) map[string]any {
	return map[string]any{"attCensusNodes": []any{map[string]any{"shiftType": slot, "id": "record", "dailyId": "today", "clockTime": clock, "clockDate": date}}}
}

func TestSubmissionReview(test *testing.T) {
	start := time.Date(2026, 12, 21, 18, 30, 0, 0, time.UTC)
	for _, item := range []struct {
		name     string
		after    map[string]any
		queryErr error
		success  bool
	}{
		{"updated", reviewState(2, "18:30:01", "2026-12-21 18:30:01"), nil, true},
		{"unchanged", reviewState(2, "18:12:00", ""), nil, false},
		{"stale", reviewState(2, "17:45:00", ""), nil, false},
		{"missing", reviewState(2, "", ""), nil, false},
		{"wrong slot", reviewState(1, "18:30:01", ""), nil, false},
		{"wrong day", reviewState(2, "18:30:01", "2026-12-20 18:30:01"), nil, false},
		{"no response", nil, context.DeadlineExceeded, false},
	} {
		test.Run(item.name, func(test *testing.T) {
			client := &fakeCheckinClient{submitErr: context.DeadlineExceeded, queryState: item.after, queryErr: item.queryErr}
			request := submission{before: reviewState(2, "18:12:00", ""), slot: 2, started: start, now: func() time.Time { return start.Add(2 * time.Second) }, sleep: func(time.Duration) { test.Fatal("不确定不得重试") }}
			result, err := request.submit(test.Context(), client, api.PickedLocation{})
			if client.submits != 1 || client.queries != 1 || (err == nil) != item.success || (result != nil) != item.success || (!item.success && !errors.Is(err, ErrUnconfirmed)) {
				test.Fatal("复查未按本次同日同场记录变化确认")
			}
		})
	}
}

func TestSubmissionDayRollover(test *testing.T) {
	start := time.Date(2026, 12, 21, 23, 59, 59, 0, time.UTC)
	calls := 0
	request := submission{before: reviewState(2, "", ""), slot: 2, started: start, now: func() time.Time {
		calls++
		if calls == 1 {
			return start
		}
		return start.Add(time.Second)
	}}
	client := &fakeCheckinClient{submitErr: context.DeadlineExceeded, queryState: reviewState(2, "00:00:00", "")}
	if _, err := request.submit(test.Context(), client, api.PickedLocation{}); !errors.Is(err, ErrUnconfirmed) || client.submits != 1 {
		test.Fatal("跨日复查结果不可当作昨天的签到")
	}
}

func TestDefiniteRejectionIsBounded(test *testing.T) {
	start := time.Date(2026, 12, 21, 8, 15, 0, 0, time.UTC)
	for message, wait := range map[string]time.Duration{"外勤": 2 * time.Second, "5 秒内不能再次打卡": 8 * time.Second, "拒绝": 5 * time.Second} {
		client := &fakeCheckinClient{submitErr: &api.SubmitRejected{Message: message}}
		sleeps := 0
		request := submission{started: start, now: func() time.Time { return start }, sleep: func(delay time.Duration) {
			sleeps++
			if delay != wait {
				test.Error("重试等待策略变化")
			}
		}}
		if _, err := request.submit(test.Context(), client, api.PickedLocation{}); err == nil || client.submits != SubmitAttempts || client.queries != 0 || sleeps != SubmitAttempts-1 {
			test.Fatal("明确拒绝才允许有限重试")
		}
	}
}

// 明确拒绝后的每一轮重试都要重新过提交前 review：
// 等待期间出现的跨窗口新记录必须让下一轮 beforePost 拦下来，不能拿旧判断继续提交。
func TestDefiniteRejectionRerunsPreSubmitReview(test *testing.T) {
	start := time.Date(2026, 12, 21, 8, 15, 0, 0, time.UTC)
	reviewCalls := 0
	beforePost := func(at time.Time) error {
		reviewCalls++
		if reviewCalls == 1 {
			return nil
		}
		return errors.New("签到记录已变化，停止提交")
	}
	client := &fakeCheckinClient{submitErr: &api.SubmitRejected{Message: "拒绝"}}
	attempt := submission{started: start, now: func() time.Time { return start }, beforePost: beforePost}
	if _, err := attempt.submit(test.Context(), client, api.PickedLocation{}); err == nil || client.submits != 1 || reviewCalls != 2 {
		test.Fatalf("重试前该重跑 beforePost 并拦下第二轮：提交 %d 次、review %d 次、err %v", client.submits, reviewCalls, err)
	}
}

// 重试期跨窗口出现了新记录：beforePost 里的 autoRecordChanged 要发现并停手。
func TestRetryStopsOnCrossWindowNewRecord(test *testing.T) {
	start := time.Date(2026, 12, 21, 8, 15, 0, 0, time.UTC)
	cfg := &config.Config{}
	slot := 1
	initial := map[string]any{"attCensusNodes": []any{}}
	changed := map[string]any{"attCensusNodes": []any{
		map[string]any{"shiftType": float64(slot), "id": "new-record", "dailyId": "today", "clockTime": "08:14:00", "clockDate": ""},
	}}
	calls := 0
	client := &fakeCheckinClient{submitErr: &api.SubmitRejected{Message: "拒绝"}, queryState: changed}
	version := CheckinVersion(cfg, initial, start, "示例园区")
	beforePost := func(at time.Time) error {
		calls++
		if calls == 1 {
			return nil
		}
		fresh, err := QueryState(test.Context(), client)
		if err != nil {
			return errors.New("提交前复查失败")
		}
		if version != CheckinVersion(cfg, fresh, at, "示例园区") || autoRecordChanged(slot, initial, fresh, start, at) {
			return errors.New("签到记录已变化，停止提交")
		}
		return nil
	}
	attempt := submission{slot: slot, before: initial, started: start, now: func() time.Time { return start }, beforePost: beforePost}
	if _, err := attempt.submit(test.Context(), client, api.PickedLocation{}); err == nil || client.submits != 1 || calls != 2 {
		test.Fatalf("跨窗口新记录该拦下第二轮：提交 %d 次、review %d 次、err %v", client.submits, calls, err)
	}
}

func TestConcurrentCheckinProcesses(test *testing.T) {
	account := os.Getenv("QMC_TEST_ACCOUNT")
	if account != "" {
		cfg := &config.Config{Phone: account}
		if code := runAuto(cfg, AutoOptions{NoDelay: true}, autoServices{now: time.Now, openStore: testRunStore(test)}); code != 1 {
			test.Fatal("并发自动签到不应进入业务流程")
		}
		if _, err := BeginCheckin(cfg, false); !errors.Is(err, ErrConcurrentCheckin) {
			test.Fatal("冲突应立即返回")
		}
		return
	}
	cfg := &config.Config{Phone: test.TempDir()}
	release, err := BeginCheckin(cfg, false)
	if err != nil {
		test.Fatal(err)
	}
	defer release()
	child := exec.Command(os.Args[0], "-test.run=^TestConcurrentCheckinProcesses$")
	child.Env = append(os.Environ(), "QMC_TEST_ACCOUNT="+cfg.Phone)
	if err := child.Run(); err != nil {
		test.Fatal(err)
	}
	other, err := BeginCheckin(&config.Config{Phone: cfg.Phone + "-other"}, false)
	if err != nil {
		test.Fatal(err)
	}
	other()
	release()
	again, err := BeginCheckin(cfg, false)
	if err != nil {
		test.Fatal("主动再次签到应允许")
	}
	again()
}

func TestManualRepeatStillAllowed(test *testing.T) {
	cfg := &config.Config{Phone: test.TempDir()}
	state := reviewState(1, "08:01:00", "")
	state["userInfo"] = map[string]any{"groupPlaceList": []any{map[string]any{"placeName": "示例园区", "lng": "121.4", "lat": "30.9"}}}
	client := &fakeCheckinClient{queryState: state}
	options := CheckinOptions{Now: time.Date(2026, 12, 21, 8, 20, 0, 0, time.UTC), Client: client, SendResult: func(*config.Config, notify.Message) notify.Outcome { return notify.OutcomeSent }}
	release, err := lockAttendance(cfg, state)
	if err != nil {
		test.Fatal(err)
	}
	if _, err := Checkin(test.Context(), cfg, "", state, options); !errors.Is(err, ErrConcurrentCheckin) || client.submits != 0 {
		test.Fatal("并发手动签到不能提交")
	}
	release()
	for range 2 {
		result, err := Checkin(test.Context(), cfg, "", state, options)
		if err != nil || result.Slot != 1 || result.HasRecord {
			test.Fatal("手动重打允许，但复查不能将旧记录当成本次结果")
		}
	}
	if client.submits != 2 {
		test.Fatal("手动重打次数错误")
	}
}

type cancelingCheckin struct {
	fakeCheckinClient
	cancel   context.CancelFunc
	rejected bool
}

func (client *cancelingCheckin) SubmitClock(ctx context.Context, lng, lat float64, way, url, address string) (map[string]any, error) {
	client.submits++
	client.cancel()
	if client.rejected {
		return nil, &api.SubmitRejected{Message: "5 秒内不能再次打卡"}
	}
	return nil, ctx.Err()
}

func TestCanceledSubmissionStopsRetriesAndReview(t *testing.T) {
	start := time.Date(2026, 12, 21, 8, 15, 0, 0, time.UTC)
	for _, rejected := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		client := &cancelingCheckin{cancel: cancel, rejected: rejected}
		attempt := submission{started: start, now: func() time.Time { return start }}
		_, err := attempt.submit(ctx, client, api.PickedLocation{})
		cancel()
		if client.submits != 1 || client.queries != 0 || !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnconfirmed) == rejected {
			t.Fatalf("取消后提交次数或确认状态不符，次数 %d，错误 %v", client.submits, err)
		}
	}
}
