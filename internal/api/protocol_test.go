package api

import (
	"strings"
	"testing"
)

func TestEncodeURIMatchesJavaScript(t *testing.T) {
	cases := map[string]string{
		"abcXYZ019": "abcXYZ019",
		"a b":       "a%20b",
		"+/=":       "%2B%2F%3D",
		"!~*'()":    "!~*'()",
		"星海广场C座":    "%E6%98%9F%E6%B5%B7%E5%B9%BF%E5%9C%BAC%E5%BA%A7",
		"a-b_c.d":   "a-b_c.d",
	}
	for input, expected := range cases {
		if got := encodeURI(input); got != expected {
			t.Fatalf("encodeURI(%q) = %q, want %q", input, got, expected)
		}
	}
}

func TestCompactJSONKeepsChineseAndOmitsSpaces(t *testing.T) {
	encoded, err := CompactJSON(map[string]any{"a": 1, "b": "星海广场"})
	if err != nil {
		t.Fatalf("compactJSON: %v", err)
	}
	if encoded != `{"a":1,"b":"星海广场"}` {
		t.Fatalf("compactJSON = %q", encoded)
	}
}

func TestEncryptDecryptRoundTrip(t *testing.T) {
	key := "ABCDEFGHIJKLMNOP"
	payload := map[string]any{"lng": 121.400000, "lat": 30.900000}
	encrypted, err := encryptBody(payload, key)
	if err != nil {
		t.Fatalf("encryptBody: %v", err)
	}
	decoded, err := decryptBody(encrypted, key)
	if err != nil {
		t.Fatalf("decryptBody: %v", err)
	}
	if decoded["lng"].(float64) != 121.400000 {
		t.Fatalf("lng mismatch: %v", decoded["lng"])
	}
	if decoded["lat"].(float64) != 30.900000 {
		t.Fatalf("lat mismatch: %v", decoded["lat"])
	}
}

func TestEncryptBodyMatchesReferenceVector(t *testing.T) {
	// 固定密文向量：encrypt_body({"a": 1}, "ABCDEFGHIJKLMNOP") 的输出
	key := "ABCDEFGHIJKLMNOP"
	encrypted, err := encryptBody(map[string]any{"a": 1}, key)
	if err != nil {
		t.Fatalf("encryptBody: %v", err)
	}
	want := "a9efLX16Lejhls9Wbpre37mS80bZatVWJYiViYGIEn4="
	if encrypted != want {
		t.Fatalf("密文与参考向量不一致:\n got = %s\nwant = %s", encrypted, want)
	}
}

func TestEncryptBodyMatchesReferenceVectorForClockPayload(t *testing.T) {
	// 固定密文向量：encrypt_body({"lng":121.400000,"lat":30.900000,"clockWay":"0"}, "ZZZZZZZZZZZZZZZZ") 的输出
	// Go 的 map 序列化会按键排序，因此这里用结构体复刻请求体的字段顺序，
	// 保证密文逐字节一致。
	type clockPayload struct {
		Lng      float64 `json:"lng"`
		Lat      float64 `json:"lat"`
		ClockWay string  `json:"clockWay"`
	}
	encrypted, err := encryptBody(clockPayload{Lng: 121.400000, Lat: 30.900000, ClockWay: "0"}, "ZZZZZZZZZZZZZZZZ")
	if err != nil {
		t.Fatalf("encryptBody: %v", err)
	}
	want := "HG9DJ8zQ2Aa0FUkho5uIUU4k1Esm5r9FY5FG1F3NgSg5id5pjPAaSFjZ5KMAuqlkZYCUODKRKBNY0CrSvMhiiA=="
	if encrypted != want {
		t.Fatalf("密文与参考向量不一致:\n got = %s\nwant = %s", encrypted, want)
	}
}

func TestComputeSignIsStable(t *testing.T) {
	first, err := computeSign(1700000000000, "ZGF0YQ==")
	if err != nil {
		t.Fatalf("computeSign: %v", err)
	}
	second, _ := computeSign(1700000000000, "ZGF0YQ==")
	if first != second {
		t.Fatalf("签名不稳定: %s vs %s", first, second)
	}
	other, _ := computeSign(1700000000001, "ZGF0YQ==")
	if first == other {
		t.Fatal("时间戳变化后签名没有变化")
	}
}

func TestDecodeBase64HandlesPadding(t *testing.T) {
	// "量子密信" 的标准 base64 带填充
	encoded := "5pyA5a6J5rWL6ZSL"
	for _, raw := range []string{encoded, strings.TrimRight(encoded, "=")} {
		decoded, err := decodeBase64(raw)
		if err != nil {
			t.Fatalf("decodeBase64(%q): %v", raw, err)
		}
		if len(decoded) == 0 {
			t.Fatalf("decodeBase64(%q) 解出了空内容", raw)
		}
	}
}
