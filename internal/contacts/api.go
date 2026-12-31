package contacts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"qmc-attendance/internal/api"
)

// ChildDepartPath returns direct child departments for a department id.
const ChildDepartPath = "/mobile/api/address-book/v3/child-depart"

// OrgUsersPath returns the account's visible organization members.
const OrgUsersPath = "/mobile/api/address-book/v3/org-users"

// UserDetailPath returns one person's detail from the read-only address book.
const UserDetailPath = "/mobile/api/address-book/v3/user-detail"

// Contact is one entry from the contact list endpoint.
type Contact struct {
	ContactID   string
	UserName    string
	ContactName string
	PhoneNumber string
	HeadPhoto   string
	Relation    int64
	Source      int64
	Mute        bool
	Pinned      int64
	EncryptFlag bool
}

// UserDetail is one person's full detail returned by the user-detail endpoint.
type UserDetail struct {
	UserID      string
	UserName    string
	Phone       string
	HidePhone   string
	PhoneNumber string
	LoginID     string
	Email       string
	Position    string
	OrgID       string
	OrgName     string
	EncryptFlag bool
}

// Department is one node from the read-only department tree.
type Department struct {
	DepartmentID   string
	ParentID       string
	DepartmentName string
}

// DepartmentUser is one direct member of a department.
type DepartmentUser struct {
	UserID         string
	UserName       string
	DepartmentID   string
	DepartmentName string
}

type sealedPoster interface {
	PostSeal(ctx context.Context, path string, plain string) ([]byte, error)
}

type sealedGetter interface {
	GetSeal(ctx context.Context, path string) ([]byte, error)
}

func decodeDirectory(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return fmt.Errorf("通讯录响应包含多余数据")
	}
	return nil
}

// FetchOrgUsers downloads the full organization member response.
func FetchOrgUsers(ctx context.Context, poster sealedPoster, orgID string, phone string) ([]Contact, error) {
	payload := map[string]any{"phone": phone, "orgId": orgID}
	data, err := postPayload(ctx, poster, OrgUsersPath, payload)
	if err != nil {
		return nil, fmt.Errorf("获取组织成员失败: %w", err)
	}
	return parseContacts(data)
}

// OrgSelfUser is the login account itself inside the org-users response.
// That response also drives the contact directory, and its data[].userId
// values are the only directory-wide identifier list this tool sees.
type OrgSelfUser struct {
	UserID   string
	UserName string
}

// FindSelfByPhone 在 org-users 的成员列表里按登录手机号精确找本人。
// 手机号与 userId 都按服务端原样比较，不脱敏、不截断。命中必须唯一：
// 零个或多个候选都返回 false，由调用方保持沉默，绝不猜一个 id。
func FindSelfByPhone(people []Contact, phone string) (OrgSelfUser, bool) {
	needle := strings.TrimSpace(phone)
	if needle == "" {
		return OrgSelfUser{}, false
	}
	matches := []OrgSelfUser{}
	for _, person := range people {
		if person.ContactID == "" || strings.TrimSpace(person.PhoneNumber) != needle {
			continue
		}
		matches = append(matches, OrgSelfUser{UserID: person.ContactID, UserName: person.UserName})
	}
	if len(matches) != 1 {
		return OrgSelfUser{}, false
	}
	return matches[0], true
}

// parseContacts accepts both the historical string-code wrapper and the
// numeric-code wrapper to avoid guessing at one transient response shape.
func parseContacts(data []byte) ([]Contact, error) {
	var wrapper struct {
		HasNext bool
		Total   *int
		Success *bool
		Code    any              `json:"code"`
		Data    []map[string]any `json:"data"`
	}
	if err := decodeDirectory(data, &wrapper); err != nil || wrapper.Data == nil {
		return nil, fmt.Errorf("联系人响应解析失败")
	}
	if wrapper.Code == nil || !successCode(wrapper.Code) || wrapper.HasNext || wrapper.Success != nil && !*wrapper.Success || wrapper.Total != nil && len(wrapper.Data) != *wrapper.Total {
		return nil, fmt.Errorf("联系人接口返回失败")
	}
	result := make([]Contact, 0, len(wrapper.Data))
	for _, item := range wrapper.Data {
		contact := Contact{
			ContactID:   directoryID(item["userId"]),
			UserName:    text(item["userName"]),
			ContactName: text(item["contactName"]),
			PhoneNumber: text(item["phoneNumber"]),
			HeadPhoto:   text(item["headPhoto"]),
			Relation:    number(item["relation"]),
			Source:      number(item["source"]),
			Mute:        truthy(item["mute"]),
			Pinned:      number(item["pinned"]),
			EncryptFlag: truthy(item["encryptFlag"]),
		}
		if contact.ContactID == "" {
			return nil, fmt.Errorf("通讯录条目缺少有效标识")
		}
		result = append(result, contact)
	}
	return result, nil
}

