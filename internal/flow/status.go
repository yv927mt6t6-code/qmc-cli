package flow

import (
	"strings"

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
