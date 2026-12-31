package api

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// 路径、空请求体与 result.result 两层封装都要对。
func TestFetchReapplyLimitsRoundTrip(t *testing.T) {
	stub := &attQueryStub{body: `{"success":true,"result":{"result":{"limitTimes":3,"recheckTimes":1}}}`}
	server := stub.start(t)
	client := NewAttendanceClientForBase(server.URL, "", "token", time.Second)
	limits, err := client.FetchReapplyLimits(t.Context())
	if err != nil {
		t.Fatalf("FetchReapplyLimits: %v", err)
	}
	if len(stub.paths) != 1 || stub.paths[0] != ReapplyLimitsPath {
		t.Fatalf("路径 = %v，应为 %q", stub.paths, ReapplyLimitsPath)
	}
	if len(stub.payloads[0]) != 0 {
		t.Errorf("请求体应为空对象，实际 %v", stub.payloads[0])
	}
	if limits.LimitTimes != 3 || limits.RecheckTimes != 1 || limits.Unlimited {
		t.Errorf("字段解析不对：%+v", limits)
	}
	if limits.Remaining == nil || *limits.Remaining != 2 {
		t.Errorf("剩余次数该是本地算出的 2，实际 %v", limits.Remaining)
	}
}

// limitTimes 为 -1 表示无限制；剩余次数不给。
func TestParseReapplyLimitsUnlimited(t *testing.T) {
	limits, err := ParseReapplyLimits(map[string]any{
		"success": true,
		"result":  map[string]any{"result": map[string]any{"limitTimes": -1, "recheckTimes": 4}},
	})
	if err != nil {
		t.Fatalf("ParseReapplyLimits: %v", err)
	}
	if !limits.Unlimited || limits.LimitTimes != -1 || limits.Remaining != nil {
		t.Errorf("无限制时不该给剩余次数：%+v", limits)
	}
}

// 已用超过上限时剩余次数夹到 0，不给负数。
func TestParseReapplyLimitsClampsRemaining(t *testing.T) {
	limits, err := ParseReapplyLimits(map[string]any{
		"result": map[string]any{"result": map[string]any{"limitTimes": 1, "recheckTimes": 3}},
	})
	if err != nil {
		t.Fatalf("ParseReapplyLimits: %v", err)
	}
	if limits.Remaining == nil || *limits.Remaining != 0 {
		t.Errorf("剩余次数该夹到 0，实际 %v", limits.Remaining)
	}
}

// 数字串也认（服务端有时把计数当字符串给）。
func TestParseReapplyLimitsAcceptsNumericStrings(t *testing.T) {
	limits, err := ParseReapplyLimits(map[string]any{
		"result": map[string]any{"result": map[string]any{"limitTimes": "3", "recheckTimes": "2"}},
	})
	if err != nil || limits.LimitTimes != 3 || limits.RecheckTimes != 2 {
		t.Fatalf("数字串应被接受：%+v %v", limits, err)
	}
}

// 少一层封装、缺键、键不是整数、取值没核实过 —— 一律按响应格式错误处理。
func TestParseReapplyLimitsRejectsUnverifiedShapes(t *testing.T) {
	for name, envelope := range map[string]map[string]any{
		"没有 result":           {},
		"result 是数组":          {"result": []any{}},
		"只有一层 result":         {"result": map[string]any{"limitTimes": 3, "recheckTimes": 1}},
		"内层是数组":               {"result": map[string]any{"result": []any{}}},
		"内层是空的":               {"result": map[string]any{"result": map[string]any{}}},
		"缺 limitTimes":        {"result": map[string]any{"result": map[string]any{"recheckTimes": 1}}},
		"缺 recheckTimes":      {"result": map[string]any{"result": map[string]any{"limitTimes": 3}}},
		"limitTimes 是 null":   {"result": map[string]any{"result": map[string]any{"limitTimes": nil, "recheckTimes": 1}}},
		"limitTimes 是小数":      {"result": map[string]any{"result": map[string]any{"limitTimes": 3.5, "recheckTimes": 1}}},
		"limitTimes 是乱码":      {"result": map[string]any{"result": map[string]any{"limitTimes": "abc", "recheckTimes": 1}}},
		"limitTimes 是布尔":      {"result": map[string]any{"result": map[string]any{"limitTimes": true, "recheckTimes": 1}}},
		"limitTimes 小于 -1":    {"result": map[string]any{"result": map[string]any{"limitTimes": -2, "recheckTimes": 1}}},
		"recheckTimes 是负数":    {"result": map[string]any{"result": map[string]any{"limitTimes": 3, "recheckTimes": -1}}},
		"recheckTimes 是 19 位": {"result": map[string]any{"result": map[string]any{"limitTimes": 3, "recheckTimes": json.Number("1234567890123456789")}}},
		"recheckTimes 带空格":    {"result": map[string]any{"result": map[string]any{"limitTimes": 3, "recheckTimes": " 1"}}},
	} {
		if _, err := ParseReapplyLimits(envelope); !errors.Is(err, ErrAttQueryResponse) {
			t.Errorf("%s：该报响应格式错误，实际 %v", name, err)
		}
	}
}
