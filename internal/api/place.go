package api

import (
	"context"
	"errors"
	"fmt"
	"qmc-attendance/internal/geo"

	"strconv"
)

// PickedLocation 是「选考勤点 + 随机取点 + 合法性校验」的最终结果。
type PickedLocation struct {
	Lng    float64
	Lat    float64
	Detail string
	Center [2]float64
	Place  map[string]any
}

// ResolvePlace 选出要签到的考勤点，并说明是按什么方式选中的。
// 名称先精确匹配再模糊匹配；没给名称时，考勤组下只有一个点就直接用它。
// 选不出来时第二个返回值说明原因，调用方据此提示用户。
func ResolvePlace(state map[string]any, placeName string) (map[string]any, string) {
	locations := ParseLocations(UserInfoOf(state))
	if len(locations) == 0 {
		return nil, "接口没返回考勤点列表"
	}
	if placeName != "" {
		if item, ok := FindLocation(locations, placeName); ok {
			return locationToMap(item), fmt.Sprintf("按名称匹配「%s」", item.Name)
		}
		return nil, fmt.Sprintf("考勤组下没有名为「%s」的考勤点", placeName)
	}
	if len(locations) == 1 {
		return locationToMap(locations[0]), "考勤组下只有一个考勤点，直接用它"
	}
	return nil, fmt.Sprintf("考勤组下有 %d 个考勤点，请指定用哪一个", len(locations))
}

// locationToMap 把解析后的考勤点还原成接口原始字段。
// pickedLocation 里暂时还保留 place map，是为了让通知里能复用原始字段。
func locationToMap(item Location) map[string]any {
	return map[string]any{
		"placeName": item.Name,
		"lng":       strconv.FormatFloat(item.Lng, 'f', -1, 64),
		"lat":       strconv.FormatFloat(item.Lat, 'f', -1, 64),
		// 半径统一用 float64，跟接口下发时解析出来的数值类型一致，
		// geo.FloatValue / geo.StringValue 读它才不会落到兜底值。
		"placeRange":   float64(item.Range),
		"placeAddress": item.Address,
	}
}

// matchNodeAt 让服务端反查这个坐标属于哪个考勤节点。
//
// node 非空表示服务端做了圈内核对。请求被取消或超时时须中止后续提交。
//   - 非工作日或不在签到时段时，服务端会把 result 直接写成一句话
//     （实测为「节假日无需判断是否打卡」），此时没有可校验的地址，返回空节点；
//   - 正常情况下返回节点对象，反查地址可用于校验。
func matchNodeAt(ctx context.Context, client *AttendanceClient, lng, lat float64) (node map[string]any, address string, err error) {
	payload, err := client.getMatchNode(ctx, lng, lat)
	if err != nil {
		return nil, "", err
	}
	outer, _ := payload["result"].(map[string]any)
	inner, ok := outer["result"].(map[string]any)
	if !ok {
		return nil, "", errors.New("未返回可核验的考勤节点，停止提交")
	}
	if len(inner) == 0 {
		return nil, "", errors.New("考勤节点为空，停止提交")
	}
	return inner, geo.StringValue(inner["clockAddress"]), nil
}

// PickVerifiedLocation 选出考勤点、在其半径内随机取点，并做双重校验：
// 本地半径校验 + 服务端 getMatchNode 反查地址校验。
// expectShift 为 0 表示不校验场次。
// 选不出考勤点时返回错误，调用方要把它当成「这次不打」处理。
func (c *AttendanceClient) PickVerifiedLocation(ctx context.Context, state map[string]any, ratio float64, placeName string, jitter bool, tries int, expectShift int) (PickedLocation, error) {
	place, how := ResolvePlace(state, placeName)
	if place == nil {
		return PickedLocation{}, fmt.Errorf("找不到考勤点：%s", how)
	}
	center, _ := geo.PlaceCenter(place)
	centerLng, centerLat := center[0], center[1]
	_, _, allowed := geo.CheckInRange(place, centerLng, centerLat)
	name := geo.StringValue(place["placeName"])
	verify := func(lng, lat float64) (string, error) {
		node, address, err := matchNodeAt(ctx, c, lng, lat)
		if err != nil {
			return "", fmt.Errorf("考勤点反查失败: %w", err)
		}
		if expectShift != 0 && parseShiftType(node["shiftType"]) != expectShift {
			return "", errors.New("反查场次缺失或不一致，停止提交")
		}
		return address, nil
	}
	centerAddress := func() (string, error) {
		address, err := verify(centerLng, centerLat)
		if err == nil && (address == "" || !geo.AddressMatchesPlace(address, name)) {
			return "", errors.New("反查圆心地址与考勤点不一致")
		}
		return address, err
	}
	if !jitter {
		address, err := centerAddress()
		if err != nil {
			return PickedLocation{}, err
		}
		detail := fmt.Sprintf("圆心：%.6f, %.6f\n允许半径：%.0fm\n打卡位置：坐标随机化已关闭，直接用考勤点中心\n反查地址：%s", centerLng, centerLat, allowed, OrUnknown(address))
		return PickedLocation{Lng: centerLng, Lat: centerLat, Detail: detail, Center: center, Place: place}, nil
	}

	lastReason := ""
	for attempt := 1; attempt <= tries; attempt++ {
		point := geo.RandomPointInCircle(place, ratio)
		ok, measured, allowed := geo.CheckInRange(place, point.Lng, point.Lat)
		if !ok {
			lastReason = fmt.Sprintf("本地半径校验不通过（%.1fm > %.0fm）", measured, allowed)
			continue
		}
		address, err := verify(point.Lng, point.Lat)
		if err != nil {
			return PickedLocation{}, err
		}
		if address == "" || !geo.AddressMatchesPlace(address, name) {
			lastReason = fmt.Sprintf("服务端反查地址不在目标考勤点（%s）", OrUnknown(address))
			continue
		}
		addressNote := fmt.Sprintf("反查地址：%s", address)
		detail := fmt.Sprintf("圆心：%.6f, %.6f\n允许半径：%.0fm，偏移半径：%.1fm\n✅ %s", centerLng, centerLat, allowed, point.Distance, addressNote)
		return PickedLocation{Lng: point.Lng, Lat: point.Lat, Detail: detail, Center: center, Place: place}, nil
	}

	address, err := centerAddress()
	if err != nil {
		return PickedLocation{}, err
	}
	detail := fmt.Sprintf("⚠️ 随机点连续 %d 次校验不通过（%s）\n圆心：%.6f, %.6f\n允许半径：%.0fm\n打卡位置：退回考勤点中心\n反查地址：%s", tries, lastReason, centerLng, centerLat, allowed, OrUnknown(address))
	return PickedLocation{Lng: centerLng, Lat: centerLat, Detail: detail, Center: center, Place: place}, nil
}
