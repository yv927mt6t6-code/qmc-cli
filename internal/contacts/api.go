package contacts

import (
	"encoding/json"
	"fmt"
)

// ListPath is the read-only App contact endpoint. It is a parameterless GET.
const ListPath = "/mobile/im-account/v1/contact/list"

// ChildDepartPath returns child departments for a department id.
const ChildDepartPath = "/mobile/api/address-book/v3/child-depart"

// DepartmentUsersPath returns users for a department id with pagination.
const DepartmentUsersPath = "/mobile/api/address-book/v3/depart-users"

// PageSize is the department-user page size used by the App.
const PageSize = 100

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

// DepartmentUser is one member of a department subtree.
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

// FetchContacts downloads the full friend contact response.
func FetchContacts(poster sealedPoster) ([]Contact, error) {
	data, err := poster.PostSeal(ListPath, "")
	if err != nil {
		return nil, fmt.Errorf("获取联系人列表失败: %w", err)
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
			ContactID:   text(item["contactId"]),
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

// FetchChildDepartments walks one node of the department tree.
func FetchChildDepartments(poster sealedPoster, parentID string) ([]Department, []DepartmentUser, error) {
	payload := map[string]any{"deptId": parentID}
	data, err := postPayload(poster, ChildDepartPath, payload)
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
		return nil, nil, fmt.Errorf("部门接口返回未完成的用户分页")
	}
	departments := make([]Department, 0, len(wrapper.Data.DepartmentList))
	for _, item := range wrapper.Data.DepartmentList {
		department := Department{
			DepartmentID:   text(item["departId"]),
			ParentID:       parentID,
			DepartmentName: text(item["departmentName"]),
		}
		if department.DepartmentID == "" {
			continue
		}
		departments = append(departments, department)
	}
	users := make([]DepartmentUser, 0)
	for _, item := range wrapper.Data.DepartUserList.UserList {
		user := DepartmentUser{
			UserID:         text(item["userId"]),
			UserName:       text(item["userName"]),
			DepartmentID:   text(item["deptId"]),
			DepartmentName: text(item["deptName"]),
		}
		if user.UserID == "" {
			continue
		}
		users = append(users, user)
	}
	return departments, users, nil
}

// FetchDepartmentUsers downloads every page of a department member list.
func FetchDepartmentUsers(poster sealedPoster, departmentID string) ([]DepartmentUser, error) {
	users := make([]DepartmentUser, 0, 128)
	for page := 1; ; page++ {
		payload := map[string]any{
			"deptId":   departmentID,
			"pageNum":  page,
			"pageSize": PageSize,
		}
		data, err := postPayload(poster, DepartmentUsersPath, payload)
		if err != nil {
			return nil, fmt.Errorf("获取部门成员失败: %w", err)
		}
		var wrapper struct {
			Data struct {
				UserList []map[string]any `json:"userList"`
				HasNext  bool             `json:"hasNext"`
			} `json:"data"`
		}
		if err := json.Unmarshal(data, &wrapper); err != nil {
			return nil, fmt.Errorf("部门成员响应解析失败: %s", preview(data))
		}
		for _, item := range wrapper.Data.UserList {
			user := DepartmentUser{
				UserID:         text(item["userId"]),
				UserName:       text(item["userName"]),
				DepartmentID:   departmentID,
				DepartmentName: text(item["deptName"]),
			}
			if user.UserID != "" {
				users = append(users, user)
			}
		}
		if !wrapper.Data.HasNext {
			break
		}
	}
	return users, nil
}

func postPayload(poster sealedPoster, path string, payload map[string]any) ([]byte, error) {
	plain, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("序列化请求体失败: %w", err)
	}
	return poster.PostSeal(path, string(plain))
}
