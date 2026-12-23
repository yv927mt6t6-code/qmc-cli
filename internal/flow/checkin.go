package flow

import (
	"errors"
	"fmt"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/geo"
	"time"
)

// 手动签到失败的原因。用类型区分，调用方（CLI、MCP）自己决定怎么措辞。
var (
	// ErrNoLocations 表示接口没返回考勤点列表。
	ErrNoLocations = errors.New("接口没有返回考勤点列表")
	// ErrNoPlace 表示按名称选不出考勤点。
	ErrNoPlace = errors.New("找不到考勤点")
	// ErrNoSlot 表示当前不在任何场次的有效时段内。
	ErrNoSlot = errors.New("现在不在任何场次的有效时段内")
)

// CheckinOptions 是手动签到的参数。
type CheckinOptions struct {
	// PlaceName 指定考勤点名称，空则用 .env 里的 QMC_PLACE_NAME。
	PlaceName string
	// DryRun 为真时只演练，不提交。
	DryRun bool
	// Now 是判定场次用的时刻，零值表示用当前时间。
	// 测试传固定时刻，免得结果跟着真实时间飘。
	Now time.Time
	// Client 是签到用的接口，nil 表示用真实的考勤客户端。
	// 测试注入假实现，免得单元测试打到真实服务器。
	Client CheckinClient
}

// CheckinClient 是手动签到流程用到的接口。
// 生产环境用 api.AttendanceClient；单元测试注入假实现，不发真实请求。
type CheckinClient interface {
	// PickVerifiedLocation 选考勤点，并在允许半径内取点。
	PickVerifiedLocation(state map[string]any, ratio float64, placeName string, jitter bool, tries int, expectShift int) (api.PickedLocation, error)
	// SubmitClock 提交签到。
	SubmitClock(lng, lat float64, clockWay, clockURL, clockAddressURL string) (map[string]any, error)
	// QueryClock 查今天的签到状态。
	QueryClock() (map[string]any, error)
}

// CheckinResult 是一次手动签到的结果。
type CheckinResult struct {
	UserName  string            `json:"userName"`
	PlaceName string            `json:"placeName"`
	Slot      int               `json:"slot"`
	SlotLabel string            `json:"slotLabel"`
	CenterLng float64           `json:"centerLng"`
	CenterLat float64           `json:"centerLat"`
	DryRun    bool              `json:"dryRun"`
	Lng       float64           `json:"lng"`
	Lat       float64           `json:"lat"`
	OffsetM   float64           `json:"offsetM"`
	Detail    string            `json:"detail"`
	Record    api.CheckinRecord `json:"record"`
	HasRecord bool              `json:"hasRecord"`
}

// Checkin 手动打一次卡：选点 → 判场次 → 随机取点 → 校验 → 提交。
// token 与今日状态由调用方准备好（CLI 与 MCP 都先取一次，避免重复请求）。
func Checkin(cfg *config.Config, token string, state map[string]any, options CheckinOptions) (CheckinResult, error) {
	parsed := api.ParseAttendanceState(state)
	if len(parsed.Locations) == 0 {
		return CheckinResult{}, ErrNoLocations
	}
	target, ok := resolveCheckinPlace(parsed.Locations, options.PlaceName, cfg)
	if !ok {
		return CheckinResult{}, ErrNoPlace
	}
	now := options.Now
	if now.IsZero() {
		now = time.Now()
	}
	slot, reason, ok := resolveCheckinSlot(state, now)
	if !ok {
		return CheckinResult{}, fmt.Errorf("%w：%s", ErrNoSlot, reason)
	}

	client := options.Client
	if client == nil {
		client = api.NewAttendanceClient(cfg.Referer, token, APITimeout)
	}
	picked, err := client.PickVerifiedLocation(state, cfg.JitterRatio, target.Name, cfg.LocationJitter, LocationTries, slot)
	if err != nil {
		return CheckinResult{}, err
	}
	result := CheckinResult{
		UserName:  parsed.Profile.DisplayName(),
		PlaceName: target.Name,
		Slot:      slot,
		SlotLabel: slotLabel(slot),
		CenterLng: picked.Center[0],
		CenterLat: picked.Center[1],
		DryRun:    options.DryRun,
		Lng:       picked.Lng,
		Lat:       picked.Lat,
		OffsetM:   geo.DistanceM(picked.Center[0], picked.Center[1], picked.Lng, picked.Lat),
		Detail:    picked.Detail,
	}
	if options.DryRun {
		return result, nil
	}

	if _, err := SubmitClockWithRetry(client, picked.Lng, picked.Lat, SubmitAttempts, &picked.Center); err != nil {
		return result, fmt.Errorf("签到失败: %w", err)
	}
	finalState, err := QueryState(client)
	if err != nil {
		finalState = state
	}
	result.Record = latestRecord(api.ParseCheckinRecords(finalState))
	result.HasRecord = result.Record.ClockTime != ""
	return result, nil
}

// resolveCheckinSlot 决定打哪个场次。
// 与 auto 不同：这里不套用「上班卡截止时间」，只按服务端下发的有效时段判断。
// now 传进来是为了能测：判定结果依赖「当前几点」，不能写死在函数里。
func resolveCheckinSlot(state map[string]any, now time.Time) (int, string, bool) {
	windows := SlotWindows(state)
	current := clock.Clock{Hour: now.Hour(), Minute: now.Minute()}
	for _, slot := range []int{api.ShiftOnDuty, api.ShiftOffDuty} {
		for _, window := range windows[slot] {
			if clock.CompareClock(current, window.Start) >= 0 && clock.CompareClock(current, window.End) <= 0 {
				return slot, fmt.Sprintf("当前 %s 在%s有效时段 %s-%s", current, slotLabel(slot), window.Start, window.End), true
			}
		}
	}
	return 0, fmt.Sprintf("当前 %s 不在任何场次的有效时段内", current), false
}

// resolveCheckinPlace 决定在哪个考勤点签到。
// 顺序：指定名称 → .env 里的 QMC_PLACE_NAME → 考勤组下只有一个点时直接用它。
func resolveCheckinPlace(locations []api.Location, at string, cfg *config.Config) (api.Location, bool) {
	if at != "" {
		return api.FindLocation(locations, at)
	}
	if cfg.PlaceName != "" {
		if item, ok := api.FindLocation(locations, cfg.PlaceName); ok {
			return item, true
		}
	}
	if len(locations) == 1 {
		return locations[0], true
	}
	return api.Location{}, false
}

// slotLabel 把场次代码翻成「上班卡」「下班卡」。
func slotLabel(slot int) string {
	if slot == api.ShiftOffDuty {
		return "下班卡"
	}
	return "上班卡"
}

// latestRecord 取最近一条已签到的记录；一条都没打就返回空记录。
func latestRecord(records []api.CheckinRecord) api.CheckinRecord {
	for _, record := range records {
		if record.Clocked {
			return record
		}
	}
	return api.CheckinRecord{}
}
