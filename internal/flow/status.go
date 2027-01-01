package flow

import (
	"fmt"
	"strings"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"qmc-attendance/internal/geo"
)

// OwnDepartmentFunc 按本人联系人 id 查本地通讯录部门归属。
// 找不到数据或没配 id 时不发请求，直接返回空。
type OwnDepartmentFunc func(ownContactID string) (contacts.Membership, bool)

// StatusEnrichment 是 status 输出共用的用户资料与今日提示。
type StatusEnrichment struct {
	Profile api.UserProfile
	Summary api.TodaySummary
}

// StatusWorkdayFunc 判断某一天要不要签到：返回是否工作日与日期类型说明。
// 与 qmc att auto 用的是同一套判定（workday.CheckAt），调用方传进来，测试才能不联网。
type StatusWorkdayFunc func(cfg *config.Config, now time.Time) (bool, string)

// EnrichStatus 补齐组织与部门信息，并按记录生成今日签到提示。
func EnrichStatus(cfg *config.Config, state map[string]any, ownDepartment OwnDepartmentFunc) StatusEnrichment {
	info := api.UserInfoOf(state)
	profile := api.ParseProfile(info)
	if profile.OrgID == "" {
		profile.OrgID = cfg.OrgID
	}
	profile.CompanyID = profile.OrgID
	if profile.Company == "" {
		profile.Company = cfg.OrgName
	}
	if profile.DepartID == "" && ownDepartment != nil {
		if department, ok := ownDepartment(cfg.OwnContactID); ok {
			profile.DepartID = department.DepartmentID
			if profile.Depart == "" {
				profile.Depart = department.DepartmentName
			}
		}
	}
	if profile.Depart == "" {
		profile.Depart = geo.StringValue(info["groupName"])
	}
	records := api.ParseCheckinRecords(state)
	return StatusEnrichment{Profile: profile, Summary: api.TodaySummaryOf(records)}
}

// EnrichStatusAt 在 EnrichStatus 的基础上按工作日判定今日提示。
//
// 判定顺序（优先级从高到低）：
//  1. 服务端今天没下发任何场次记录：一律给中性摘要「今日暂无打卡记录。」，
//     休息日也不覆盖它 —— 服务端没数据时无法判断考勤组是否排班，
//     不能断言「不需要签到」，也不能说「已全部完成」。
//  2. 工作日：按记录给结论（还有场次没签 / 已全部完成）。
//  3. 休息日（法定节假日、休息日，以及节假日接口不可用时的本地兜底）：
//     服务端确实没有未签场次才说「不需要签到」；
//     仍有未签场次（公司节假日排班）就说仍有待处理场次，由用户自己确认。
//
// now 与 workdayCheck 都由调用方给：判定要跟着同一个时刻走，测试也不依赖真实日期。
func EnrichStatusAt(cfg *config.Config, state map[string]any, ownDepartment OwnDepartmentFunc, now time.Time, workdayCheck StatusWorkdayFunc) StatusEnrichment {
	enriched := EnrichStatus(cfg, state, ownDepartment)
	records := api.ParseCheckinRecords(state)
	// 服务端一条记录都没返回：既不能说「已全部完成」，也不能替用户断言「还要签」，
	// 只如实说今天没有打卡记录；休息日的判断也不覆盖这一条。
	if len(records) == 0 {
		enriched.Summary = api.TodaySummary{NeedCheckin: false, MissingShifts: []string{}, Text: "今日暂无打卡记录。"}
		return enriched
	}
	if workdayCheck == nil {
		return enriched
	}
	isWorkday, dayType := workdayCheck(cfg, now)
	if isWorkday {
		return enriched
	}
	// 休息日：只有服务端确实没有未签场次时才可以断言「不需要签到」。
	// 公司在节假日排班（值班、客服等）时服务端仍会下发场次，这时要如实说明，
	// 不能劝用户不签。
	if len(enriched.Summary.MissingShifts) == 0 {
		enriched.Summary = restDaySummary(dayType)
		return enriched
	}
	enriched.Summary = restDayPendingSummary(dayType, enriched.Summary.MissingShifts)
	return enriched
}

// restDaySummary 是休息日的今日提示：不需要签到，未签场次不算缺口。
func restDaySummary(dayType string) api.TodaySummary {
	text := fmt.Sprintf("%s，不需要签到。", restDayPrefix(dayType))
	return api.TodaySummary{NeedCheckin: false, MissingShifts: []string{}, Text: text}
}

// restDayPendingSummary 是「节假日但考勤组仍有未签场次」的提示：
// 如实说明情况并请用户自己确认，不劝他不签。
func restDayPendingSummary(dayType string, missing []string) api.TodaySummary {
	return api.TodaySummary{
		NeedCheckin:   true,
		MissingShifts: missing,
		Text:          fmt.Sprintf("%s，考勤组仍有未签场次（%s），如需签到请自行确认。", restDayPrefix(dayType), strings.Join(missing, "、")),
	}
}

// restDayPrefix 是休息日提示的前缀，带上日期类型说明。
func restDayPrefix(dayType string) string {
	if dayType == "" {
		return "今日为非工作日"
	}
	return fmt.Sprintf("今日为%s", dayType)
}

// LocalOwnDepartment 返回一个只读本地通讯录的部门查找函数。
func LocalOwnDepartment(cfg *config.Config) OwnDepartmentFunc {
	return func(ownContactID string) (contacts.Membership, bool) {
		if strings.TrimSpace(ownContactID) == "" {
			return contacts.Membership{}, false
		}
		reader, err := contacts.OpenReader(cfg.ContactPath())
		if err != nil {
			return contacts.Membership{}, false
		}
		defer reader.Close()
		snapshot, err := reader.LoadFor(cfg)
		if err != nil {
			return contacts.Membership{}, false
		}
		for _, person := range snapshot.People {
			if person.ContactID == ownContactID && len(person.Departments) > 0 {
				return person.Departments[0], true
			}
		}
		return contacts.Membership{}, false
	}
}
