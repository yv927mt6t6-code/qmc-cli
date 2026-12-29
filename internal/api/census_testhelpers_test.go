package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// NewAttendanceClientForBase 用指定的 API 根地址造客户端；测试里把域名指到 httptest。
func NewAttendanceClientForBase(base, referer, token string, timeout time.Duration) *AttendanceClient {
	normalized := token
	if token != "" && !strings.HasPrefix(strings.ToLower(token), "bearer ") {
		normalized = "Bearer " + token
	}
	client := NewAttendanceClient(referer, normalized, timeout)
	client.base = base
	return client
}

// 测试密钥：与协议密钥格式一致（16 个大写字母），各用例统一注入。
const testAESKey = "TESTKEYABCDEFGHI"

// stubAESKey 把会话密钥生成换成固定值，用完恢复。
func stubAESKey(t *testing.T) {
	t.Helper()
	previous := newAESKey
	newAESKey = func() (string, error) { return testAESKey, nil }
	t.Cleanup(func() { newAESKey = previous })
}

// readEncryptedRequest 从请求体读出 {"bodyData":"..."} 并用测试密钥解密。
func readEncryptedRequest(request *http.Request) (string, map[string]any, error) {
	data, err := io.ReadAll(request.Body)
	if err != nil {
		return "", nil, fmt.Errorf("读请求体失败: %w", err)
	}
	defer request.Body.Close()
	var wrapper struct {
		BodyData string `json:"bodyData"`
	}
	if err := json.Unmarshal(data, &wrapper); err != nil {
		return "", nil, fmt.Errorf("请求不是合法 JSON: %w", err)
	}
	plain, err := decryptBody(wrapper.BodyData, testAESKey)
	if err != nil {
		return "", nil, err
	}
	return testAESKey, plain, nil
}

// encryptedResponse 用给定 AES 密钥加密一个响应。
func encryptedResponse(aesKey string, payload map[string]any) string {
	body, err := encryptBody(payload, aesKey)
	if err != nil {
		return ""
	}
	return body
}

// TestCensusMonthUserRoundTrip 起本地服务端，走真实加密请求与解密响应：
// 验证路径、请求参数与响应解析。
func TestCensusMonthUserRoundTrip(t *testing.T) {
	stubAESKey(t)
	var gotPath string
	var gotMonth any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		gotPath = request.URL.Path
		aesKey, payload, err := readEncryptedRequest(request)
		if err != nil {
			t.Errorf("解密请求失败：%v", err)
			http.Error(writer, "bad", 400)
			return
		}
		gotMonth = payload["month"]
		body := encryptedResponse(aesKey, map[string]any{
			"success": true,
			"result":  map[string]any{"late": 1, "avgTimes": 7.5},
		})
		_, _ = writer.Write([]byte(body))
	}))
	defer server.Close()
	client := NewAttendanceClientForBase(server.URL, "", "token", time.Second)
	result, err := client.CensusMonthUser(t.Context(), "2026-12")
	if err != nil {
		t.Fatalf("CensusMonthUser: %v", err)
	}
	if gotPath != CensusMonthUserPath {
		t.Errorf("路径 = %q，应为 %q", gotPath, CensusMonthUserPath)
	}
	if gotMonth != "2026-12" {
		t.Errorf("month 参数 = %v", gotMonth)
	}
	payload, _ := result["result"].(map[string]any)
	summary, ok := ParseCensusSummary(payload)
	if !ok {
		t.Fatal("该能解析出汇总")
	}
	if summary.LateTimes == nil || *summary.LateTimes != 1 {
		t.Errorf("迟到次数不对：%v", summary.LateTimes)
	}
	if summary.AvgHours == nil || *summary.AvgHours != 7.5 {
		t.Errorf("平均工时不对：%v", summary.AvgHours)
	}
}

func TestCensusMonthEvRoundTrip(t *testing.T) {
	stubAESKey(t)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != CensusMonthEvPath {
			t.Errorf("路径 = %q", request.URL.Path)
		}
		aesKey, payload, err := readEncryptedRequest(request)
		if err != nil {
			http.Error(writer, "bad", 400)
			return
		}
		if payload["month"] != "2026-01" {
			t.Errorf("month 参数 = %v", payload["month"])
		}
		body := encryptedResponse(aesKey, map[string]any{
			"success": true,
			"result":  []any{[]any{censusDay("2026-01-01", censusNode("one", 1, ClockLate))}},
		})
		_, _ = writer.Write([]byte(body))
	}))
	defer server.Close()
	client := NewAttendanceClientForBase(server.URL, "", "token", time.Second)
	groups, err := client.CensusMonthEv(t.Context(), "2026-01")
	if err != nil {
		t.Fatalf("CensusMonthEv: %v", err)
	}
	details, stats := ParseCensusDetails(groups, "2026-01", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	if len(details) != 1 || stats == nil || stats.LateDays != 1 {
		t.Errorf("明细解析不对：%+v", details)
	}
}

// 业务失败（success=false）要透出服务端 message。
func TestCensusBusinessError(t *testing.T) {
	stubAESKey(t)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		aesKey, _, err := readEncryptedRequest(request)
		if err != nil {
			http.Error(writer, "bad", 400)
			return
		}
		body := encryptedResponse(aesKey, map[string]any{"success": false, "message": "token 失效"})
		_, _ = writer.Write([]byte(body))
	}))
	defer server.Close()
	client := NewAttendanceClientForBase(server.URL, "", "token", time.Second)
	if _, err := client.CensusMonthUser(t.Context(), "2026-12"); err == nil || !strings.Contains(err.Error(), "token 失效") {
		t.Errorf("业务失败该透出 message，实际 %v", err)
	}
}
