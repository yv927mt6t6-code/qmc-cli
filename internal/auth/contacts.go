package auth

import (
	"context"
	"fmt"
	"strings"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

// contactsSync is injectable so login tests never touch network or files.
var contactsSync = func(ctx context.Context, cfg *config.Config, ticket string) (contacts.SyncResult, error) {
	return contacts.LoginSync(ctx, cfg, ticket, func() (contacts.Fetcher, error) {
		return contactFetcher(cfg, ticket)
	})
}

var contactFetcher = func(cfg *config.Config, ticket string) (contacts.Fetcher, error) {
	client, err := api.NewSealClient(cfg.Phone, ticket, cfg.AppID, cfg.OrgID, loginTimeout)
	if err != nil {
		return nil, fmt.Errorf("创建联系人客户端失败: %w", err)
	}
	return newSealContactFetcher(client, cfg.Phone), nil
}

type sealContactFetcher struct {
	client  *api.SealClient
	loginID string
}

func newSealContactFetcher(client *api.SealClient, loginID string) *sealContactFetcher {
	return &sealContactFetcher{client: client, loginID: loginID}
}

func (f *sealContactFetcher) Contacts(ctx context.Context) ([]contacts.Contact, []contacts.Department, map[string][]contacts.Membership, error) {
	orgs, err := f.client.FetchOrgInfo(ctx, map[string]any{"businessId": api.AttendanceAppID, "phone": f.loginID})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("获取组织信息失败: %w", err)
	}
	if len(orgs) == 0 {
		return nil, nil, nil, fmt.Errorf("缺少主组织，终止通讯录刷新")
	}
	org, ok := api.MainOrg(orgs)
	if !ok || org.OrgID == "" {
		return nil, nil, nil, fmt.Errorf("缺少主组织，终止通讯录刷新")
	}
	list, err := contacts.FetchOrgUsers(ctx, f.client, org.OrgID, f.loginID)
	if err != nil {
		return nil, nil, nil, err
	}
	departments, memberships, err := fetchDepartmentTree(ctx, org, f.client)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, contact := range list {
		if len(memberships[contact.ContactID]) > 0 {
			continue
		}
		memberships[contact.ContactID] = append(memberships[contact.ContactID], contacts.Membership{
			DepartmentID:   org.OrgID,
			DepartmentName: org.OrgName,
		})
	}
	return list, departments, memberships, nil
}

// selfRecognizer 决定登录后能不能可靠认出本人联系人 id。
// 生产实现拉一次 org-users、按登录手机号找本人；测试里换成假的，不许联网。
var selfRecognizer = func(ctx context.Context, cfg *config.Config, ticket string, client *api.SealClient) (contacts.OrgSelfUser, error) {
	return recognizeSelf(ctx, cfg, client)
}

// recognizeSelf 用 org-users 的成员列表按登录手机号认出本人。
// 纯 token（无手机号）或候选不唯一时返回 ErrSelfUnknown，
// 由调用方保持沉默，绝不猜一个 id 写进配置。
func recognizeSelf(ctx context.Context, cfg *config.Config, client *api.SealClient) (contacts.OrgSelfUser, error) {
	if strings.TrimSpace(cfg.Phone) == "" {
		return contacts.OrgSelfUser{}, ErrSelfUnknown
	}
	list, err := contacts.FetchOrgUsers(ctx, client, cfg.OrgID, cfg.Phone)
	if err != nil {
		return contacts.OrgSelfUser{}, err
	}
	self, ok := contacts.FindSelfByPhone(list, cfg.Phone)
	if !ok {
		return contacts.OrgSelfUser{}, ErrSelfUnknown
	}
	return self, nil
}

// fetchDepartmentTree starts from the account's organization and walks every
// direct child returned by the read-only address-book endpoints. Each node
// answers with its child departments and its own direct members, so the
// membership table is built from the same tree. A person can sit in several
// departments, so every direct membership is kept instead of overwriting.
func fetchDepartmentTree(ctx context.Context, org api.OrgInfo, getter interface {
	GetSeal(context.Context, string) ([]byte, error)
}) ([]contacts.Department, map[string][]contacts.Membership, error) {
	memberships := map[string][]contacts.Membership{}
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
		children, members, err := contacts.FetchChildDepartments(ctx, getter, current.DepartmentID)
		if err != nil {
			return nil, nil, err
		}
		departments = append(departments, children...)
		for _, member := range members {
			memberships[member.UserID] = append(memberships[member.UserID], contacts.Membership{
				DepartmentID:   current.DepartmentID,
				DepartmentName: current.DepartmentName,
			})
		}
		queue = append(queue, children...)
	}
	return departments, memberships, nil
}

func NewContactDetails(cfg *config.Config) (contacts.FetchUserDetailFunc, error) {
	return NewContactDetailsContext(context.Background(), cfg)
}

func NewContactDetailsContext(ctx context.Context, cfg *config.Config) (contacts.FetchUserDetailFunc, error) {
	ticket, err := LoginForContactDetails(ctx, cfg)
	if err != nil {
		return nil, err
	}
	client, err := api.NewSealClient(cfg.Phone, ticket, cfg.AppID, cfg.OrgID, loginTimeout)
	if err != nil {
		return nil, err
	}
	return func(contactID string) (*contacts.UserDetail, error) {
		return contacts.FetchUserDetail(ctx, client, contactID, cfg.OrgID, cfg.OwnContactID)
	}, nil
}
