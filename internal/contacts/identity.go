package contacts

import (
	"errors"
	"strings"
)

// Identity 标识「同一账号 + 同一组织」这一份通讯录缓存的归属。
//
// 账号只存摘要（config.AccountKey 已经是哈希），组织存服务端给的组织 id。
// 两者缺一不可：缺账号会串到别人的缓存，缺组织会把别的组织的基线当成自己的。
// 身份不明时一律拒绝写基线、算差异、清号码，宁可不做事也不能做错事。
type Identity struct {
	// Account 是账号摘要，不含手机号、token 等凭据原文。
	Account string
	// OrgID 是组织 id，取自服务端返回的部门树根节点。
	OrgID string
}

// Known 报告这份身份是否足够定位一份缓存。
func (i Identity) Known() bool {
	return strings.TrimSpace(i.Account) != "" && strings.TrimSpace(i.OrgID) != ""
}

// ErrUnknownIdentity 表示身份不明：拒绝写基线、算差异与清理号码。
var ErrUnknownIdentity = errors.New("通讯录身份不明（缺账号或组织），拒绝写基线、算差异与清理号码")

// ErrEmptyDirectory 表示这一轮同步回来的通讯录是空的：分页没取完、
// 接口异常或权限被收回都可能造成这种结果。它不是「通讯录真的空了」，
// 所以绝不能拿它去覆盖上一轮可信的基线，更不能据此清号码。
var ErrEmptyDirectory = errors.New("这一轮通讯录为空，判定为异常结果，拒绝覆盖已有数据")

// orgIDOf 从部门树里认组织：整棵树的根节点就是组织。
//
// 同步器不拿配置里的组织 id 当真值 —— 服务端这一轮返回的树才是这一轮的组织。
// 根不唯一或根本没有根都算身份不明，调用方据此拒绝落库。
func orgIDOf(departments []Department) string {
	roots := []string{}
	for _, department := range departments {
		if strings.TrimSpace(department.DepartmentID) == "" {
			continue
		}
		if strings.TrimSpace(department.ParentID) != "" {
			continue
		}
		roots = append(roots, department.DepartmentID)
	}
	if len(roots) != 1 {
		return ""
	}
	return roots[0]
}

var errIncomplete = errors.New("通讯录成员或部门关系不完整，保留原缓存")

// 身份、成员和树必须能相互核对，绝不静默丢弃缺损的成员。
func validateDirectory(id Identity, people []Contact, tree []Department, links map[string][]Membership) (Identity, error) {
	if len(people) == 0 {
		return id, ErrEmptyDirectory
	}
	root := orgIDOf(tree)
	if id.OrgID == "" {
		id.OrgID = root
	}
	if !id.Known() || id.OrgID != root {
		return id, ErrUnknownIdentity
	}
	parents := make(map[string]string, len(tree))
	for _, d := range tree {
		if _, ok := parents[d.DepartmentID]; ok || strings.TrimSpace(d.DepartmentID) == "" {
			return id, errIncomplete
		}
		parents[d.DepartmentID] = d.ParentID
	}
	connected := map[string]bool{root: true}
	for node := range parents {
		path := map[string]bool{}
		for !connected[node] {
			parent, ok := parents[node]
			if !ok || path[node] {
				return id, errIncomplete
			}
			path[node] = true
			node = parent
		}
		for n := range path {
			connected[n] = true
		}
	}
	known := make(map[string]bool, len(people))
	for _, p := range people {
		if strings.TrimSpace(p.ContactID) == "" || known[p.ContactID] {
			return id, errIncomplete
		}
		known[p.ContactID] = true
	}
	for person, ms := range links {
		if !known[person] {
			return id, errIncomplete
		}
		seen := map[string]bool{}
		for _, m := range ms {
			if !connected[m.DepartmentID] || seen[m.DepartmentID] {
				return id, errIncomplete
			}
			seen[m.DepartmentID] = true
		}
	}
	return id, nil
}
