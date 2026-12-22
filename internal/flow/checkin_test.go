package flow

import (
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"strings"
	"testing"
	"time"
)

// fakeCheckinClient 是假的签到客户端：记录被调用了几次，
// 一旦流程真去请求服务器就会在测试里暴露出来。
type fakeCheckinClient struct {
	picked  int
	submits int
	queries int
}

func (f *fakeCheckinClient) PickVerifiedLocation(state map[string]any, ratio float64, placeName string, jitter bool, tries int, expectShift int) (api.PickedLocation, error) {
	f.picked++
	return api.PickedLocation{Lng: 121.4, Lat: 30.9, Detail: "假取点"}, nil
}

func (f *fakeCheckinClient) SubmitClock(lng, lat float64, clockWay, clockURL, clockAddressURL string) (map[string]any, error) {
	f.submits++
	return map[string]any{}, nil
}

func (f *fakeCheckinClient) QueryClock() (map[string]any, error) {
	f.queries++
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

// 取最近一条已签到的记录；一条都没打就返回空记录。
func TestLatestRecord(t *testing.T) {
	records := []api.CheckinRecord{
		{ClockTime: "08:20:00", Clocked: false},
		{ClockTime: "19:20:00", Clocked: true, RecordID: "abc"},
	}
	record := latestRecord(records)
	if record.RecordID != "abc" {
		t.Errorf("该取已签到那条，实际 %+v", record)
	}
	if got := latestRecord(records[:1]); got.RecordID != "" {
		t.Errorf("没签到时该返回空记录，实际 %+v", got)
	}
}

// 签到失败的原因要用类型区分，调用方才能分别措辞。
func TestCheckinErrorsAreDistinguishable(t *testing.T) {
	cfg := &config.Config{}
	client := &fakeCheckinClient{}
	// 固定时刻：中不在任何场次里，判定结果不受跑测试时的真实时间影响。
	noon := time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)

	// 接口没返回考勤点。
	_, err := Checkin(cfg, "", map[string]any{}, CheckinOptions{Now: noon, Client: client})
	if err == nil || !strings.Contains(err.Error(), ErrNoLocations.Error()) {
		t.Errorf("该报没有考勤点，实际 %v", err)
	}

	// 有多个点但没指定，选不出来。
	_, err = Checkin(cfg, "", map[string]any{
		"userInfo": map[string]any{
			"groupPlaceList": []any{
				map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000"},
				map[string]any{"placeName": "总部大厦", "lng": "121.500000", "lat": "30.800000"},
			},
		},
	}, CheckinOptions{Now: noon, Client: client})
	if err == nil || !strings.Contains(err.Error(), ErrNoPlace.Error()) {
		t.Errorf("该报选不出考勤点，实际 %v", err)
	}

	// 当前不在任何有效时段里（只有一个考勤点，地点那关能过）。
	_, err = Checkin(cfg, "", map[string]any{
		"effectiveTime": []any{"07:00-09:30"},
		"userInfo": map[string]any{
			"groupPlaceList": []any{
				map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000"},
			},
		},
	}, CheckinOptions{Now: noon, Client: client})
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
	state := map[string]any{
		"effectiveTime": []any{"07:00-09:30"},
		"userInfo": map[string]any{
			"groupPlaceList": []any{
				map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000"},
			},
		},
	}
	morning := time.Date(2026, 12, 21, 8, 30, 0, 0, time.Local)

	result, err := Checkin(&config.Config{}, "token", state, CheckinOptions{Now: morning, Client: client})
	if err != nil {
		t.Fatalf("有效时段内不该报错：%v", err)
	}
	if result.PlaceName != "星海广场" {
		t.Errorf("该打在指定的考勤点，实际 %q", result.PlaceName)
	}
	if client.picked != 1 || client.submits != 1 || client.queries != 1 {
		t.Errorf("该取点一次、提交一次、查一次状态，实际取点 %d 次 / 提交 %d 次 / 查询 %d 次",
			client.picked, client.submits, client.queries)
	}
}

// --dry-run 只演练不提交。
func TestCheckinDryRunDoesNotSubmit(t *testing.T) {
	client := &fakeCheckinClient{}
	state := map[string]any{
		"effectiveTime": []any{"07:00-09:30"},
		"userInfo": map[string]any{
			"groupPlaceList": []any{
				map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000"},
			},
		},
	}
	morning := time.Date(2026, 12, 21, 8, 30, 0, 0, time.Local)

	result, err := Checkin(&config.Config{}, "token", state, CheckinOptions{Now: morning, DryRun: true, Client: client})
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
