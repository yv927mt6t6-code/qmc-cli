package api

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

func privacyQueryClient(t *testing.T, result string) *AttendanceClient {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	stub := &attQueryStub{body: `{"success":true,"result":` + result + `}`}
	return NewAttendanceClientForBase(stub.start(t).URL, "", "fixture", time.Second)
}

// 对比解码后的全部键和值，避免转义字符或私有值换个键名就绕过检查。
func TestAttQueryJSONOnlyExposesVerifiedFields(t *testing.T) {
	const private = `"employeeId":1234567890123456789,"realName":"张三","accessToken\u001b":"示例值","pAssWord":"示例口令"`
	apps, err := privacyQueryClient(t, `[{`+private+`}]`).FetchApplications(t.Context(), "2026-12-30")
	if err != nil {
		t.Fatal(err)
	}
	reminder, err := privacyQueryClient(t, `{"workReminderTime":"08:30",`+private+`}`).FetchReminderConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name        string
		value, want any
	}{
		{"申请", apps, []any{map[string]any{"hiddenFields": float64(4)}}},
		{"提醒", reminder, map[string]any{"workReminderTime": "08:30", "hiddenFields": float64(4)}},
	} {
		data, err := json.Marshal(test.value)
		if err != nil {
			t.Fatal(err)
		}
		var got any
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s JSON 只能包含公开字段与隐藏计数，得到 %s", test.name, data)
		}
	}
}

func TestApplicationsRejectMixedNestedFields(t *testing.T) {
	for _, nested := range []string{`{"name":"张三"}`, `[{"name":"张三"}]`} {
		client := privacyQueryClient(t, `["示例申请",{"id":1,"extra":`+nested+`}]`)
		items, err := client.FetchApplications(t.Context(), "2026-12-30")
		if !errors.Is(err, ErrAttQueryResponse) || len(items) != 0 {
			t.Errorf("含嵌套字段应拒绝整份结果，得到 %d 条，错误 %v", len(items), err)
		}
	}
}
