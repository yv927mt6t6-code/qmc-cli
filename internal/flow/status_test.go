package flow

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"qmc-attendance/internal/workday"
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

// statusState 生成一份今天的考勤状态：clocked 为真表示该场次已签。
func statusStateWith(clockedOnDuty, clockedOffDuty bool) map[string]any {
	state := statusState(clockedOnDuty)
	offDutyClock := ""
	if clockedOffDuty {
		offDutyClock = "18:00:00"
	}
	state["attCensusNodes"].([]any)[1].(map[string]any)["clockTime"] = offDutyClock
	return state
}

// status 的今日提示要跟着工作日判定走：
// 休息日且服务端没有未签场次时说不需要签到；工作日照旧。
func TestEnrichStatusAtFollowsWorkdayCheck(t *testing.T) {
	cfg := newStatusConfig("org-0001", "示例科技", "")
	state := statusStateWith(true, true)
	now := time.Date(2026, 12, 21, 8, 20, 0, 0, time.UTC)

	rest := EnrichStatusAt(cfg, state, nil, now, func(*config.Config, time.Time) (bool, string) {
		return false, "节假日（示例节日）"
	})
	if rest.Summary.NeedCheckin || len(rest.Summary.MissingShifts) != 0 {
		t.Fatalf("休息日不该再提示要签到: %+v", rest.Summary)
	}
	if rest.Summary.Text != "今日为节假日（示例节日），不需要签到。" {
		t.Fatalf("休息日提示不对: %q", rest.Summary.Text)
	}

	working := EnrichStatusAt(cfg, state, nil, now, func(*config.Config, time.Time) (bool, string) {
		return true, "工作日"
	})
	if working.Summary.NeedCheckin || working.Summary.Text != "今日已全部完成。" {
		t.Fatalf("工作日提示不该变: %+v", working.Summary)
	}

	// 没给判定函数时退回只看记录，与 EnrichStatus 一致。
	plain := EnrichStatusAt(cfg, state, nil, now, nil)
	if plain.Summary.Text != working.Summary.Text {
		t.Fatalf("不判定工作日时应与 EnrichStatus 一致: %+v", plain.Summary)
	}
}

// 服务端在节假日仍下发未签场次（公司节假日排班）时：不能劝用户不签，
// 要如实说明并保留未签场次。
func TestEnrichStatusAtKeepsPendingShiftsOnRestDay(t *testing.T) {
	cfg := newStatusConfig("org-0001", "示例科技", "")
	state := statusStateWith(true, false)
	now := time.Date(2026, 12, 21, 8, 20, 0, 0, time.UTC)

	enriched := EnrichStatusAt(cfg, state, nil, now, func(*config.Config, time.Time) (bool, string) {
		return false, "节假日（示例节日）"
	})
	if !enriched.Summary.NeedCheckin {
		t.Fatalf("有未签场次时 need_checkin 应为 true: %+v", enriched.Summary)
	}
	if strings.Join(enriched.Summary.MissingShifts, "、") != "下班" {
		t.Fatalf("未签场次不该被抹掉: %+v", enriched.Summary)
	}
	if !strings.Contains(enriched.Summary.Text, "仍有未签场次（下班）") {
		t.Fatalf("应说明仍有未签场次: %q", enriched.Summary.Text)
	}
	if strings.Contains(enriched.Summary.Text, "不需要签到") {
		t.Fatalf("不该劝用户不签: %q", enriched.Summary.Text)
	}
}

// 服务端一条记录都没返回时：不能说「已全部完成」，只说今天暂无打卡记录。
func TestEnrichStatusAtReportsNoRecords(t *testing.T) {
	cfg := newStatusConfig("org-0001", "示例科技", "")
	state := map[string]any{"userInfo": map[string]any{"realname": "张三"}}
	now := time.Date(2026, 12, 21, 8, 20, 0, 0, time.UTC)

	working := EnrichStatusAt(cfg, state, nil, now, func(*config.Config, time.Time) (bool, string) {
		return true, "工作日"
	})
	if working.Summary.Text != "今日暂无打卡记录。" {
		t.Fatalf("零记录的提示不对: %q", working.Summary.Text)
	}
	if strings.Contains(working.Summary.Text, "已全部完成") {
		t.Fatalf("零记录时不能说已全部完成: %q", working.Summary.Text)
	}
	if working.Summary.NeedCheckin {
		t.Fatalf("零记录时不该断言需要签到: %+v", working.Summary)
	}

	// 休息日且零记录：服务端没数据，不能断言「不需要签到」，也不能说「已全部完成」。
	// 零记录的中性摘要优先于休息日摘要。
	rest := EnrichStatusAt(cfg, state, nil, now, func(*config.Config, time.Time) (bool, string) {
		return false, "节假日（示例节日）"
	})
	if rest.Summary.NeedCheckin || rest.Summary.Text != "今日暂无打卡记录。" {
		t.Fatalf("休息日零记录应给中性摘要: %+v", rest.Summary)
	}
	if strings.Contains(rest.Summary.Text, "不需要签到") {
		t.Fatalf("零记录时不该断言不需要签到: %q", rest.Summary.Text)
	}
	if len(rest.Summary.MissingShifts) != 0 {
		t.Fatalf("零记录时不该有未签场次: %+v", rest.Summary)
	}
}

