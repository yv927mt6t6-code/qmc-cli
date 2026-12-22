package api

import (
	"qmc-attendance/internal/geo"
	"strings"
	"testing"
)

func TestResolvePlacePrefersExactName(t *testing.T) {
	state := map[string]any{"userInfo": map[string]any{"groupPlaceList": []any{
		map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000", "placeRange": float64(100)},
		map[string]any{"placeName": "星海广场C座", "lng": "121.400600", "lat": "30.900400", "placeRange": float64(100)},
	}}}
	place, how := ResolvePlace(state, "星海广场")
	if place == nil || place["placeName"] != "星海广场" {
		t.Fatalf("应精确匹配「星海广场」，实际: %v", place)
	}
	if !strings.Contains(how, "按名称匹配") {
		t.Fatalf("匹配说明不对: %s", how)
	}
}

// 没给名称时：只有一个点就直接用它；有多个点要说清楚怎么指定。
func TestResolvePlaceWithoutName(t *testing.T) {
	single := map[string]any{"userInfo": map[string]any{"groupPlaceList": []any{
		map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000", "placeRange": float64(100)},
	}}}
	place, how := ResolvePlace(single, "")
	if place == nil || place["placeName"] != "星海广场" {
		t.Fatalf("只有一个考勤点时该直接用它，实际: %v", place)
	}
	if !strings.Contains(how, "只有一个考勤点") {
		t.Fatalf("匹配说明不对: %s", how)
	}

	multiple := map[string]any{"userInfo": map[string]any{"groupPlaceList": []any{
		map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000", "placeRange": float64(100)},
		map[string]any{"placeName": "银河中心", "lng": "121.340000", "lat": "30.970000", "placeRange": float64(200)},
	}}}
	place, how = ResolvePlace(multiple, "")
	if place != nil {
		t.Fatalf("多个考勤点且没指定时不该乱选: %v", place)
	}
	if !strings.Contains(how, "请指定用哪一个") {
		t.Fatalf("该说明要指定考勤点: %s", how)
	}
}

// 名称对不上时要说清楚，别悄悄换一个点。
func TestResolvePlaceReportsUnknownName(t *testing.T) {
	state := map[string]any{"userInfo": map[string]any{"groupPlaceList": []any{
		map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000", "placeRange": float64(100)},
	}}}
	place, how := ResolvePlace(state, "银河中心")
	if place != nil {
		t.Fatalf("名称对不上时不该返回考勤点: %v", place)
	}
	if !strings.Contains(how, "银河中心") {
		t.Fatalf("该说明是哪个名称没找到: %s", how)
	}
}

func TestParseLocationsMergesDuplicateFences(t *testing.T) {
	info := map[string]any{"groupPlaceList": []any{
		map[string]any{"placeName": "星海广场", "lng": "121.400000", "lat": "30.900000", "placeRange": float64(100)},
		map[string]any{"placeName": "星海广场C座", "lng": "121.400600", "lat": "30.900400", "placeRange": float64(100)},
		map[string]any{"placeName": "银河中心", "lng": "121.340000", "lat": "30.970000", "placeRange": float64(200)},
		map[string]any{"placeName": "银河中心", "lng": "121.340400", "lat": "30.970300", "placeRange": float64(200)},
		map[string]any{"placeName": "", "lng": "1", "lat": "1"},
		map[string]any{"placeName": "坏坐标", "lng": "abc", "lat": "1"},
	}}
	locations := ParseLocations(info)
	if len(locations) != 3 {
		t.Fatalf("同名围栏应合并、非法项应剔除，实际 %d 个: %+v", len(locations), locations)
	}
	if locations[0].Name != "星海广场" || locations[0].Range != 100 {
		t.Fatalf("解析结果不对: %+v", locations[0])
	}
	if locations[2].Lng != 121.340000 {
		t.Fatalf("同名时应保留第一个围栏: %+v", locations[2])
	}
}

func TestFindLocationPrefersExactMatch(t *testing.T) {
	locations := []Location{
		{Name: "星海广场C座", Lng: 121.400600, Lat: 30.900400},
		{Name: "星海广场", Lng: 121.400000, Lat: 30.900000},
	}
	item, ok := FindLocation(locations, "星海广场")
	if !ok || item.Name != "星海广场" {
		t.Fatalf("应精确匹配到「星海广场」，实际 %+v", item)
	}
	item, ok = FindLocation(locations, "星海")
	if !ok || item.Name != "星海广场C座" {
		t.Fatalf("模糊匹配应命中第一个包含项，实际 %+v", item)
	}
	if _, ok := FindLocation(locations, "没有这个点"); ok {
		t.Fatal("不存在的考勤点不应匹配成功")
	}
}

// 选出来的考勤点 map 里的半径要能被 geo.PlaceCenter 读到真实值，
// 不能一律回退到默认的 100m。
func TestResolvePlaceKeepsRealRadius(t *testing.T) {
	state := map[string]any{"userInfo": map[string]any{"groupPlaceList": []any{
		map[string]any{"placeName": "示例园区", "lng": "121.400000", "lat": "30.900000", "placeRange": float64(100)},
		map[string]any{"placeName": "示例园区北门", "lng": "121.340000", "lat": "30.970000", "placeRange": float64(200)},
	}}}
	cases := []struct {
		name  string
		place string
		want  float64
	}{
		{"示例园区", "示例园区", 100},
		{"示例园区北门", "示例园区北门", 200},
	}
	for _, item := range cases {
		place, how := ResolvePlace(state, item.place)
		if place == nil {
			t.Fatalf("%s 该能选中: %s", item.place, how)
		}
		_, allowed := geo.PlaceCenter(place)
		if allowed != item.want {
			t.Errorf("%s 的允许半径该是 %vm，实际 %vm", item.name, item.want, allowed)
		}
	}
}

// 服务端把半径下发成字符串时也要还原成数值。
func TestResolvePlaceParsesStringRadius(t *testing.T) {
	state := map[string]any{"userInfo": map[string]any{"groupPlaceList": []any{
		map[string]any{"placeName": "示例园区", "lng": "121.400000", "lat": "30.900000", "placeRange": "200"},
	}}}
	place, how := ResolvePlace(state, "示例园区")
	if place == nil {
		t.Fatalf("该能选中: %s", how)
	}
	_, allowed := geo.PlaceCenter(place)
	if allowed != 200 {
		t.Fatalf("允许半径该是 200m，实际 %vm", allowed)
	}
}
