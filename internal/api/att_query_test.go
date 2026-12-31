package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// attQueryStub 是考勤只读查询的本地桩：记录收到的路径与请求体，按给定状态码与明文 JSON 回包。
type attQueryStub struct {
	paths    []string
	payloads []map[string]any
	status   int
	body     string
}

// start 起一个回环桩。响应明文用 json.RawMessage 原样加密，
// 这样用例可以给出任意形状（包括非法信封），不必迁就 map[string]any。
func (stub *attQueryStub) start(t *testing.T) *httptest.Server {
	t.Helper()
	stubAESKey(t)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		aesKey, payload, err := readEncryptedRequest(request)
		if err != nil {
			t.Errorf("解密请求失败：%v", err)
			http.Error(writer, "bad", http.StatusBadRequest)
			return
		}
		stub.paths = append(stub.paths, request.URL.Path)
		stub.payloads = append(stub.payloads, payload)
		if stub.status != 0 && stub.status != http.StatusOK {
			writer.WriteHeader(stub.status)
			_, _ = writer.Write([]byte("private-test-secret"))
			return
		}
		body, err := encryptBody(json.RawMessage(stub.body), aesKey)
		if err != nil {
			t.Errorf("加密响应失败：%v", err)
			return
		}
		_, _ = writer.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func (stub *attQueryStub) hits() int { return len(stub.paths) }

// 信封必须能确认成功：success 与 code 至少一个，且不许有失败信号。
func TestAttEnvelopeErrorIsStrict(t *testing.T) {
	for _, item := range []struct {
		name     string
		envelope map[string]any
		want     error
		code     int
	}{
		{name: "只有 success", envelope: map[string]any{"success": true}},
		{name: "code 200", envelope: map[string]any{"code": json.Number("200")}},
		{name: "code 0", envelope: map[string]any{"code": json.Number("0")}},
		{name: "code 数字串", envelope: map[string]any{"code": "200"}},
		{name: "两者都给且都成功", envelope: map[string]any{"success": true, "code": json.Number("200")}},
		{name: "空信封", envelope: map[string]any{}, want: ErrAttQueryResponse},
		{name: "success 不是布尔", envelope: map[string]any{"success": "true"}, want: ErrAttQueryResponse},
		{name: "code 不是数字", envelope: map[string]any{"code": "abc"}, want: ErrAttQueryResponse},
		{name: "code 是小数", envelope: map[string]any{"code": json.Number("200.5")}, want: ErrAttQueryResponse},
		{name: "success 为假", envelope: map[string]any{"success": false}, code: -1},
		{name: "success 为假但 code 200", envelope: map[string]any{"success": false, "code": json.Number("200")}, code: -1},
		{name: "success 为真但 code 500", envelope: map[string]any{"success": true, "code": json.Number("500")}, code: 500},
	} {
		err := attEnvelopeError(item.envelope)
		switch {
		case item.want != nil:
			if !errors.Is(err, item.want) {
				t.Errorf("%s：该报 %v，实际 %v", item.name, item.want, err)
			}
		case item.code != 0:
			var rejected *attQueryRejected
			if !errors.As(err, &rejected) {
				t.Errorf("%s：该按「接口未确认成功」处理，实际 %v", item.name, err)
				continue
			}
			if item.code > 0 && rejected.code != item.code {
				t.Errorf("%s：状态码该是 %d，实际 %d", item.name, item.code, rejected.code)
			}
		default:
			if err != nil {
				t.Errorf("%s：该通过，实际 %v", item.name, err)
			}
		}
	}
}

// 业务失败与状态码不对时，报错是受控文案：不回显服务端的 message 与响应体。
func TestAttQueryFailureMessagesAreControlled(t *testing.T) {
	for _, item := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{name: "业务失败", body: `{"success":false,"message":"private-test-secret"}`, want: "未确认成功"},
		{name: "状态码 500", status: http.StatusInternalServerError, want: "请求失败（500）"},
		{name: "状态码 401", status: http.StatusUnauthorized, want: "授权失败"},
		{name: "状态码 429", status: http.StatusTooManyRequests, want: "过于频繁"},
		{name: "响应不是 JSON", body: `"private-test-secret"`, want: "响应格式错误"},
	} {
		stub := &attQueryStub{status: item.status, body: item.body}
		server := stub.start(t)
		client := NewAttendanceClientForBase(server.URL, "", "token", time.Second)
		_, err := client.FetchReapplyLimits(t.Context())
		if err == nil || !strings.Contains(err.Error(), item.want) {
			t.Errorf("%s：该报 %q，实际 %v", item.name, item.want, err)
		}
		if strings.Contains(err.Error(), "private-test-secret") {
			t.Errorf("%s：报错回显了服务端内容：%v", item.name, err)
		}
		if stub.hits() != 1 {
			t.Errorf("%s：只该发一次请求，实际 %d 次", item.name, stub.hits())
		}
	}
}

// 单次查询：不重试，也不跟随重定向。
func TestAttQuerySendsExactlyOneRequest(t *testing.T) {
	stub := &attQueryStub{status: http.StatusFound, body: `{"success":true}`}
	server := stub.start(t)
	client := NewAttendanceClientForBase(server.URL, "", "token", time.Second)
	if _, err := client.FetchReminderConfig(t.Context()); err == nil {
		t.Fatal("302 该按失败处理")
	}
	if stub.hits() != 1 {
		t.Errorf("不该跟随重定向或重试，实际请求 %d 次", stub.hits())
	}
}

// 19 位编号不能先被 float64 存一遍：通用提取按 json.Number 的原样文本输出。
func TestAttScalarTextKeepsLargeNumbersExact(t *testing.T) {
	const identifier = "1234567890123456789"
	text, ok := attScalarText(json.Number(identifier))
	if !ok || text != identifier {
		t.Fatalf("19 位编号应原样保留，实际 %q（ok=%v）", text, ok)
	}
	if _, ok := attScalarText([]any{"嵌套"}); ok {
		t.Error("结构化的值不该被当成标量")
	}
}

// 通用字段提取：标量脱敏、嵌套留占位、null 跳过、键升序。
func TestAttGenericFields(t *testing.T) {
	fields := attGenericFields(map[string]any{
		"title":   "补卡申请 13800001111",
		"id":      json.Number("1234567890123456789"),
		"enabled": true,
		"empty":   nil,
		"nested":  map[string]any{"userId": "private-test-secret"},
		"list":    []any{"private-test-secret"},
	})
	var keys []string
	for _, field := range fields {
		keys = append(keys, field.Key)
	}
	if strings.Join(keys, ",") != "enabled,id,list,nested,title" {
		t.Fatalf("键应升序且跳过 null，实际 %v", keys)
	}
	values := map[string]string{}
	for _, field := range fields {
		values[field.Key] = field.Value
	}
	if values["title"] != "补卡申请 138****1111" {
		t.Errorf("手机号应打码：%q", values["title"])
	}
	if values["id"] != oaHidden || strings.Contains(values["id"], "e+") {
		t.Errorf("19 位编号应整体隐藏且不出现浮点写法：%q", values["id"])
	}
	if values["enabled"] != "true" {
		t.Errorf("布尔值应转成文本：%q", values["enabled"])
	}
	if values["nested"] != attUnverifiedStructure || values["list"] != attUnverifiedStructure {
		t.Errorf("嵌套结构只该留占位：%q / %q", values["nested"], values["list"])
	}
	for _, field := range fields {
		if strings.Contains(field.Value, "private-test-secret") {
			t.Errorf("字段 %s 泄露了敏感内容", field.Key)
		}
	}
}
