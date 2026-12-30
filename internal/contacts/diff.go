package contacts

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// 差异的类型：人员、部门归属与部门结构。
const (
	DiffPersonAdded = "person_added"
	DiffPersonLeft  = "person_left"
	DiffMembership  = "membership_changed"
	DiffDepartments = "departments_changed"
)

// diffKindText 给出差异类型的中文说法。
var diffKindText = map[string]string{
	DiffPersonAdded: "新增人员",
	DiffPersonLeft:  "移出通讯录",
	DiffMembership:  "部门归属变化",
	DiffDepartments: "组织结构变化",
}

// 归属和部门树采用同一格式，只有结构差异需要父节点。
type membershipRef = departmentRef

// 兼容手机号充当显示名或标识的目录。摘要保留可比较性，不复制原号码。
func safeLabel(text string) string {
	digits := 0
	for _, r := range text {
		if unicode.IsDigit(r) {
			digits++
		}
	}
	if digits >= 7 && (digits <= 15 || digits != len(text)) {
		digest := sha256.Sum256([]byte(text))
		return fmt.Sprintf("已隐藏-%x", digest[:6])
	}
	return text
}

// departmentRef 是差异记录里的一个部门节点：只存 id、父 id 与名字。
type departmentRef struct {
	ID       string `json:"id"`
	ParentID string `json:"parentId,omitempty"`
	Name     string `json:"name"`
}

// membershipRefs 把一轮同步的部门关系转成差异记录用的紧凑形式。
func membershipRefs(list []Membership) []membershipRef {
	result := make([]membershipRef, 0, len(list))
	for _, item := range list {
		result = append(result, membershipRef{ID: item.DepartmentID, Name: item.DepartmentName})
	}
	return result
}

// departmentRefs 把一轮同步的部门树转成差异记录用的紧凑形式。
func departmentRefs(list []snapshotDepartment) []departmentRef {
	result := make([]departmentRef, 0, len(list))
	for _, item := range list {
		result = append(result, departmentRef{ID: item.DepartmentID, ParentID: item.ParentID, Name: item.DepartmentName})
	}
	return result
}

// decodeMemberships 读回一条人员的部门归属。
func decodeMemberships(text string) ([]Membership, error) {
	var refs []membershipRef
	if err := json.Unmarshal([]byte(text), &refs); err != nil || refs == nil {
		return nil, errIncomplete
	}
	result := make([]Membership, 0, len(refs))
	for _, ref := range refs {
		result = append(result, Membership{DepartmentID: ref.ID, DepartmentName: ref.Name})
	}
	return result, nil
}

func treeText(nodes []departmentRef) string {
	names := make([]string, 0, len(nodes))
	for _, node := range nodes {
		names = append(names, fmt.Sprintf("%s[%s，父级 %s]", node.Name, node.ID, node.ParentID))
	}
	return strings.Join(names, "、")
}

// DiffItem 是一条差异：新旧两边都只写 id、名字与部门归属，不含手机号。
type DiffItem struct {
	Kind        string          `json:"kind"`
	SubjectID   string          `json:"subjectId"`
	DisplayName string          `json:"displayName,omitempty"`
	Before      []membershipRef `json:"before,omitempty"`
	After       []membershipRef `json:"after,omitempty"`
}

// Text 把差异翻译成一行易读文本；没名字时退回 id。
func (item DiffItem) Text() string {
	kind := diffKindText[item.Kind]
	if kind == "" {
		kind = item.Kind
	}
	subject := item.DisplayName
	if subject == "" {
		subject = item.SubjectID
	}
	switch item.Kind {
	case DiffPersonAdded:
		return fmt.Sprintf("%s：%s", kind, subject)
	case DiffPersonLeft:
		return fmt.Sprintf("%s：%s", kind, subject)
	case DiffMembership:
		return fmt.Sprintf("%s：%s（%s → %s）", kind, subject,
			membershipText(item.Before), membershipText(item.After))
	case DiffDepartments:
		return fmt.Sprintf("%s：部门数量 %d → %d，%s → %s", kind, len(item.Before), len(item.After), treeText(item.Before), treeText(item.After))
	default:
		return kind
	}
}

// Diff 是相邻两轮完整同步之间的全部差异。
type Diff struct {
	Baseline   bool       `json:"baseline"`
	FromRunID  int64      `json:"fromRunId"`
	ToRunID    int64      `json:"toRunId"`
	FinishedAt string     `json:"finishedAt"`
	Items      []DiffItem `json:"items"`
}

