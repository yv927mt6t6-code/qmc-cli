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
	list, err := contacts.FetchContacts(sealedGetterAdapter{client: f.client})
	if err != nil {
		return nil, nil, nil, err
	}
	departments, memberships, err := f.fetchDepartmentTree()
	if err != nil {
		return nil, nil, nil, err
	}
	return list, departments, memberships, nil
}

// fetchDepartmentTree starts from the account's current department and walks
// every child returned by the read-only address-book endpoints.
func (f *sealContactFetcher) fetchDepartmentTree() ([]contacts.Department, map[string]contacts.Membership, error) {
	orgs, err := f.client.FetchOrgInfo(map[string]any{"businessId": api.AttendanceAppID, "phone": f.loginID})
	if err != nil {
		return nil, nil, fmt.Errorf("获取组织信息失败: %w", err)
	}
	if len(orgs) == 0 {
		return []contacts.Department{}, map[string]contacts.Membership{}, nil
	}
	org, ok := api.MainOrg(orgs)
	if !ok || org.DepartmentID == "" {
		return []contacts.Department{}, map[string]contacts.Membership{}, nil
	}
	memberships := map[string]contacts.Membership{}
	departments := []contacts.Department{{
		DepartmentID:   org.DepartmentID,
		ParentID:       "",
		DepartmentName: org.DepartmentName,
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
		children, directUsers, err := contacts.FetchChildDepartments(sealedPosterAdapter{client: f.client}, current.DepartmentID)
		if err != nil {
			return nil, nil, err
		}
		departments = append(departments, children...)
		for _, user := range directUsers {
			if _, exists := memberships[user.UserID]; !exists {
				memberships[user.UserID] = contacts.Membership{
					DepartmentID:   current.DepartmentID,
					DepartmentName: current.DepartmentName,
				}
			}
		}
		for _, child := range children {
			users, err := contacts.FetchDepartmentUsers(sealedPosterAdapter{client: f.client}, child.DepartmentID)
			if err != nil {
				return nil, nil, err
			}
			for _, user := range users {
				if _, exists := memberships[user.UserID]; !exists {
					memberships[user.UserID] = contacts.Membership{
						DepartmentID:   child.DepartmentID,
						DepartmentName: child.DepartmentName,
					}
				}
			}
		}
		queue = append(queue, children...)
	}
	return departments, memberships, nil
}