// FetchChildDepartments walks one node of the department tree. The endpoint
// takes a GET query rather than an encrypted POST body, and it answers with
// both the direct child departments and the direct members of the node.
func FetchChildDepartments(ctx context.Context, getter sealedGetter, parentID string) ([]Department, []DepartmentUser, error) {
	if parentID == "" {
		return nil, nil, fmt.Errorf("部门 id 为空")
	}
	data, err := getter.GetSeal(ctx, ChildDepartPath+"?deptId="+url.QueryEscape(parentID))
	if err != nil {
		return nil, nil, fmt.Errorf("获取部门列表失败: %w", err)
	}
	var wrapper struct {
		HasNext bool
		Success *bool
		Code    any `json:"code"`
		Data    *struct {
			HasNext        bool
			DepartmentList []map[string]any `json:"departmentList"`
			DepartUserList struct {
				UserList []map[string]any `json:"userList"`
				Total    *int
				HasNext  bool `json:"hasNext"`
			} `json:"departUserList"`
		} `json:"data"`
	}
	if err := decodeDirectory(data, &wrapper); err != nil {
		return nil, nil, fmt.Errorf("部门响应解析失败")
	}
	if wrapper.Code == nil || !successCode(wrapper.Code) || wrapper.HasNext || wrapper.Success != nil && !*wrapper.Success {
		return nil, nil, fmt.Errorf("部门接口返回失败")
	}
	if wrapper.Data == nil {
		return nil, nil, fmt.Errorf("部门响应缺少数据")
	}
	if page := wrapper.Data.DepartUserList; wrapper.Data.HasNext || page.HasNext || page.UserList == nil || wrapper.Data.DepartmentList == nil || page.Total != nil && len(page.UserList) != *page.Total {
		return nil, nil, fmt.Errorf("部门接口返回未完成的成员分页")
	}
	departments := make([]Department, 0, len(wrapper.Data.DepartmentList))
	for _, item := range wrapper.Data.DepartmentList {
		department := Department{
			DepartmentID:   directoryID(item["id"]),
			ParentID:       parentID,
			DepartmentName: text(item["departmentName"]),
		}
		if department.DepartmentID == "" {
			return nil, nil, fmt.Errorf("通讯录条目缺少有效标识")
		}
		departments = append(departments, department)
	}
	members := make([]DepartmentUser, 0, len(wrapper.Data.DepartUserList.UserList))
	for _, item := range wrapper.Data.DepartUserList.UserList {
		member := DepartmentUser{
			UserID:         directoryID(item["userId"]),
			UserName:       text(item["userName"]),
			DepartmentID:   parentID,
			DepartmentName: text(item["departmentName"]),
		}
		if member.UserID == "" {
			return nil, nil, fmt.Errorf("通讯录条目缺少有效标识")
		}
		members = append(members, member)
	}
	return departments, members, nil
}

func postPayload(ctx context.Context, poster sealedPoster, path string, payload map[string]any) ([]byte, error) {
	plain, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("序列化请求体失败: %w", err)
	}
	return poster.PostSeal(ctx, path, string(plain))
}

// FetchUserDetail calls the read-only user-detail endpoint for one contact id.
func FetchUserDetail(ctx context.Context, poster sealedPoster, contactID string, orgID string, ownContactID string) (*UserDetail, error) {
	payload := map[string]any{
		"businessId": api.AttendanceAppID,
		"contactId":  contactID,
		"orgId":      orgID,
		// pageType 是密信 App 请求明文里必带的一项：缺了它，19 位纯数字的
		// contactId 一律被服务端判成非法请求（HTTP 500），32 位 hex 的 id 才容忍缺省。
		// 实测带 "1" 与 "2" 都能返回 200，这里按 App 的口径固定用 "1"。
		"pageType": "1",
		"userId":   ownContactID,
	}
	data, err := postPayload(ctx, poster, UserDetailPath, payload)
	if err != nil {
		return nil, fmt.Errorf("获取联系人详情失败: %w", err)
	}
	return parseUserDetail(data)
}

var ErrDetailForbidden = errors.New("联系人详情接口返回 code 403")

// parseUserDetail extracts the phone fields from the user-detail response.
func parseUserDetail(data []byte) (*UserDetail, error) {
	var wrapper struct {
		Success bool `json:"success"`
		Code    int  `json:"code"`
		Data    struct {
			UserID      string `json:"userId"`
			UserName    string `json:"userName"`
			Phone       string `json:"phone"`
			HidePhone   string `json:"hidePhone"`
			PhoneNumber string `json:"phoneNumber"`
			LoginID     string `json:"loginId"`
			Email       string `json:"email"`
			Position    string `json:"position"`
			OrgID       string `json:"orgId"`
			OrgName     string `json:"orgName"`
			EncryptFlag bool   `json:"encryptFlag"`
		} `json:"data"`
	}
	if err := decodeDirectory(data, &wrapper); err != nil {
		return nil, fmt.Errorf("联系人详情解析失败")
	}
	if wrapper.Code == 403 {
		return nil, ErrDetailForbidden
	}
	if !wrapper.Success || wrapper.Code != 200 {
		return nil, fmt.Errorf("联系人详情接口返回 code %d", wrapper.Code)
	}
	d := wrapper.Data
	return &UserDetail{
		UserID:      d.UserID,
		UserName:    d.UserName,
		Phone:       d.Phone,
		HidePhone:   d.HidePhone,
		PhoneNumber: d.PhoneNumber,
		LoginID:     d.LoginID,
		Email:       d.Email,
		Position:    d.Position,
		OrgID:       d.OrgID,
		OrgName:     d.OrgName,
		EncryptFlag: d.EncryptFlag,
	}, nil
}

func directoryID(v any) string {
	switch id := v.(type) {
	case string:
		if strings.TrimSpace(id) == id {
			return id
		}
	case json.Number:
		if strings.Trim(id.String(), "0123456789") == "" {
			return id.String()
		}
	}
	return ""
}

// Matches 要求人员标识匹配。已知组织时也必须返回同一组织。
func (d *UserDetail) Matches(id, org string) bool {
	return d != nil && strings.TrimSpace(id) != "" && d.UserID == id && (org == "" || d.OrgID == org)
}