// Text 把差异整理成一份易读文本；基线轮没有可比较的上一轮。
func (diff Diff) Text() string {
	if diff.Baseline {
		return "首次同步：本轮已建基线，暂无上一轮可比。"
	}
	if len(diff.Items) == 0 {
		return "与上一轮相比没有变化。"
	}
	lines := []string{fmt.Sprintf("与上一轮相比 %d 条变化：", len(diff.Items))}
	for _, item := range diff.Items {
		lines = append(lines, "  "+item.Text())
	}
	return strings.Join(lines, "\n")
}

// membershipText 把部门归属写成「a、b」的文本。
func membershipText(refs []membershipRef) string {
	if len(refs) == 0 {
		return "未归属"
	}
	names := make([]string, 0, len(refs))
	for _, ref := range refs {
		name := ref.Name
		if name == "" {
			name = ref.ID
		}
		names = append(names, name)
	}
	return strings.Join(names, "、")
}

// compareSnapshots 比较相邻两轮快照。它只认「同一个人在同一组织里的
// 部门归属变化」：移出通讯录的人不做离职推断，只是这一轮里没有他。
func compareSnapshots(previous, current *snapshot) []DiffItem {
	items := []DiffItem{}
	if previous == nil || current == nil {
		return items
	}
	before := personMap(previous.People)
	after := personMap(current.People)

	for _, person := range current.People {
		_, existed := before[person.ContactID]
		if !existed {
			items = append(items, DiffItem{
				Kind:        DiffPersonAdded,
				SubjectID:   person.ContactID,
				DisplayName: person.DisplayName,
				After:       membershipRefs(person.Departments),
			})
			continue
		}
		if membershipChanged(before[person.ContactID], person.Departments) {
			items = append(items, DiffItem{
				Kind:        DiffMembership,
				SubjectID:   person.ContactID,
				DisplayName: person.DisplayName,
				Before:      membershipRefs(before[person.ContactID]),
				After:       membershipRefs(person.Departments),
			})
		}
	}
	for _, person := range previous.People {
		if _, exists := after[person.ContactID]; exists {
			continue
		}
		items = append(items, DiffItem{
			Kind:        DiffPersonLeft,
			SubjectID:   person.ContactID,
			DisplayName: person.DisplayName,
			Before:      membershipRefs(person.Departments),
		})
	}
	if departmentChanged(previous.Departments, current.Departments) {
		items = append(items, DiffItem{
			Kind:      DiffDepartments,
			SubjectID: "org-tree",
			Before:    departmentRefs(previous.Departments),
			After:     departmentRefs(current.Departments),
		})
	}
	sortDiffItems(items)
	return items
}

// personMap 把快照里的人按 id 建索引。
func personMap(people []snapshotPerson) map[string][]Membership {
	result := make(map[string][]Membership, len(people))
	for _, person := range people {
		result[person.ContactID] = person.Departments
	}
	return result
}

// membershipChanged 报告一个人的部门归属是否变了（含增、减、换部门）。
func membershipChanged(before, after []Membership) bool {
	beforeSet := map[string]string{}
	for _, item := range before {
		beforeSet[item.DepartmentID] = item.DepartmentName
	}
	afterSet := map[string]string{}
	for _, item := range after {
		afterSet[item.DepartmentID] = item.DepartmentName
	}
	if len(beforeSet) != len(afterSet) {
		return true
	}
	for id, name := range afterSet {
		if old, ok := beforeSet[id]; !ok || old != name {
			return true
		}
	}
	return false
}

// departmentChanged 报告部门结构是否变了：节点增减、父子关系或名字变化都算。
func departmentChanged(before, after []snapshotDepartment) bool {
	if len(before) != len(after) {
		return true
	}
	beforeMap := map[string]snapshotDepartment{}
	for _, department := range before {
		beforeMap[department.DepartmentID] = department
	}
	for _, department := range after {
		previous, exists := beforeMap[department.DepartmentID]
		if !exists || previous.ParentID != department.ParentID || previous.DepartmentName != department.DepartmentName {
			return true
		}
	}
	return false
}

// sortDiffItems 给差异排序：新增在前，然后是部门变化、归属变化、移出，
// 同类型里按显示名与 id 排，保证输出稳定。
func sortDiffItems(items []DiffItem) {
	rank := map[string]int{DiffPersonAdded: 0, DiffMembership: 1, DiffPersonLeft: 2, DiffDepartments: 3}
	sort.SliceStable(items, func(left, right int) bool {
		leftRank, rightRank := rank[items[left].Kind], rank[items[right].Kind]
		if leftRank != rightRank {
			return leftRank < rightRank
		}
		leftName, rightName := items[left].DisplayName, items[right].DisplayName
		if leftName != rightName {
			return leftName < rightName
		}
		return items[left].SubjectID < items[right].SubjectID
	})
}