// 判定函数用真实的 workday.CheckAt：没有密钥时走本地兜底，不联网。
func TestEnrichStatusAtUsesLocalWorkdayFallback(t *testing.T) {
	t.Setenv("QMC_LOG_DIR", t.TempDir())
	cfg := newStatusConfig("org-0001", "示例科技", "")
	state := statusStateWith(true, true)
	saturday := time.Date(2026, 12, 19, 8, 20, 0, 0, time.FixedZone("test", 8*3600))

	rest := EnrichStatusAt(cfg, state, nil, saturday, workday.CheckAt)
	if rest.Summary.NeedCheckin || !strings.Contains(rest.Summary.Text, "不需要签到") {
		t.Fatalf("周六应按休息日提示: %+v", rest.Summary)
	}
	working := EnrichStatusAt(cfg, state, nil, saturday.AddDate(0, 0, 2), workday.CheckAt)
	if working.Summary.NeedCheckin || working.Summary.Text != "今日已全部完成。" {
		t.Fatalf("周一应照旧按记录判断: %+v", working.Summary)
	}
	// 服务端还有未签场次时，周一与周六都按记录提示，不改结论。
	pending := statusStateWith(true, false)
	pendingWeek := EnrichStatusAt(cfg, pending, nil, saturday.AddDate(0, 0, 2), workday.CheckAt)
	if !pendingWeek.Summary.NeedCheckin || pendingWeek.Summary.Text != "今日还需要签到（下班未签）。" {
		t.Fatalf("工作日的未签提示不该变: %+v", pendingWeek.Summary)
	}
}

// 工作日与休息日 × 零记录 / 有未签 / 全签完，六种组合各有唯一且自洽的结论：
// 零记录一律给中性摘要，既不说「已全部完成」，也不说「不需要签到」。
func TestEnrichStatusAtBranchMatrix(t *testing.T) {
	cfg := newStatusConfig("org-0001", "示例科技", "")
	now := time.Date(2026, 12, 21, 8, 20, 0, 0, time.UTC)
	zero := map[string]any{"userInfo": map[string]any{"realname": "张三"}}
	pending := statusStateWith(true, false)
	done := statusStateWith(true, true)
	working := func(*config.Config, time.Time) (bool, string) { return true, "工作日" }
	resting := func(*config.Config, time.Time) (bool, string) { return false, "节假日（示例节日）" }

	cases := []struct {
		name      string
		state     map[string]any
		check     StatusWorkdayFunc
		wantText  string
		wantNeed  bool
		wantSlots []string
	}{
		{"工作日零记录", zero, working, "今日暂无打卡记录。", false, []string{}},
		{"工作日有未签", pending, working, "今日还需要签到（下班未签）。", true, []string{"下班"}},
		{"工作日全签完", done, working, "今日已全部完成。", false, []string{}},
		{"休息日零记录", zero, resting, "今日暂无打卡记录。", false, []string{}},
		{"休息日有未签", pending, resting, "今日为节假日（示例节日），考勤组仍有未签场次（下班），如需签到请自行确认。", true, []string{"下班"}},
		{"休息日全签完", done, resting, "今日为节假日（示例节日），不需要签到。", false, []string{}},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			enriched := EnrichStatusAt(cfg, item.state, nil, now, item.check)
			if enriched.Summary.Text != item.wantText {
				t.Fatalf("提示不对: %q（期望 %q）", enriched.Summary.Text, item.wantText)
			}
			if enriched.Summary.NeedCheckin != item.wantNeed {
				t.Fatalf("need_checkin 不对: %+v", enriched.Summary)
			}
			if strings.Join(enriched.Summary.MissingShifts, "、") != strings.Join(item.wantSlots, "、") {
				t.Fatalf("未签场次不对: %+v", enriched.Summary)
			}
			// 零记录与「已全部完成」互斥，「不需要签到」不能出现在零记录上。
			if item.name == "工作日零记录" || item.name == "休息日零记录" {
				if strings.Contains(enriched.Summary.Text, "已全部完成") ||
					strings.Contains(enriched.Summary.Text, "不需要签到") {
					t.Fatalf("零记录时不该下结论: %q", enriched.Summary.Text)
				}
			}
		})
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
