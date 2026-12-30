package contacts

import (
	"errors"
	"fmt"
	"strings"

	"qmc-attendance/internal/config"
)

// ErrMissingData 是「还没有联系人数据」时给模型看的提示：
// 告诉它下一步该做什么，而不是只报一个错误码。
var ErrMissingData = errors.New("还没有联系人数据，先让用户跑 qmc login 或 qmc contacts --refresh")

// ErrOwnContactIDRequired explains the extra configuration needed before a
// user-detail lookup can identify the requesting contact.
var ErrOwnContactIDRequired = errors.New("还没配置 QMC_OWN_CONTACT_ID，先在 .env 里写入登录用户自己的联系人 id")

// QueryMCP 是 qmc_contacts 的查询入口：CLI 与 MCP 共用一份查询实现，
// 这里只负责把结果整理成稳定的 JSON 结构（键始终都在）。
// sync 为 nil 时不支持 refresh，refresh=true 会报错。
func QueryMCP(cfg *config.Config, params QueryParams, sync SyncFunc) (map[string]any, error) {
	params.Search = strings.TrimSpace(params.Search)
	params.Department = strings.TrimSpace(params.Department)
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
	lookupPhone := strings.TrimSpace(params.LookupPhone)
	if lookupPhone != "" && params.Search != "" {
		return nil, errors.New("lookup_phone 与 search 不能一起用：选一个就好")
	}
	if lookupPhone != "" && params.Department != "" {
		return nil, errors.New("lookup_phone 与 department 不能一起用：选一个就好")
	}
	if params.Recursive && params.Department == "" {
		return nil, errors.New("recursive 需要指定 department")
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
	reader, err := OpenReader(cfg.ContactPath())
	if err != nil {
		if errors.Is(err, ErrNoData) {
			return nil, ErrMissingData
		}
		return nil, fmt.Errorf("打开联系人数据失败: %w", err)
	}
	defer reader.Close()
	snapshot, err := reader.LoadFor(cfg)
	if err != nil {
		return nil, fmt.Errorf("读取联系人数据失败: %w", err)
	}
	payload["counts"] = snapshot.countsPayload()
	var people []Person
	switch {
	case lookupPhone != "":
		payload["mode"] = "lookup_phone"
		payload["matchKind"] = LookupPhoneMatchKind
		people := snapshot.LookupPhone(lookupPhone)
		if len(people) == 0 {
			// 没命中不是查询失败：给一份空 people 加一句明确提示，
			// 让调用方能区分「查无此人」和「号码写错了」。
			payload["found"] = false
			payload["people"] = []map[string]any{}
			payload["hint"] = LookupPhoneMissHint
			return payload, nil
		}
		payload["found"] = true
		payload["people"] = peoplePayload(people, params.ShowPhone)
		return payload, nil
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
		people = snapshot.MembersOf(match.DepartmentID, params.Recursive)
	case params.Search != "":
		payload["mode"] = "search"
		people = snapshot.Search(params.Search)
	default:
		payload["mode"] = "tree"
		payload["tree"] = snapshot.treePayload()
		return payload, nil
	}
	if params.ShowPhone && cfg.OwnContactID != "" {
		if err := FillMissingPhones(cfg, people, params.PrepareDetails); err != nil {
			return nil, errors.New("准备手机号查询失败，请检查登录凭据")
		}
	}
	payload["people"] = peoplePayload(people, params.ShowPhone)
	return payload, nil
}

func (snapshot *Snapshot) DirectoryPayload(showPhone bool) map[string]any {
	return map[string]any{
		"counts": snapshot.countsPayload(),
		"tree":   snapshot.treePayload(),
		"people": peoplePayload(snapshot.People, showPhone),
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
