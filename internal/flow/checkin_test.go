package flow

import (
	"context"
	"errors"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/notify"
	"strings"
	"testing"
	"time"
)

// fakeCheckinClient 是假的签到客户端：记录被调用了几次，
// 一旦流程真去请求服务器就会在测试里暴露出来。
type fakeCheckinClient struct {
	picked     int
	submits    int
	queries    int
	pickErr    error
	submitErr  error
	queryErr   error
	queryState map[string]any
	before     map[string]any
}

func (f *fakeCheckinClient) PickVerifiedLocation(ctx context.Context, state map[string]any, ratio float64, placeName string, jitter bool, tries int, expectShift int) (api.PickedLocation, error) {
	f.picked++
	f.before = state
	if f.pickErr != nil {
		return api.PickedLocation{}, f.pickErr
	}
	return api.PickedLocation{Lng: 121.4, Lat: 30.9, Detail: "假取点"}, nil
}

func (f *fakeCheckinClient) SubmitClock(ctx context.Context, lng, lat float64, clockWay, clockURL, clockAddressURL string) (map[string]any, error) {
	f.submits++
	if f.submitErr != nil {
		return map[string]any{}, f.submitErr
	}
	return map[string]any{}, nil
}

func (f *fakeCheckinClient) QueryClock(context.Context) (map[string]any, error) {
	f.queries++
	if f.submits == 0 && f.before != nil {
		return map[string]any{"result": f.before}, nil
	}
	if f.queryErr != nil {
		return nil, f.queryErr
	}
	if f.queryState != nil {
		return map[string]any{"result": f.queryState}, nil
	}
	return map[string]any{}, nil
}

// 场次按服务端下发的有效时段判定：上班时段内是上班卡，下班时段内是下班卡。
func TestResolveCheckinSlotUsesServerWindows(t *testing.T) {
	state := map[string]any{"effectiveTime": []any{"07:00-09:30", "17:30-23:59"}}

	slot, reason, ok := resolveCheckinSlot(state, time.Date(2026, 12, 21, 8, 30, 0, 0, time.Local))
	if !ok || slot != api.ShiftOnDuty {
		t.Errorf("上班时段该定上班卡，实际 %d / %v（%s）", slot, ok, reason)
	}
	slot, _, ok = resolveCheckinSlot(state, time.Date(2026, 12, 21, 18, 0, 0, 0, time.Local))
	if !ok || slot != api.ShiftOffDuty {
		t.Errorf("下班时段该定下班卡，实际 %d / %v", slot, ok)
	}
	_, reason, ok = resolveCheckinSlot(state, time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local))
	if ok {
		t.Error("中午不该判成任何场次")
	}
	if !strings.Contains(reason, "不在任何场次") {
		t.Errorf("该说明当前不在任何有效时段：%q", reason)
	}
}

// 签到点：先按指定名称精确匹配，再按 .env 里的名称，只有一个就直接用。
func TestResolveCheckinPlace(t *testing.T) {
	locations := []api.Location{
		{Name: "星海广场", Lng: 121.4, Lat: 30.9},
		{Name: "总部大厦", Lng: 121.5, Lat: 30.8},
	}

	item, ok := resolveCheckinPlace(locations, "总部大厦", &config.Config{})
	if !ok || item.Name != "总部大厦" {
		t.Errorf("指定名称该匹配到对应考勤点，实际 %+v / %v", item, ok)
	}

	item, ok = resolveCheckinPlace(locations, "", &config.Config{PlaceName: "星海广场"})
	if !ok || item.Name != "星海广场" {
		t.Errorf(".env 里指定的考勤点该生效，实际 %+v / %v", item, ok)
	}

	item, ok = resolveCheckinPlace(locations[:1], "", &config.Config{})
	if !ok || item.Name != "星海广场" {
		t.Errorf("只有一个考勤点该直接用它，实际 %+v / %v", item, ok)
	}

	_, ok = resolveCheckinPlace(locations, "", &config.Config{})
	if ok {
		t.Error("又没指定又不止一个考勤点时不该乱选")
	}
}

