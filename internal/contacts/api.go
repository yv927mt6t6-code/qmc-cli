package contacts

import (
	"encoding/json"
	"fmt"
	"net/url"
)

// ChildDepartPath returns direct child departments for a department id.
const ChildDepartPath = "/mobile/api/address-book/v3/child-depart"

// OrgUsersPath returns the account's visible organization members.
const OrgUsersPath = "/mobile/api/address-book/v3/org-users"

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
	PostSeal(path string, plain string) ([]byte, error)
}

type sealedGetter interface {
	GetSeal(path string) ([]byte, error)
}

// FetchOrgUsers downloads the full organization member response.
func FetchOrgUsers(poster sealedPoster, orgID string, phone string) ([]Contact, error) {
	payload := map[string]any{"phone": phone, "orgId": orgID}
	data, err := postPayload(poster, OrgUsersPath, payload)
	if err != nil {
		return nil, fmt.Errorf("获取组织成员失败: %w", err)
	}
	return parseContacts(data)
}

// parseContacts accepts both the historical string-code wrapper and the
// numeric-code wrapper to avoid guessing at one transient response shape.
func parseContacts(data []byte) ([]Contact, error) {
	var wrapper struct {
		Code any              `json:"code"`
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(data, &wrapper); err != nil || wrapper.Data == nil {
		return nil, fmt.Errorf("联系人响应解析失败: %s", preview(data))
	}
	if !successCode(wrapper.Code) {
		return nil, fmt.Errorf("联系人接口返回 code %v", wrapper.Code)
	}
	result := make([]Contact, 0, len(wrapper.Data))
	for _, item := range wrapper.Data {
		contact := Contact{
			ContactID:   text(item["userId"]),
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
			continue
		}
		result = append(result, contact)
	}
	return result, nil
}

// FetchChildDepartments walks one node of the department tree. The endpoint
// takes a GET query rather than an encrypted POST body, and it answers with
// both the direct child departments and the direct members of the node.
func FetchChildDepartments(getter sealedGetter, parentID string) ([]Department, []DepartmentUser, error) {
	if parentID == "" {
		return nil, nil, fmt.Errorf("部门 id 为空")
	}
	data, err := getter.GetSeal(ChildDepartPath + "?deptId=" + url.QueryEscape(parentID))
	if err != nil {
		return nil, nil, fmt.Errorf("获取部门列表失败: %w", err)
	}
	var wrapper struct {
		Data struct {
			DepartmentList []map[string]any `json:"departmentList"`
			DepartUserList struct {
				UserList []map[string]any `json:"userList"`
				HasNext  bool             `json:"hasNext"`
			} `json:"departUserList"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &wrapper); err != nil {
		return nil, nil, fmt.Errorf("部门响应解析失败: %s", preview(data))
	}
	if wrapper.Data.DepartUserList.HasNext {
		return nil, nil, fmt.Errorf("部门接口返回未完成的成员分页")
	}
	departments := make([]Department, 0, len(wrapper.Data.DepartmentList))
	for _, item := range wrapper.Data.DepartmentList {
		department := Department{
			DepartmentID:   text(item["id"]),
			ParentID:       parentID,
			DepartmentName: text(item["departmentName"]),
		}
		if department.DepartmentID == "" {
			continue
		}
		departments = append(departments, department)
	}
	members := make([]DepartmentUser, 0, len(wrapper.Data.DepartUserList.UserList))
	for _, item := range wrapper.Data.DepartUserList.UserList {
		member := DepartmentUser{
			UserID:         text(item["userId"]),
			UserName:       text(item["userName"]),
			DepartmentID:   parentID,
			DepartmentName: text(item["departmentName"]),
		}
		if member.UserID == "" {
			continue
		}
		members = append(members, member)
	}
	return departments, members, nil
}

func postPayload(poster sealedPoster, path string, payload map[string]any) ([]byte, error) {
	plain, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("序列化请求体失败: %w", err)
	}
	return poster.PostSeal(path, string(plain))
}
