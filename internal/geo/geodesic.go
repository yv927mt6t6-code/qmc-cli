package geo

import (
	"crypto/rand"
	"encoding/json"
	"github.com/tidwall/geodesic"
	"math"
	"math/big"
	"qmc-attendance/internal/textscan"
	"strconv"
	"strings"
)

const (
	// randomJitterScale 是坐标随机化的随机数精度（均匀取 [0, 1) 的分母）。
	randomJitterScale = 1_000_000
	// minJitterRatio 随机偏移的最小比例，避免每次都贴着圆心。
	minJitterRatio = 0.15
	// maxJitterRatio 随机偏移的最大比例；贴边会被判「外勤打卡未被允许」。
	maxJitterRatio = 0.9
	// defaultPlaceRange 服务端没下发半径时的兜底值（米）。
	DefaultPlaceRange = 100
)

// DistanceM 用大地线算法算两点间的距离（米）。
func DistanceM(lng1, lat1, lng2, lat2 float64) float64 {
	var distance float64
	geodesic.WGS84.Inverse(lat1, lng1, lat2, lng2, &distance, nil, nil)
	return distance
}

// offsetPoint 从 (lng, lat) 沿给定方位角偏移 distance 米。
func offsetPoint(lng, lat, distance, bearing float64) (float64, float64) {
	var newLat, newLng float64
	geodesic.WGS84.Direct(lat, lng, bearing, distance, &newLat, &newLng, nil)
	return newLng, newLat
}

// RandomPoint 是考勤点半径内随机取到的一个坐标。
type RandomPoint struct {
	Lng      float64
	Lat      float64
	Distance float64 // 离圆心的距离（米）
	Allowed  float64 // 服务端允许的半径（米）
}

// RandomPointInCircle 在考勤点允许半径内随机取一个点。
// 用「面积均匀分布」的取法：偏移距离按 sqrt 分布，避免点都挤在圆心附近。
func RandomPointInCircle(place map[string]any, ratio float64) RandomPoint {
	center, allowed := PlaceCenter(place)
	upperRatio := math.Min(math.Max(ratio, minJitterRatio), maxJitterRatio)
	// 面积均匀：半径按 sqrt 分布，先在 [0, 1) 上取一次随机数。
	random, err := rand.Int(rand.Reader, big.NewInt(int64(randomJitterScale)))
	if err != nil {
		return RandomPoint{Allowed: allowed}
	}
	uniform := float64(random.Int64()) / randomJitterScale
	factor := math.Sqrt(minJitterRatio*minJitterRatio + uniform*(upperRatio*upperRatio-minJitterRatio*minJitterRatio))
	distance := allowed * factor
	bearing, err := rand.Int(rand.Reader, big.NewInt(360))
	if err != nil {
		return RandomPoint{Allowed: allowed}
	}
	centerLng, centerLat := center[0], center[1]
	newLng, newLat := offsetPoint(centerLng, centerLat, distance, float64(bearing.Int64()))
	return RandomPoint{
		Lng:      newLng,
		Lat:      newLat,
		Distance: DistanceM(centerLng, centerLat, newLng, newLat),
		Allowed:  allowed,
	}
}

// placeKeywords 返回可用于匹配地址的关键词（去掉楼座后缀）。
func placeKeywords(placeName string) []string {
	name := strings.TrimSpace(placeName)
	if name == "" {
		return nil
	}
	keys := []string{name}
	stripped := strings.TrimSpace(removeSeatSuffix(name))
	if stripped != "" && stripped != name {
		keys = append(keys, stripped)
	}
	return keys
}

// AddressMatchesPlace 判断服务端反查出来的地址是否属于目标考勤点。
func AddressMatchesPlace(address, placeName string) bool {
	if address == "" {
		return false
	}
	keys := placeKeywords(placeName)
	if len(keys) == 0 {
		return true
	}
	for _, key := range keys {
		if strings.Contains(address, key) {
			return true
		}
	}
	return false
}

// removeSeatSuffix 去掉考勤点名里的楼座后缀（如「C座」）。
func removeSeatSuffix(name string) string {
	if !strings.HasSuffix(name, "座") {
		return name
	}
	end := len(name) - len("座")
	if end == 0 || !textscan.IsAlphanumericByte(name[end-1]) {
		return name
	}
	start := end
	for start > 0 && textscan.IsAlphanumericByte(name[start-1]) {
		start--
	}
	return name[:start]
}

// CheckInRange 校验坐标是否落在考勤点允许半径内。
func CheckInRange(place map[string]any, lng, lat float64) (bool, float64, float64) {
	center, allowed := PlaceCenter(place)
	actual := DistanceM(center[0], center[1], lng, lat)
	return actual <= allowed, actual, allowed
}

// PlaceCenter 取考勤点中心与允许半径，半径缺失时用默认值。
func PlaceCenter(place map[string]any) ([2]float64, float64) {
	lng, lat, ok := PlaceCoords(place)
	if !ok {
		return [2]float64{}, DefaultPlaceRange
	}
	return [2]float64{lng, lat}, FloatValue(place["placeRange"], DefaultPlaceRange)
}

// PlaceCoords 取出考勤点中心坐标；解析失败时返回 false。
// 服务端把经纬度当字符串下发，这里统一转成 float64。
func PlaceCoords(place map[string]any) (float64, float64, bool) {
	if place == nil {
		return 0, 0, false
	}
	placeLng, errLng := strconv.ParseFloat(strings.TrimSpace(StringValue(place["lng"])), 64)
	placeLat, errLat := strconv.ParseFloat(strings.TrimSpace(StringValue(place["lat"])), 64)
	if errLng != nil || errLat != nil {
		return 0, 0, false
	}
	return placeLng, placeLat, true
}

// StringValue 把接口返回的任意标量转成字符串。
// 服务端同一个字段有时下发字符串、有时下发数字，整型也要认，
// 否则像「允许半径」这种字段会变成空串。
func StringValue(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(typed), 'f', -1, 32)
	case int:
		return strconv.Itoa(typed)
	case int8:
		return strconv.FormatInt(int64(typed), 10)
	case int16:
		return strconv.FormatInt(int64(typed), 10)
	case int32:
		return strconv.FormatInt(int64(typed), 10)
	case int64:
		return strconv.FormatInt(typed, 10)
	case uint:
		return strconv.FormatUint(uint64(typed), 10)
	case uint8:
		return strconv.FormatUint(uint64(typed), 10)
	case uint16:
		return strconv.FormatUint(uint64(typed), 10)
	case uint32:
		return strconv.FormatUint(uint64(typed), 10)
	case uint64:
		return strconv.FormatUint(typed, 10)
	case json.Number:
		return typed.String()
	default:
		return ""
	}
}

// FloatValue 把接口返回的任意标量转成浮点数，失败时返回 fallback。
// 整型数字要认，否则会一直回退到默认值（半径就会用成固定的 100m）。
func FloatValue(value any, fallback float64) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case float32:
		return float64(typed)
	case int:
		return float64(typed)
	case int8:
		return float64(typed)
	case int16:
		return float64(typed)
	case int32:
		return float64(typed)
	case int64:
		return float64(typed)
	case uint:
		return float64(typed)
	case uint8:
		return float64(typed)
	case uint16:
		return float64(typed)
	case uint32:
		return float64(typed)
	case uint64:
		return float64(typed)
	case json.Number:
		if number, err := typed.Float64(); err == nil {
			return number
		}
	case string:
		number, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err == nil {
			return number
		}
	}
	return fallback
}