// 签到失败的原因要用类型区分，调用方才能分别措辞。
func TestCheckinErrorsAreDistinguishable(t *testing.T) {
	cfg := &config.Config{}
	client := &fakeCheckinClient{}
	noopSender := func(cfg *config.Config, message notify.Message) notify.Outcome { return notify.OutcomeSent }
	// 固定时刻：中不在任何场次里，判定结果不受跑测试时的真实时间影响。
	noon := time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)

	// 接口没返回考勤点。
	_, err := Checkin(t.Context(), cfg, "", map[string]any{}, CheckinOptions{Now: noon, Client: client, SendResult: noopSender})
	if err == nil || !strings.Contains(err.Error(), ErrNoLocations.Error()) {
		t.Errorf("该报没有考勤点，实际 %v", err)
	}

	// 有多个点但没指定，选不出来。
	_, err = Checkin(t.Context(), cfg, "", map[string]any{
		"userInfo": map[string]any{
			"groupPlaceList": []any{
				map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000"},
				map[string]any{"placeName": "总部大厦", "lng": "121.500000", "lat": "30.800000"},
			},
		},
	}, CheckinOptions{Now: noon, Client: client, SendResult: noopSender})
	if err == nil || !strings.Contains(err.Error(), ErrNoPlace.Error()) {
		t.Errorf("该报选不出考勤点，实际 %v", err)
	}

	// 当前不在任何有效时段里（只有一个考勤点，地点那关能过）。
	_, err = Checkin(t.Context(), cfg, "", map[string]any{
		"effectiveTime": []any{"07:00-09:30"},
		"userInfo": map[string]any{
			"groupPlaceList": []any{
				map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000"},
			},
		},
	}, CheckinOptions{Now: noon, Client: client, SendResult: noopSender})
	if err == nil || !strings.Contains(err.Error(), ErrNoSlot.Error()) {
		t.Errorf("该报不在有效时段，实际 %v", err)
	}
	if client.picked != 0 || client.submits != 0 || client.queries != 0 {
		t.Errorf("还没轮到提交就不该发请求，实际取点 %d 次 / 提交 %d 次 / 查询 %d 次",
			client.picked, client.submits, client.queries)
	}
}

// 在有效时段里就该走完整流程：取点、提交、再查一次今日状态。
func TestCheckinSubmitsInsideSlot(t *testing.T) {
	client := &fakeCheckinClient{}
	noopSender := func(cfg *config.Config, message notify.Message) notify.Outcome { return notify.OutcomeSent }
	state := map[string]any{
		"effectiveTime": []any{"07:00-09:30"},
		"userInfo": map[string]any{
			"groupPlaceList": []any{
				map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000"},
			},
		},
	}
	morning := time.Date(2026, 12, 21, 8, 30, 0, 0, time.Local)

	result, err := Checkin(t.Context(), &config.Config{}, "token", state, CheckinOptions{Now: morning, Client: client, SendResult: noopSender})
	if err != nil {
		t.Fatalf("有效时段内不该报错：%v", err)
	}
	if result.PlaceName != "星海广场" {
		t.Errorf("该打在指定的考勤点，实际 %q", result.PlaceName)
	}
	if client.picked != 1 || client.submits != 1 || client.queries != 2 {
		t.Errorf("该取点一次、提交一次、提交前后各查一次状态，实际取点 %d 次 / 提交 %d 次 / 查询 %d 次",
			client.picked, client.submits, client.queries)
	}
}

// --dry-run 只演练不提交。
func TestCheckinDryRunDoesNotSubmit(t *testing.T) {
	client := &fakeCheckinClient{}
	noopSender := func(cfg *config.Config, message notify.Message) notify.Outcome { return notify.OutcomeSent }
	state := map[string]any{
		"effectiveTime": []any{"07:00-09:30"},
		"userInfo": map[string]any{
			"groupPlaceList": []any{
				map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000"},
			},
		},
	}
	morning := time.Date(2026, 12, 21, 8, 30, 0, 0, time.Local)

	result, err := Checkin(t.Context(), &config.Config{}, "token", state, CheckinOptions{Now: morning, DryRun: true, Client: client, SendResult: noopSender})
	if err != nil {
		t.Fatalf("演练不该报错：%v", err)
	}
	if !result.DryRun {
		t.Error("该标出是演练")
	}
	if client.submits != 0 {
		t.Errorf("演练不该提交，实际提交 %d 次", client.submits)
	}
}

