package flow

import (
	"context"
	"errors"
	"fmt"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/geo"
	"qmc-attendance/internal/notify"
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
	Now   time.Time
	Clock func() time.Time
	// Client 是签到用的接口，nil 表示用真实的考勤客户端。
	// 测试注入假实现，免得单元测试打到真实服务器。
	Client CheckinClient
	// SendResult 是手动签到通知用的发送函数，nil 表示用默认的单渠道通知。
	// 测试注入假实现，免得单元测试打到通知平台。
	SendResult func(*config.Config, notify.Message) notify.Outcome
}

// CheckinClient 是手动签到流程用到的接口。
// 生产环境用 api.AttendanceClient；单元测试注入假实现，不发真实请求。
type CheckinClient interface {
	// PickVerifiedLocation 选考勤点，并在允许半径内取点。
	PickVerifiedLocation(ctx context.Context, state map[string]any, ratio float64, placeName string, jitter bool, tries int, expectShift int) (api.PickedLocation, error)
	// SubmitClock 提交签到。
	SubmitClock(ctx context.Context, lng, lat float64, clockWay, clockURL, clockAddressURL string) (map[string]any, error)
	// QueryClock 查今天的签到状态。
	QueryClock(context.Context) (map[string]any, error)
}

// CheckinResult 是一次手动签到的结果。
type CheckinResult struct {
	Outcome   string            `json:"outcome,omitempty"`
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
func Checkin(ctx context.Context, cfg *config.Config, token string, state map[string]any, options CheckinOptions) (CheckinResult, error) {
	if err := ctx.Err(); err != nil {
		return CheckinResult{}, err
	}
	parsed := api.ParseAttendanceState(state)
	if len(parsed.Locations) == 0 {
		err := ErrNoLocations
		notifyManualCheckin(ctx, cfg, token, CheckinResult{}, state, "❌ 量子密信手动签到失败", "接口没有返回考勤点列表", err, options)
		return CheckinResult{}, err
	}
	target, ok := resolveCheckinPlace(parsed.Locations, options.PlaceName, cfg)
	if !ok {
		err := ErrNoPlace
		notifyManualCheckin(ctx, cfg, token, CheckinResult{}, state, "❌ 量子密信手动签到失败", "找不到考勤点", err, options)
		return CheckinResult{}, err
	}
	now := options.Now
	if now.IsZero() {
		now = time.Now()
	}
	slot, reason, ok := resolveCheckinSlot(state, now)
	if !ok {
		result, err := CheckinResult{}, fmt.Errorf("%w：%s", ErrNoSlot, reason)
		notifyManualCheckin(ctx, cfg, token, result, state, "❌ 量子密信手动签到失败", reason, err, options)
		return result, err
	}

	if !options.DryRun {
		release, err := lockAttendance(cfg, state)
		if err != nil {
			return CheckinResult{}, err
		}
		defer release()
	}
	client := options.Client
	if client == nil {
		client = api.NewAttendanceClient(cfg.Referer, token, APITimeout)
	}
	picked, err := client.PickVerifiedLocation(ctx, state, cfg.JitterRatio, target.Name, cfg.LocationJitter, LocationTries, slot)
	if err != nil {
		result, err := CheckinResult{}, err
		notifyManualCheckin(ctx, cfg, token, result, state, "❌ 量子密信手动签到失败", "选不出考勤点", err, options)
		return result, err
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

	clockNow := time.Now
	if options.Clock != nil {
		clockNow = options.Clock
	} else if !options.Now.IsZero() {
		clockNow = func() time.Time { return options.Now }
	}
	version := CheckinVersion(cfg, state, now, target.Name)
	beforePost := func(time.Time) error {
		if err := cfg.CheckCurrent(); err != nil {
			return err
		}
		fresh, err := QueryState(ctx, client)
		if err != nil {
			return errors.New("提交前复查失败")
		}
		// 复查可能跨过场次边界，沿用查询完成后的时刻。
		at := clockNow()
		if err := cfg.CheckCurrent(); err != nil {
			return err
		}
		if version != CheckinVersion(cfg, fresh, at, target.Name) {
			return errors.New("签到对象、场次、地点或记录已变化，请重新预检")
		}
		return nil
	}
	finalState, err := (submission{slot: slot, before: state, started: now, now: clockNow, beforePost: beforePost}).submit(ctx, client, picked)
	if errors.Is(err, ErrUnconfirmed) {
		result.Outcome = "unknown"
		notifyManualCheckin(ctx, cfg, token, result, state, "⚠️ 签到受理状态未知", ErrUnconfirmed.Error(), nil, options)
		return result, ErrUnconfirmed
	}
	if err != nil {
		result.Outcome = "failed"
		submitErr := fmt.Errorf("签到失败: %w", err)
		notifyManualCheckin(ctx, cfg, token, result, state, "❌ 量子密信手动签到失败", "提交签到失败", submitErr, options)
		return result, submitErr
	}
	if finalState == nil {
		result.Outcome = "pending"
		notifyManualCheckin(ctx, cfg, token, result, state, "⚠️ 签到已受理，待复核", "请先查询今日记录，勿重复提交", nil, options)
		return result, nil
	}
	result.Outcome = "confirmed"
	if finalState != nil {
		result.Record, result.HasRecord = api.RecordForSlot(finalState, slot)
	}
	notifyManualCheckin(ctx, cfg, token, result, finalState, fmt.Sprintf("✅ 量子密信%s签到成功", result.SlotLabel), reason, nil, options)
	return result, nil
}

// notifyManualCheckin 给 qmc att checkin 与 web 手动提交发送单渠道通知。
// 演练不发通知；预检与提交失败也发，方便用户第一时间知道手动签到没成功。
func notifyManualCheckin(ctx context.Context, cfg *config.Config, token string, result CheckinResult, state map[string]any, title, reason string, err error, options CheckinOptions) {
	if options.DryRun || ctx.Err() != nil {
		return
	}
	offset := result.OffsetM
	var coords *[2]float64
	if result.Lng != 0 || result.Lat != 0 {
		coords = &[2]float64{result.Lng, result.Lat}
	}
	notification := notify.BuildResultMessage(notify.ResultOptions{
		Title:   title,
		Reason:  reason,
		State:   state,
		Slot:    result.Slot,
		HasSlot: result.Slot != 0,
		Place:   statePlace(state, result.PlaceName),
		Coords:  coords,
		OffsetM: &offset,
		Token:   token,
		Error:   errorText(err),
	})
	if options.SendResult != nil {
		options.SendResult(cfg, notification)
		return
	}
	notify.SendResult(cfg, notification)
}

// statePlace 从考勤状态里找出通知需要的原始考勤点字段。
func statePlace(state map[string]any, name string) map[string]any {
	place, _ := api.ResolvePlace(state, name)
	return place
}

// errorText 把可选错误转换成通知字段。
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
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
