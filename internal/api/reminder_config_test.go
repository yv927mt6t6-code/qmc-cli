package api

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// 路径、空请求体与四个前端读过的键都要对；其它键原样进 Extra。
func TestFetchReminderConfigRoundTrip(t *testing.T) {
	stub := &attQueryStub{body: `{"success":true,"result":{"workReminderTime":"08:30","workReminderTimeDesc":"上班前 10 分钟",` +
		`"offDutyReminderTime":"18:00","offDutyReminderTimeDesc":"下班后 5 分钟","unknownKey":"示例值"}}`}
	server := stub.start(t)
	client := NewAttendanceClientForBase(server.URL, "", "token", time.Second)
	reminder, err := client.FetchReminderConfig(t.Context())
	if err != nil {
		t.Fatalf("FetchReminderConfig: %v", err)
	}
	if len(stub.paths) != 1 || stub.paths[0] != ReminderConfigPath {
		t.Fatalf("路径 = %v，应为 %q", stub.paths, ReminderConfigPath)
	}
	if len(stub.payloads[0]) != 0 {
		t.Errorf("请求体应为空对象，实际 %v", stub.payloads[0])
	}
	if reminder.WorkReminderTime != "08:30" || reminder.WorkReminderTimeDesc != "上班前 10 分钟" ||
		reminder.OffDutyReminderTime != "18:00" || reminder.OffDutyReminderTimeDesc != "下班后 5 分钟" {
		t.Errorf("四个键解析不对：%+v", reminder)
	}
	if len(reminder.Extra) != 1 || reminder.Extra[0].Key != "unknownKey" || reminder.Extra[0].Value != "示例值" {
		t.Errorf("未核实的键应原样进 Extra：%+v", reminder.Extra)
	}
}

// result 为 null 时按「未设置」处理（前端就是这么处理的）。
func TestParseReminderConfigNullResult(t *testing.T) {
	reminder, err := ParseReminderConfig(map[string]any{"success": true, "result": nil})
	if err != nil {
		t.Fatalf("ParseReminderConfig: %v", err)
	}
	if reminder.WorkReminderTime != "" || reminder.OffDutyReminderTimeDesc != "" || len(reminder.Extra) != 0 {
		t.Errorf("null 应解析成空配置：%+v", reminder)
	}
}

// 值统一脱敏；嵌套结构只留占位。
func TestParseReminderConfigMasksValues(t *testing.T) {
	reminder, err := ParseReminderConfig(map[string]any{
		"success": true,
		"result": map[string]any{
			"workReminderTimeDesc": "联系 13800001111",
			"other":                json.Number("1234567890123456789"),
			"nested":               map[string]any{"userId": "private-test-secret"},
		},
	})
	if err != nil {
		t.Fatalf("ParseReminderConfig: %v", err)
	}
	if reminder.WorkReminderTimeDesc != "联系 138****1111" {
		t.Errorf("手机号应打码：%q", reminder.WorkReminderTimeDesc)
	}
	values := map[string]string{}
	for _, field := range reminder.Extra {
		values[field.Key] = field.Value
	}
	if values["other"] != oaHidden {
		t.Errorf("19 位编号应整体隐藏：%q", values["other"])
	}
	if values["nested"] != attUnverifiedStructure {
		t.Errorf("嵌套结构只该留占位：%q", values["nested"])
	}
}

// result 缺失或形状没核实过 —— 按响应格式错误处理。
func TestParseReminderConfigRejectsUnverifiedShapes(t *testing.T) {
	for name, envelope := range map[string]map[string]any{
		"没有 result":   {},
		"result 是数组":  {"result": []any{}},
		"result 是字符串": {"result": "示例"},
		"result 是数字":  {"result": json.Number("1")},
		"result 是布尔":  {"result": true},
	} {
		if _, err := ParseReminderConfig(envelope); !errors.Is(err, ErrAttQueryResponse) {
			t.Errorf("%s：该报响应格式错误，实际 %v", name, err)
		}
	}
}