// 手动签到成功要按当前单渠道发结果，演练不发通知。
func TestCheckinNotifyOnSuccessAndSuppressDryRun(t *testing.T) {
	morning := time.Date(2026, 12, 21, 8, 30, 0, 0, time.Local)
	state := map[string]any{
		"effectiveTime": []any{"07:00-09:30"},
		"userInfo": map[string]any{
			"groupPlaceList": []any{
				map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000", "placeRange": "100"},
			},
		},
	}

	sent := []notify.Message{}
	_, err := Checkin(t.Context(), &config.Config{}, "not-a-jwt", state, CheckinOptions{
		Now:    morning,
		Client: &fakeCheckinClient{},
		SendResult: func(cfg *config.Config, message notify.Message) notify.Outcome {
			sent = append(sent, message)
			return notify.OutcomeSent
		},
	})
	if err != nil || len(sent) != 1 {
		t.Fatalf("成功该发一条通知：%v / %d", err, len(sent))
	}
	if sent[0].Title != "⚠️ 签到已受理，待复核" || len(sent[0].Lines) == 0 {
		t.Fatalf("通知标题或缺上下文：%+v", sent[0])
	}
	sent = nil
	_, err = Checkin(t.Context(), &config.Config{}, "", state, CheckinOptions{
		Now:    morning,
		DryRun: true,
		Client: &fakeCheckinClient{},
		SendResult: func(cfg *config.Config, message notify.Message) notify.Outcome {
			sent = append(sent, message)
			return notify.OutcomeSent
		},
	})
	if err != nil || len(sent) != 0 {
		t.Fatalf("演练不该发通知：%v / %d", err, len(sent))
	}
}

// 签到后按本次场次取记录，别把上班/下班记录混着选。
func TestCheckinSelectsRecordForSlot(t *testing.T) {
	morning := time.Date(2026, 12, 21, 8, 30, 0, 0, time.Local)
	evening := time.Date(2026, 12, 21, 18, 0, 0, 0, time.Local)
	places := []any{
		map[string]any{
			"placeName": "示例园区", "lng": "121.400000", "lat": "30.900000", "placeRange": "100",
		},
	}
	baseState := map[string]any{
		"effectiveTime": []any{"07:00-09:30", "17:30-23:59"},
		"userInfo":      map[string]any{"groupPlaceList": places},
	}
	cases := []struct {
		name       string
		now        time.Time
		recordID   string
		shiftType  float64
		shiftText  string
		clockTime  string
		normalTime string
		stateText  string
	}{
		{name: "上班卡", now: morning, recordID: "morning-record", shiftType: 1, shiftText: "上班", clockTime: "08:21:18", normalTime: "08:30:00", stateText: "正常"},
		{name: "下班卡", now: evening, recordID: "evening-record", shiftType: 2, shiftText: "下班", clockTime: "18:02:07", normalTime: "17:30:00", stateText: "正常"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			finalState := map[string]any{
				"attCensusNodes": []any{
					map[string]any{
						"id":             "other-record",
						"shiftType":      3 - item.shiftType,
						"shiftTypeText":  "另一场次",
						"clockTime":      "12:00:00",
						"normalTime":     "12:00:00",
						"clockStateText": "正常",
					},
					map[string]any{
						"id":             item.recordID,
						"shiftType":      item.shiftType,
						"shiftTypeText":  item.shiftText,
						"clockTime":      item.clockTime,
						"normalTime":     item.normalTime,
						"clockStateText": item.stateText,
					},
				},
			}
			client := &fakeCheckinClient{queryState: finalState}
			result, err := Checkin(t.Context(), &config.Config{}, "", baseState, CheckinOptions{Now: item.now, Client: client})
			if err != nil {
				t.Fatalf("%s签到不该失败：%v", item.name, err)
			}
			if result.Slot != int(item.shiftType) {
				t.Fatalf("场次该是 %d，实际 %d", int(item.shiftType), result.Slot)
			}
			if result.Record.RecordID != item.recordID || result.Record.ClockTime != item.clockTime {
				t.Fatalf("该选中本场次记录，实际 %+v", result.Record)
			}
			if result.Record.NormalTime != item.normalTime || result.Record.State != item.stateText {
				t.Fatalf("记录字段该来自本场次，实际 %+v", result.Record)
			}
			if !result.HasRecord {
				t.Fatal("已签到结果该标出有记录")
			}
		})
	}
}

