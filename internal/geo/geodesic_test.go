package geo

import (
	"encoding/json"
	"regexp"
	"testing"
)

func TestRandomPointStaysInsideRadius(t *testing.T) {
	place := map[string]any{"lng": "121.400000", "lat": "30.900000", "placeRange": float64(100)}
	for i := 0; i < 200; i++ {
		point := RandomPointInCircle(place, 0.75)
		if point.Distance > point.Allowed {
			t.Fatalf("偏移 %.2fm 超过半径 %.2fm", point.Distance, point.Allowed)
		}
		ok, measured, _ := CheckInRange(place, point.Lng, point.Lat)
		if !ok {
			t.Fatalf("随机点不在圈内: %.2fm", measured)
		}
	}
}

// 服务端同一个字段有时给字符串、有时给数字，整型也要能读出来。
func TestStringValueHandlesNumericTypes(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{"字符串", "100", "100"},
		{"浮点数", float64(100), "100"},
		{"浮点数带小数", float64(100.5), "100.5"},
		{"int", int(100), "100"},
		{"int64", int64(200), "200"},
		{"json.Number", json.Number("150"), "150"},
		{"字符串原样返回", "一百米", "一百米"},
		{"不认识的类型", []any{1}, ""},
		{"空值", nil, ""},
		{"布尔值", true, ""},
	}
	for _, item := range cases {
		if got := StringValue(item.value); got != item.want {
			t.Errorf("StringValue(%s) = %q, want %q", item.name, got, item.want)
		}
	}
}

// 读不出数值时返回 fallback；整型数字不能被当成「解析不了」。
func TestFloatValueHandlesNumericTypes(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  float64
	}{
		{"字符串", "100", 100},
		{"浮点数", float64(200), 200},
		{"int", int(100), 100},
		{"int64", int64(200), 200},
		{"json.Number", json.Number("150"), 150},
		{"解析不了", "一百米", 42},
		{"空值", nil, 42},
	}
	for _, item := range cases {
		if got := FloatValue(item.value, 42); got != item.want {
			t.Errorf("FloatValue(%s) = %v, want %v", item.name, got, item.want)
		}
	}
}

// 半径在 map 里可能是 int，也可能是接口原样下发的 float64，两个都要读对。
func TestPlaceCenterReadsRealRadius(t *testing.T) {
	place := map[string]any{"lng": "121.400000", "lat": "30.900000", "placeRange": 200}
	center, allowed := PlaceCenter(place)
	if center[0] != 121.400000 || center[1] != 30.900000 {
		t.Fatalf("圆心读错了: %v", center)
	}
	if allowed != 200 {
		t.Fatalf("半径该是 200m，实际 %vm", allowed)
	}

	place["placeRange"] = float64(100)
	if _, allowed := PlaceCenter(place); allowed != 100 {
		t.Fatalf("半径该是 100m，实际 %vm", allowed)
	}

	delete(place, "placeRange")
	if _, allowed := PlaceCenter(place); allowed != DefaultPlaceRange {
		t.Fatalf("半径缺失时该回退到 %vm，实际 %vm", float64(DefaultPlaceRange), allowed)
	}
}

func TestPlaceKeywordsStripsSeatSuffix(t *testing.T) {
	keys := placeKeywords("星海广场C座")
	if len(keys) != 2 || keys[0] != "星海广场C座" || keys[1] != "星海广场" {
		t.Fatalf("placeKeywords = %v", keys)
	}
}

func TestRemoveSeatSuffixMatchesRegex(t *testing.T) {
	// 用最初的正则实现当基准，确保手写扫描的行为完全一致。
	oracle := regexp.MustCompile(`[A-Za-z0-9]+座$`)
	cases := []string{
		"星海广场C座",
		"C座",
		"A1B2座",
		"北京C座",
		"座",
		"C 座",
		"星海广场C座 2楼",
		"星海广场",
		"星海广场3号楼",
	}
	for _, input := range cases {
		want := oracle.ReplaceAllString(input, "")
		if got := removeSeatSuffix(input); got != want {
			t.Errorf("removeSeatSuffix(%q) = %q, want %q", input, got, want)
		}
	}
}

// FuzzRemoveSeatSuffix 随机字符串对拍楼座后缀的裁剪。
func FuzzRemoveSeatSuffix(f *testing.F) {
	oracle := regexp.MustCompile(`[A-Za-z0-9]+座$`)
	for _, seed := range []string{"", "C座", "星海广场C座", "座", "C 座", "A1B2座", "3号楼"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		want := oracle.ReplaceAllString(text, "")
		if got := removeSeatSuffix(text); got != want {
			t.Fatalf("removeSeatSuffix(%q) = %q, want %q", text, got, want)
		}
	})
}
