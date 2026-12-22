package api

import (
	"testing"
)

func TestParseProfileAndRecords(t *testing.T) {
	info := map[string]any{
		"realname": "张三", "username": "张三", "departName": "技术部",
		"groupName": "示例考勤组", "comName": nil, "companyId": "1001",
	}
	profile := ParseProfile(info)
	if profile.Name != "张三" || profile.Depart != "技术部" || profile.Group != "示例考勤组" {
		t.Fatalf("资料解析不对: %+v", profile)
	}
	if profile.OrgID != "1001" {
		t.Fatalf("组织 id 应来自 companyId，实际 %q", profile.OrgID)
	}
	if profile.DisplayName() != "张三" {
		t.Fatalf("displayName 不对: %s", profile.DisplayName())
	}

	state := map[string]any{"attCensusNodes": []any{
		map[string]any{"shiftType": float64(2), "shiftTypeText": "下班", "clockTime": "19:27:07",
			"normalTime": "17:30:00", "clockStateText": "正常", "clockWay": float64(0),
			"clockAddress": "示例园区", "outWork": float64(0)},
		map[string]any{"shiftType": float64(1), "shiftTypeText": "上班", "clockTime": nil,
			"normalTime": "08:30:00", "clockStateText": "未打卡"},
	}}
	records := ParseCheckinRecords(state)
	if len(records) != 2 {
		t.Fatalf("应有 2 条记录，实际 %d", len(records))
	}
	if records[0].ShiftType != 1 || records[1].ShiftType != 2 {
		t.Fatalf("记录应按场次排序: %+v", records)
	}
	if records[0].Clocked {
		t.Fatal("未签到的记录 clocked 应为 false")
	}
	if records[0].State != "未签到" {
		t.Fatalf("服务端的「未打卡」该转成「未签到」，实际 %q", records[0].State)
	}
	if !records[1].Clocked || records[1].Way != "地点签到" {
		t.Fatalf("下班卡记录解析不对: %+v", records[1])
	}
}

func TestParseShiftType(t *testing.T) {
	if got := parseShiftType(float64(1)); got != ShiftOnDuty {
		t.Fatalf("数字场次应解析成 %d，实际 %d", ShiftOnDuty, got)
	}
	if got := parseShiftType("2"); got != ShiftOffDuty {
		t.Fatalf("字符串场次应解析成 %d，实际 %d", ShiftOffDuty, got)
	}
	if got := parseShiftType("not-a-number"); got != 0 {
		t.Fatalf("非法场次应解析成 0，实际 %d", got)
	}
	if got := parseShiftType(nil); got != 0 {
		t.Fatalf("空场次应解析成 0，实际 %d", got)
	}
}
