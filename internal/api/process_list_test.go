package api

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// 路径、day 参数与字符串条目都要对；长数字串与手机号统一打码。
func TestFetchApplicationsRoundTrip(t *testing.T) {
	stub := &attQueryStub{body: `{"success":true,"result":["补卡申请 上班卡 审批中 13800001111","请假申请 1234567890123456789"]}`}
	server := stub.start(t)
	client := NewAttendanceClientForBase(server.URL, "", "token", time.Second)
	items, err := client.FetchApplications(t.Context(), "2026-12-30")
	if err != nil {
		t.Fatalf("FetchApplications: %v", err)
	}
	if len(stub.paths) != 1 || stub.paths[0] != ProcessListPath {
		t.Fatalf("路径 = %v，应为 %q", stub.paths, ProcessListPath)
	}
	if len(stub.payloads[0]) != 1 || stub.payloads[0]["day"] != "2026-12-30" {
		t.Errorf("请求体应只有 day，实际 %v", stub.payloads[0])
	}
	if len(items) != 2 {
		t.Fatalf("该解析出 2 条，实际 %d", len(items))
	}
	if items[0].Text != "补卡申请 上班卡 审批中 138****1111" {
		t.Errorf("手机号应打码：%q", items[0].Text)
	}
	if items[1].Text != "请假申请 "+oaHidden {
		t.Errorf("19 位编号应整体隐藏：%q", items[1].Text)
	}
	for _, item := range items {
		if strings.Contains(item.Text, "13800001111") || strings.Contains(item.Text, "1234567890123456789") {
			t.Errorf("条目泄露了原始数字串：%q", item.Text)
		}
	}
}

// 空数组是合法结果：解析成空切片，JSON 输出是 [] 而不是 null。
func TestFetchApplicationsEmptyList(t *testing.T) {
	stub := &attQueryStub{body: `{"success":true,"result":[]}`}
	server := stub.start(t)
	client := NewAttendanceClientForBase(server.URL, "", "token", time.Second)
	items, err := client.FetchApplications(t.Context(), "2026-12-30")
	if err != nil {
		t.Fatalf("FetchApplications: %v", err)
	}
	if items == nil || len(items) != 0 {
		t.Fatalf("空列表该是非 nil 的空切片，实际 %v", items)
	}
	encoded, err := json.Marshal(items)
	if err != nil || string(encoded) != "[]" {
		t.Errorf("空列表的 JSON 应是 []，实际 %s（%v）", encoded, err)
	}
}

// 条目是对象时只做通用标量提取：键名照抄，值脱敏，19 位编号不经过 float64。
func TestFetchApplicationsObjectItems(t *testing.T) {
	stub := &attQueryStub{body: `{"success":true,"result":[{"id":1234567890123456789,"title":"补卡申请","phone":"13800001111","node":{"name":"示例"}}]}`}
	server := stub.start(t)
	client := NewAttendanceClientForBase(server.URL, "", "token", time.Second)
	items, err := client.FetchApplications(t.Context(), "2026-12-30")
	if err != nil {
		t.Fatalf("FetchApplications: %v", err)
	}
	if len(items) != 1 || items[0].Text != "" || len(items[0].Fields) != 4 {
		t.Fatalf("对象条目应抽成字段：%+v", items)
	}
	values := map[string]string{}
	for _, field := range items[0].Fields {
		values[field.Key] = field.Value
	}
	if values["id"] != oaHidden {
		t.Errorf("19 位编号应整体隐藏，实际 %q", values["id"])
	}
	if values["phone"] != "138****1111" || values["title"] != "补卡申请" {
		t.Errorf("字段值不对：%v", values)
	}
	if values["node"] != attUnverifiedStructure {
		t.Errorf("嵌套结构只该留占位：%q", values["node"])
	}
	encoded, err := json.Marshal(items[0])
	if err != nil || strings.Contains(string(encoded), "e+") || strings.Contains(string(encoded), "1234567890123456789") {
		t.Errorf("JSON 输出不该出现浮点写法或原始编号：%s（%v）", encoded, err)
	}
}

// result 不是数组、条目形状没核实过 —— 一律按响应格式错误处理。
func TestParseApplicationsRejectsUnverifiedShapes(t *testing.T) {
	for name, envelope := range map[string]map[string]any{
		"没有 result":     {},
		"result 是 null": {"result": nil},
		"result 是对象":    {"result": map[string]any{"records": []any{}}},
		"result 是字符串":   {"result": "示例"},
		"result 是数字":    {"result": json.Number("1")},
		"条目是数字":         {"result": []any{json.Number("1")}},
		"条目是布尔":         {"result": []any{true}},
		"条目是数组":         {"result": []any{[]any{"示例"}}},
		"条目是 null":      {"result": []any{nil}},
		"条目是空串":         {"result": []any{"  "}},
		"条目对象全是 null":   {"result": []any{map[string]any{"a": nil}}},
		"条目对象是空的":       {"result": []any{map[string]any{}}},
		"第二条形状不对":       {"result": []any{"补卡申请", json.Number("1")}},
	} {
		if _, err := ParseApplications(envelope); !errors.Is(err, ErrAttQueryResponse) {
			t.Errorf("%s：该报响应格式错误，实际 %v", name, err)
		}
	}
}

// 日期写坏了就在发请求之前报错：一个请求都不该发出去。
func TestFetchApplicationsRejectsBadDayBeforeRequest(t *testing.T) {
	stub := &attQueryStub{body: `{"success":true,"result":[]}`}
	server := stub.start(t)
	client := NewAttendanceClientForBase(server.URL, "", "token", time.Second)
	for _, day := range []string{"", "2026-1-5", "2026-02-30", "2026-01-15x", "2026/01/15", "20260115", "2026-01-15 ", "今天"} {
		if _, err := client.FetchApplications(t.Context(), day); err == nil {
			t.Errorf("%q 该被拒绝", day)
		}
	}
	if stub.hits() != 0 {
		t.Errorf("非法日期不该发请求，实际 %d 次", stub.hits())
	}
}

func TestValidAttDay(t *testing.T) {
	for day, want := range map[string]bool{
		"2026-12-30": true,
		"2026-02-29": false,
		"2024-02-29": true,
		"2026-13-01": false,
		"2026-1-5":   false,
		"2026-01-15": true,
		"":           false,
	} {
		if got := ValidAttDay(day); got != want {
			t.Errorf("ValidAttDay(%q) = %v，应为 %v", day, got, want)
		}
	}
}
