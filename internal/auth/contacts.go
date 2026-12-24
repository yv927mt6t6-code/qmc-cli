package auth

import (
	"fmt"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

type sealedGetterAdapter struct {
	client *api.SealClient
}

func (a sealedGetterAdapter) GetSeal(path string) ([]byte, error) {
	return a.client.GetSeal(path)
}

// contactsSync is injectable so login tests never touch network or files.
var contactsSync = func(cfg *config.Config, ticket string) error {
	return contacts.LoginSync(cfg, ticket, func() (contacts.Fetcher, error) {
		client, err := api.NewSealClient(cfg.Phone, ticket, cfg.AppID, cfg.OrgID, loginTimeout)
		if err != nil {
			return nil, fmt.Errorf("创建联系人客户端失败: %w", err)
		}
		return newSealContactFetcher(client, cfg.Phone), nil
	})
}

type sealContactFetcher struct {
	client  *api.SealClient
	loginID string
}

func newSealContactFetcher(client *api.SealClient, loginID string) *sealContactFetcher {
	return &sealContactFetcher{client: client, loginID: loginID}
}

func (f *sealContactFetcher) Contacts() ([]contacts.Contact, []contacts.Department, map[string]contacts.Membership, error) {
	orgs, err := f.client.FetchOrgInfo(map[string]any{"businessId": api.AttendanceAppID, "phone": f.loginID})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("获取组织信息失败: %w", err)
	}
	if len(orgs) == 0 {
		return []contacts.Contact{}, []contacts.Department{}, map[string]contacts.Membership{}, nil
	}
	org, ok := api.MainOrg(orgs)
	if !ok || org.OrgID == "" {
		return []contacts.Contact{}, []contacts.Department{}, map[string]contacts.Membership{}, nil
	}
	list, err := contacts.FetchOrgUsers(sealedPosterAdapter{client: f.client}, org.OrgID, f.loginID)
	if err != nil {
		return nil, nil, nil, err
	}
	departments, memberships := f.fetchDepartmentTree(org)
	if len(memberships) == 0 && len(departments) > 0 {
		for _, contact := range list {
			memberships[contact.ContactID] = contacts.Membership{
				DepartmentID:   departments[0].DepartmentID,
				DepartmentName: departments[0].DepartmentName,
			}
		}
	}
	return list, departments, memberships, nil
}

// fetchDepartmentTree starts from the account's organization and walks every
// direct child returned by the read-only address-book endpoints. The org-user
// endpoint supplies all members without department fields, so every contact is
// assigned to the organization root until a reliable per-department endpoint
// becomes available.
func (f *sealContactFetcher) fetchDepartmentTree(org api.OrgInfo) ([]contacts.Department, map[string]contacts.Membership) {
	memberships := map[string]contacts.Membership{}
	departments := []contacts.Department{{
		DepartmentID:   org.OrgID,
		ParentID:       "",
		DepartmentName: org.OrgName,
	}}
	queue := []contacts.Department{departments[0]}
	visited := map[string]bool{}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if visited[current.DepartmentID] {
			continue
		}
		visited[current.DepartmentID] = true
		children, err := contacts.FetchChildDepartments(sealedGetterAdapter{client: f.client}, current.DepartmentID)
		if err != nil {
			continue
		}
		departments = append(departments, children...)
		queue = append(queue, children...)
	}
	return departments, memberships
}
