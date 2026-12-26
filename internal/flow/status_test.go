package flow

import (
	"encoding/json"
	"strings"
	"testing"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

func newStatusConfig(orgID, orgName, ownContactID string) *config.Config {
	return &config.Config{
		OrgID:        orgID,
		OrgName:      orgName,
		OwnContactID: ownContactID,
	}
}

func statusState(clockedOnDuty bool) map[string]any {
	onDutyClock := ""
	if clockedOnDuty {
		onDutyClock = "08:20:00"
	}
	return map[string]any{
		"userInfo": map[string]any{
			"realname":  "张三",
			"phone":     "13800000000",
			"groupName": "示例考勤组",
			"companyId": "org-0001",
		},
		"attCensusNodes": []any{
			map[string]any{"shiftType": float64(1), "shiftTypeText": "上班", "clockTime": onDutyClock},
			map[string]any{"shiftType": float64(2), "shiftTypeText": "下班"},
		},
	}
}

func TestEnrichStatusUsesEnvAndLocalDepartment(t *testing.T) {
	cfg := newStatusConfig("org-0001", "示例科技", "contact-self")
	state := statusState(false)
	state["userInfo"].(map[string]any)["departName"] = "接口技术部"
	enriched := EnrichStatus(cfg, state, func(ownContactID string) (contacts.Membership, bool) {
		if ownContactID != "contact-self" {
			t.Fatalf("应传自己的联系人 id，实际 %q", ownContactID)
		}
		return contacts.Membership{DepartmentID: "d-tech", DepartmentName: "技术部"}, true
	})
	profile := enriched.Profile
	if profile.Company != "示例科技" || profile.OrgID != "org-0001" || profile.CompanyID != "org-0001" {
		t.Fatalf("组织信息不对: %+v", profile)
	}
	if profile.Depart != "接口技术部" || profile.DepartID != "d-tech" {
		t.Fatalf("部门信息不对: %+v", profile)
	}
	if !enriched.Summary.NeedCheckin || strings.Join(enriched.Summary.MissingShifts, "、") != "上班、下班" {
		t.Fatalf("今日汇总不对: %+v", enriched.Summary)
	}
	if enriched.Summary.Text != "今日还需要签到（上班、下班未签）。" {
		t.Fatalf("今日提示不对: %q", enriched.Summary.Text)
	}
}

func TestEnrichStatusFallsBackWithoutOwnContactID(t *testing.T) {
	cfg := newStatusConfig("", "示例科技", "")
	state := statusState(false)
	state["userInfo"].(map[string]any)["comName"] = "接口公司"
	state["userInfo"].(map[string]any)["departName"] = "接口技术部"
	profile := EnrichStatus(cfg, state, nil).Profile
	if profile.Company != "接口公司" || profile.CompanyID != "org-0001" {
		t.Fatalf("公司退回接口值时不对: %+v", profile)
	}
	if profile.Depart != "接口技术部" || profile.DepartID != "" {
		t.Fatalf("部门退回接口值时不对: %+v", profile)
	}

	state["userInfo"].(map[string]any)["comName"] = ""
	profile = EnrichStatus(cfg, state, nil).Profile
	if profile.Company != "示例科技" {
		t.Fatalf("公司没有退回 .env 组织名: %+v", profile)
	}
}

func TestTodaySummaryScenarios(t *testing.T) {
	tests := []struct {
		name     string
		clocked  [2]bool
		missing  []string
		need     bool
		textHead string
	}{
		{name: "none", clocked: [2]bool{false, false}, missing: []string{"上班", "下班"}, need: true, textHead: "今日还需要签到"},
		{name: "partial", clocked: [2]bool{true, false}, missing: []string{"下班"}, need: true, textHead: "今日还需要签到"},
		{name: "all", clocked: [2]bool{true, true}, missing: []string{}, need: false, textHead: "今日已全部完成"},
		{name: "empty", clocked: [2]bool{}, missing: []string{}, need: false, textHead: "今日已全部完成"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var records []api.CheckinRecord
			if test.name != "empty" {
				state := statusState(test.clocked[0])
				if len(test.clocked) > 1 {
					offDutyClock := ""
					if test.clocked[1] {
						offDutyClock = "18:00:00"
					}
					state["attCensusNodes"].([]any)[1].(map[string]any)["clockTime"] = offDutyClock
				}
				records = api.ParseCheckinRecords(state)
			}
			summary := api.TodaySummaryOf(records)
			if summary.NeedCheckin != test.need {
				t.Fatalf("need_checkin 不对: %+v", summary)
			}
			if strings.Join(summary.MissingShifts, ",") != strings.Join(test.missing, ",") {
				t.Fatalf("missing_shifts 不对: %+v", summary)
			}
			if !strings.HasPrefix(summary.Text, test.textHead) {
				t.Fatalf("text 不对: %q", summary.Text)
			}
			data, err := json.Marshal(summary)
			if err != nil {
				t.Fatal(err)
			}
			if len(test.missing) == 0 && !strings.Contains(string(data), `"missing_shifts":[]`) {
				t.Fatalf("已完成时 missing_shifts 应是数组: %s", data)
			}
		})
	}
}
