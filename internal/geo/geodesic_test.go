package geo

import (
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