// 手动签到所有失败点都要发失败通知，错误内容进通知说明。
func TestCheckinNotifyOnPrecheckAndSubmitFailure(t *testing.T) {
	morning := time.Date(2026, 12, 21, 8, 30, 0, 0, time.Local)
	noon := time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)
	state := map[string]any{
		"effectiveTime": []any{"07:00-09:30"},
		"userInfo": map[string]any{
			"groupPlaceList": []any{
				map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000"},
			},
		},
	}

	cases := []struct {
		name       string
		state      map[string]any
		client     *fakeCheckinClient
		now        time.Time
		wantReason string
		wantError  string
	}{
		{name: "没有考勤点", state: map[string]any{}, client: &fakeCheckinClient{}, now: morning, wantReason: "接口没有返回考勤点列表", wantError: ErrNoLocations.Error()},
		{name: "选不出点", state: map[string]any{"userInfo": map[string]any{"groupPlaceList": []any{map[string]any{"placeName": "示例园区", "lng": "121.400000", "lat": "30.900000"}, map[string]any{"placeName": "另一园区", "lng": "121.500000", "lat": "31.000000"}}}}, client: &fakeCheckinClient{}, now: morning, wantReason: "找不到考勤点", wantError: ErrNoPlace.Error()},
		{name: "不在时段", state: state, client: &fakeCheckinClient{}, now: noon, wantReason: "不在任何场次的有效时段内", wantError: ErrNoSlot.Error()},
		{name: "取点失败", state: state, client: &fakeCheckinClient{pickErr: errors.New("示例取点失败")}, now: morning, wantReason: "选不出考勤点", wantError: "示例取点失败"},
		{name: "提交失败", state: state, client: &fakeCheckinClient{submitErr: errors.New("示例提交失败")}, now: morning, wantReason: "提交签到失败", wantError: "示例提交失败"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			sent := []notify.Message{}
			_, err := Checkin(t.Context(), &config.Config{}, "", item.state, CheckinOptions{
				Now:    item.now,
				Client: item.client,
				SendResult: func(cfg *config.Config, message notify.Message) notify.Outcome {
					sent = append(sent, message)
					return notify.OutcomeSent
				},
			})
			if err == nil {
				t.Fatal("该返回失败")
			}
			if item.name == "提交失败" {
				if !errors.Is(err, ErrUnconfirmed) || len(sent) != 1 || sent[0].Title != "⚠️ 签到受理状态未知" {
					t.Fatal(sent, err)
				}
				return
			}
			if len(sent) != 1 || sent[0].Title != "❌ 量子密信手动签到失败" {
				t.Fatalf("该发一条失败通知：%v / %+v", err, sent)
			}
			if !containsMessageLine(sent[0], item.wantReason) || !containsMessageLine(sent[0], item.wantError) {
				t.Fatalf("失败说明缺原因或错误：%+v", sent[0])
			}
		})
	}
}

// containsMessageLine 判断通知里是否包含目标文字。
func containsMessageLine(message notify.Message, text string) bool {
	if strings.Contains(message.Title, text) {
		return true
	}
	for _, line := range message.Lines {
		if strings.Contains(line.Label+line.Value, text) {
			return true
		}
	}
	return false
}

func TestManualMorningAlreadyClocked(test *testing.T) {
	state := map[string]any{"effectiveTime": []any{"07:00-09:30", "08:30-17:30"}, "attCensusNodes": []any{map[string]any{"shiftType": float64(1), "clockTime": "08:02:00"}}}
	slot, _, ok := resolveCheckinSlot(state, time.Date(2026, 12, 21, 8, 45, 0, 0, time.UTC))
	if !ok || slot != api.ShiftOnDuty {
		test.Fatal("手动签到按窗口判断，不能因为上班已签就改签下班")
	}
}
