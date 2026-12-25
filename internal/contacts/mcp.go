package contacts

import (
	"errors"
	"fmt"

	"qmc-attendance/internal/config"
)

// ErrMissingData 是「还没有联系人数据」时给模型看的提示：
// 告诉它下一步该做什么，而不是只报一个错误码。
var ErrMissingData = errors.New("还没有联系人数据，先让用户跑 qmc login 或 qmc contacts --refresh")

// QueryMCP 是 qmc_contacts 的查询入口：CLI 与 MCP 共用一份查询实现，
// 这里只负责把结果整理成稳定的 JSON 结构（键始终都在）。
// sync 为 nil 时不支持 refresh，refresh=true 会报错。
func QueryMCP(cfg *config.Config, params QueryParams, sync SyncFunc) (map[string]any, error) {
	payload := map[string]any{
		"mode":       "",
		"counts":     map[string]any{},
		"refreshed":  false,
		"refresh":    nil,
		"matchKind":  "",
		"department": nil,
		"matches":    []map[string]any{},
		"tree":       []map[string]any{},
		"people":     []map[string]any{},
	}
	if params.Department != "" && params.Search != "" {
		return nil, errors.New("department 与 search 不能一起用：选一个就好")
	}
	if params.Refresh {
		if sync == nil {
			return nil, errors.New("这个入口不支持刷新联系人数据")
		}
		result, err := sync(cfg)
		if err != nil {
			return nil, fmt.Errorf("刷新联系人失败: %w", err)
		}
		payload["refreshed"] = true
		payload["refresh"] = map[string]any{
			"contacts":    result.ContactCount,
			"departments": result.DepartmentCount,
			"members":     result.MemberCount,
		}
	}
	reader, err := OpenReader(cfg.EnvFile)
	if err != nil {
		if errors.Is(err, ErrNoData) {
			return nil, ErrMissingData
		}
		return nil, fmt.Errorf("打开联系人数据失败: %w", err)
	}
	defer reader.Close()
	snapshot, err := reader.Load()
	if err != nil {
		return nil, fmt.Errorf("读取联系人数据失败: %w", err)
	}
	payload["counts"] = snapshot.countsPayload()
	switch {
	case params.Department != "":
		payload["mode"] = "department"
		matches, kind := snapshot.MatchDepartments(params.Department)
		if len(matches) == 0 {
			return payload, fmt.Errorf("没有匹配 %q 的部门", params.Department)
		}
		if len(matches) > 1 {
			payload["matchKind"] = kind.String()
			candidates := []map[string]any{}
			for _, match := range matches {
				candidates = append(candidates, departmentMatchPayload(match))
			}
			payload["matches"] = candidates
			return payload, fmt.Errorf("匹配到 %d 个候选部门，请改用完整部门名或部门 id", len(matches))
		}
		match := matches[0]
		payload["matchKind"] = kind.String()
		payload["department"] = departmentMatchPayload(match)
		payload["people"] = peoplePayload(snapshot.MembersOf(match.DepartmentID, params.Recursive), params.ShowPhone)
		return payload, nil
	case params.Search != "":
		payload["mode"] = "search"
		payload["people"] = peoplePayload(snapshot.Search(params.Search), params.ShowPhone)
		return payload, nil
	default:
		payload["mode"] = "tree"
		payload["tree"] = snapshot.treePayload()
		return payload, nil
	}
}

func (snapshot *Snapshot) DirectoryPayload() map[string]any {
	return map[string]any{
		"counts": snapshot.countsPayload(),
		"tree":   snapshot.treePayload(),
		"people": peoplePayload(snapshot.People, false),
	}
}

func (snapshot *Snapshot) countsPayload() map[string]any {
	contactCount, departmentCount, memberCount := snapshot.Counts()
	return map[string]any{
		"contacts":    contactCount,
		"departments": departmentCount,
		"members":     memberCount,
	}
}

func (snapshot *Snapshot) treePayload() []map[string]any {
	tree := []map[string]any{}
	for _, node := range snapshot.Tree() {
		tree = append(tree, departmentNodePayload(node))
	}
	return tree
}

// departmentNodePayload 把树节点转成 JSON；键名与 CLI 的 --json 一致。
func departmentNodePayload(node DepartmentNode) map[string]any {
	children := []map[string]any{}
	for _, child := range node.Children {
		children = append(children, departmentNodePayload(child))
	}
	return map[string]any{
		"id":          node.DepartmentID,
		"name":        node.DepartmentName,
		"parentId":    node.ParentID,
		"path":        node.Path,
		"directCount": node.DirectCount,
		"totalCount":  node.TotalCount,
		"children":    children,
	}
}

// departmentMatchPayload 把命中的部门转成 JSON。
func departmentMatchPayload(match DepartmentMatch) map[string]any {
	return map[string]any{
		"id":          match.DepartmentID,
		"name":        match.DepartmentName,
		"path":        match.Path,
		"directCount": match.DirectCount,
		"totalCount":  match.TotalCount,
	}
}

// peoplePayload 把人转成 JSON：手机号默认打码，showPhone 为真才给完整的。
func peoplePayload(people []Person, showPhone bool) []map[string]any {
	result := []map[string]any{}
	for _, person := range people {
		phone := person.PhoneNumber
		if !showPhone {
			phone = MaskPhone(phone)
		}
		departments := []map[string]any{}
		for _, item := range person.Departments {
			departments = append(departments, map[string]any{
				"id":   item.DepartmentID,
				"name": item.DepartmentName,
			})
		}
		result = append(result, map[string]any{
			"id":          person.ContactID,
			"userName":    person.UserName,
			"contactName": person.ContactName,
			"phone":       phone,
			"departments": departments,
		})
	}
	return result
}
