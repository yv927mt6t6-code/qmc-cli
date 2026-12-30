package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"qmc-attendance/internal/log"
	"strings"
)

// syncContacts 是个变量：测试里换成假的，单元测试不许联网。
var syncContacts = auth.SyncContacts

// syncContactsWithSelfID 整表重建并按覆盖要求维护 QMC_OWN_CONTACT_ID。
// 是变量：测试里换成假的，单元测试不许联网也不许写真实配置。
var syncContactsWithSelfID = func(cfg *config.Config, overwrite bool) (contacts.SyncResult, error) {
	return auth.SyncContactsContext(context.Background(), cfg, overwrite)
}

// RunContacts 查联系人数据：默认看部门树概览，
// --dept 看某个部门的人，--search 按关键字搜人。
// --refresh 会先重新登录并整表重建联系人数据，再执行查询。
func RunContacts(cfg *config.Config, options Options) int {
	if options.JSONOut {
		// --json 时标准输出只能有 JSON：登录与同步的过程日志改走标准错误。
		log.SetOutput(os.Stderr)
	}
	options.Search = strings.TrimSpace(options.Search)
	options.Dept = strings.TrimSpace(options.Dept)
	options.LookupPhone = strings.TrimSpace(options.LookupPhone)
	switch {
	case options.Dept != "" && options.Search != "":
		reportContactsProblem(options, "参数错误：--dept 和 --search 不能一起用。")
		return 2
	case options.LookupPhone != "" && options.Search != "":
		reportContactsProblem(options, "参数错误：--lookup-phone 和 --search 不能一起用。")
		return 2
	case options.LookupPhone != "" && options.Dept != "":
		reportContactsProblem(options, "参数错误：--lookup-phone 和 --dept 不能一起用。")
		return 2
	case options.Recursive && options.Dept == "":
		reportContactsProblem(options, "参数错误：--recursive 要配合 --dept 用。")
		return 2
	case options.SyncPhones && (options.Dept != "" || options.Search != "" || options.LookupPhone != "" || options.Refresh):
		reportContactsProblem(options, "参数错误：--sync-phones 单独运行，补齐本地已有联系人缺失的手机号。")
		return 2
	case options.OverwriteOwnID && !options.Refresh:
		reportContactsProblem(options, "参数错误：--overwrite-own-id 要配合 --refresh 用，只在整表重建后重新识别本人 id。")
		return 2
	case options.ContactsStatus && (options.Dept != "" || options.Search != "" || options.LookupPhone != "" || options.Refresh || options.SyncPhones || options.ContactsDiff || options.ContactsCache || options.ContactsConfirmClear):
		reportContactsProblem(options, "参数错误：--status 单独运行，查看当前账号的同步缓存状态。")
		return 2
	case options.ContactsDiff && (options.Dept != "" || options.Search != "" || options.LookupPhone != "" || options.Refresh || options.SyncPhones || options.ContactsStatus || options.ContactsCache || options.ContactsConfirmClear):
		reportContactsProblem(options, "参数错误：--diff 单独运行，查看最近一次完整同步差异。")
		return 2
	case (options.ContactsCache || options.ContactsConfirmClear) && (options.Dept != "" || options.Search != "" || options.LookupPhone != "" || options.Refresh || options.SyncPhones || options.ContactsStatus || options.ContactsDiff):
		reportContactsProblem(options, "参数错误：--cache 或 --confirm-clear 单独运行；先 --cache 预览，确认后加 --confirm-clear。")
		return 2
	case options.ContactsConfirmClear && !options.ContactsCache:
		reportContactsProblem(options, "参数错误：--confirm-clear 要配合 --cache 用，先预览再确认。")
		return 2
	}

	switch {
	case options.ContactsStatus:
		return RunContactsStatus(cfg, options)
	case options.ContactsDiff:
		return RunContactsDiff(cfg, options)
	case options.ContactsCache || options.ContactsConfirmClear:
		return RunContactsCache(cfg, options)
	}

	if options.SyncPhones {
		saved, failed, err := syncMissingPhones(cfg)
		if err != nil {
			if options.JSONOut {
				fmt.Fprintln(os.Stderr, err.Error())
			} else {
				fmt.Println(err.Error())
			}
			return 1
		}
		if options.JSONOut {
			fmt.Printf(`{"synced":%d,"failed":%d}`+"\n", saved, failed)
		} else {
			fmt.Printf("手机号批量补齐完成：保存 %d 个，失败 %d 个。\n", saved, failed)
		}
		return 0
	}

	var refreshed *contacts.SyncResult
	if options.Refresh {
		result, err := syncContactsWithSelfID(cfg, options.OverwriteOwnID)
		if err != nil {
			// 刷新失败就到此为止：不能拿旧数据冒充新数据。
			reportContactsProblem(options, fmt.Sprintf("刷新联系人失败：%v", err))
			return 1
		}
		refreshed = &result
		if !options.JSONOut {
			fmt.Printf("已刷新联系人数据：联系人 %d 个，部门 %d 个，人-部门关系 %d 条。\n",
				result.ContactCount, result.DepartmentCount, result.MemberCount)
		}
	}

	reader, err := contacts.OpenReader(cfg.ContactPath())
	if err != nil {
		if errors.Is(err, contacts.ErrNoData) {
			reportContactsProblem(options, "还没有联系人数据，先跑 qmc login 或 qmc contacts --refresh")
			return 1
		}
		reportContactsProblem(options, fmt.Sprintf("打开联系人数据失败：%v", err))
		return 1
	}
	defer reader.Close()

	snapshot, err := reader.LoadFor(cfg)
	if err != nil {
		reportContactsProblem(options, fmt.Sprintf("读取联系人数据失败：%v", err))
		return 1
	}

	view := contactsView{
		cfg:       cfg,
		snapshot:  snapshot,
		options:   options,
		refreshed: refreshed,
		dataPath:  contacts.DataPath(cfg.ContactPath()),
	}
	switch {
	case options.LookupPhone != "":
		return view.showLookupPhone()
	case options.Dept != "":
		return view.showDepartment()
	case options.Search != "":
		return view.showSearch()
	default:
		return view.showTree()
	}
}

// contactsView 装着一次查询要用的东西：快照、参数、刷新计数。
type contactsView struct {
	cfg       *config.Config
	snapshot  *contacts.Snapshot
	options   Options
	refreshed *contacts.SyncResult
	dataPath  string
}

// reportContactsProblem 报错：--json 时走标准错误，
// 免得脚本把报错当成 JSON 解析。
func reportContactsProblem(options Options, message string) {
	if options.JSONOut {
		fmt.Fprintln(os.Stderr, message)
		return
	}
	fmt.Println(message)
}

// contactsPayload 是 --json 的稳定结构：键始终都在，
// 用不上的部分给空数组或 null，脚本不用判断键在不在。
type contactsPayload struct {
	Mode       string              `json:"mode"`
	Counts     contactsCounts      `json:"counts"`
	Refreshed  bool                `json:"refreshed"`
	Refresh    *contactsCounts     `json:"refresh"`
	Keyword    string              `json:"keyword"`
	Recursive  bool                `json:"recursive"`
	MatchKind  string              `json:"matchKind"`
	Found      *bool               `json:"found,omitempty"`
	Hint       string              `json:"hint,omitempty"`
	Department *departmentPayload  `json:"department"`
	Matches    []departmentPayload `json:"matches"`
	Tree       []departmentPayload `json:"tree"`
	People     []personPayload     `json:"people"`
}

type contactsCounts struct {
	Contacts    int `json:"contacts"`
	Departments int `json:"departments"`
	Members     int `json:"members"`
}

type departmentPayload struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	ParentID    string              `json:"parentId"`
	Path        string              `json:"path"`
	DirectCount int                 `json:"directCount"`
	TotalCount  int                 `json:"totalCount"`
	Children    []departmentPayload `json:"children"`
}

type personPayload struct {
	ID          string          `json:"id"`
	UserName    string          `json:"userName"`
	ContactName string          `json:"contactName"`
	Phone       string          `json:"phone"`
	Departments []departmentRef `json:"departments"`
}

type departmentRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// payload 造一份空壳 JSON，计数先填好。
func (v contactsView) payload(mode string) contactsPayload {
	contactCount, departmentCount, memberCount := v.snapshot.Counts()
	payload := contactsPayload{
		Mode:      mode,
		Counts:    contactsCounts{Contacts: contactCount, Departments: departmentCount, Members: memberCount},
		Keyword:   v.options.Dept + v.searchLabel(),
		Recursive: v.options.Recursive,
		MatchKind: "",
		Matches:   []departmentPayload{},
		Tree:      []departmentPayload{},
		People:    []personPayload{},
	}
	if v.refreshed != nil {
		payload.Refreshed = true
		payload.Refresh = &contactsCounts{
			Contacts:    v.refreshed.ContactCount,
			Departments: v.refreshed.DepartmentCount,
			Members:     v.refreshed.MemberCount,
		}
	}
	return payload
}

func departmentPayloadOf(node contacts.DepartmentNode) departmentPayload {
	payload := departmentPayload{
		ID:          node.DepartmentID,
		Name:        node.DepartmentName,
		ParentID:    node.ParentID,
		Path:        node.Path,
		DirectCount: node.DirectCount,
		TotalCount:  node.TotalCount,
		Children:    []departmentPayload{},
	}
	for _, child := range node.Children {
		payload.Children = append(payload.Children, departmentPayloadOf(child))
	}
	return payload
}

func matchPayloadOf(match contacts.DepartmentMatch) departmentPayload {
	return departmentPayload{
		ID:          match.DepartmentID,
		Name:        match.DepartmentName,
		Path:        match.Path,
		DirectCount: match.DirectCount,
		TotalCount:  match.TotalCount,
		Children:    []departmentPayload{},
	}
}

// personPayloadOf 把人转成 JSON；手机号默认打码，--show-phone 才给完整的。
func (v contactsView) personPayloadOf(person contacts.Person) personPayload {
	phone := person.PhoneNumber
	payload := personPayload{
		ID:          person.ContactID,
		UserName:    person.UserName,
		ContactName: person.ContactName,
		Phone:       v.phoneOf(phone),
		Departments: []departmentRef{},
	}
	for _, item := range person.Departments {
		payload.Departments = append(payload.Departments, departmentRef{ID: item.DepartmentID, Name: item.DepartmentName})
	}
	return payload
}

// phoneOf 按参数决定手机号给完整的还是打码的。
func (v contactsView) phoneOf(phone string) string {
	if v.options.ShowPhone {
		return phone
	}
	return maskPhone(phone)
}

// maskPhone 把手机号打码成 138****0000；太短的号码整串打码，不露任何一位。
func maskPhone(phone string) string { return contacts.MaskPhone(phone) }

// showTree 打印部门树概览：每层部门名 + 直属人数 + 含子部门的总人数。
func (v contactsView) showTree() int {
	nodes := v.snapshot.Tree()
	if v.options.JSONOut {
		payload := v.payload("tree")
		for _, node := range nodes {
			payload.Tree = append(payload.Tree, departmentPayloadOf(node))
		}
		printJSON(payload)
		return 0
	}
	contactCount, departmentCount, memberCount := v.snapshot.Counts()
	fmt.Printf("联系人数据：%s\n", v.dataPath)
	fmt.Printf("共 %d 位联系人，%d 个部门，%d 条人-部门关系。\n", contactCount, departmentCount, memberCount)
	fmt.Println()
	fmt.Println("部门树（直属人数 / 含子部门人数）：")
	for _, node := range nodes {
		fmt.Printf("%s[%s]（%d / %d）\n", node.DepartmentName, node.DepartmentID, node.DirectCount, node.TotalCount)
		printDepartmentNodes(node.Children, "")
	}
	return 0
}

// printDepartmentNodes 按树形缩进打印一层子部门。
func printDepartmentNodes(nodes []contacts.DepartmentNode, prefix string) {
	for index, node := range nodes {
		branch := "├─ "
		childPrefix := prefix + "│  "
		if index == len(nodes)-1 {
			branch = "└─ "
			childPrefix = prefix + "   "
		}
		fmt.Printf("%s%s%s[%s]（%d / %d）\n", prefix, branch, node.DepartmentName, node.DepartmentID, node.DirectCount, node.TotalCount)
		printDepartmentNodes(node.Children, childPrefix)
	}
}

// showDepartment 列出某个部门的人；--recursive 时带上所有子部门的人。
func (v contactsView) showDepartment() int {
	matches, kind := v.snapshot.MatchDepartments(v.options.Dept)
	if len(matches) == 0 {
		if v.options.JSONOut {
			payload := v.payload("department")
			payload.MatchKind = kind.String()
			printJSON(payload)
			return 1
		}
		fmt.Printf("没有匹配「%s」的部门。\n", v.options.Dept)
		fmt.Println("用 qmc contacts 看部门树，或用 --dept 写完整的部门名 / 部门 id。")
		return 1
	}
	if len(matches) > 1 {
		if v.options.JSONOut {
			payload := v.payload("department")
			payload.MatchKind = kind.String()
			for _, match := range matches {
				payload.Matches = append(payload.Matches, matchPayloadOf(match))
			}
			printJSON(payload)
			return 1
		}
		fmt.Printf("「%s」匹配到 %d 个部门，请用 --dept 写得更精确（完整部门名或部门 id）：\n", v.options.Dept, len(matches))
		for _, match := range matches {
			fmt.Printf("  %s（id %s，直属 %d / 含子部门 %d）路径：%s\n",
				match.DepartmentName, match.DepartmentID, match.DirectCount, match.TotalCount, match.Path)
		}
		return 1
	}

	match := matches[0]
	people := v.snapshot.MembersOf(match.DepartmentID, v.options.Recursive)
	if !v.fillPhones(people) {
		return 1
	}
	if v.options.JSONOut {
		payload := v.payload("department")
		payload.MatchKind = kind.String()
		department := matchPayloadOf(match)
		payload.Department = &department
		for _, person := range people {
			payload.People = append(payload.People, v.personPayloadOf(person))
		}
		printJSON(payload)
		return 0
	}

	scope := "直属"
	if v.options.Recursive {
		scope = "含子部门"
	}
	fmt.Printf("部门：%s[%s]（%s 命中）\n", match.DepartmentName, match.DepartmentID, kind)
	fmt.Printf("路径：%s\n", match.Path)
	fmt.Printf("直属 %d 人，含子部门共 %d 人；下面列出%s的 %d 人：\n",
		match.DirectCount, match.TotalCount, scope, len(people))
	v.printPeople(people)
	return 0
}

func (v contactsView) searchLabel() string {
	keyword := v.options.Search
	if len(keyword) >= 7 && strings.Trim(keyword, "0123456789+ -") == "" {
		return v.phoneOf(keyword)
	}
	return keyword
}

// showSearch 按关键字跨部门搜人，结果带上每个人所属的部门。
func (v contactsView) showSearch() int {
	people := v.snapshot.Search(v.options.Search)
	if !v.fillPhones(people) {
		return 1
	}
	if v.options.JSONOut {
		payload := v.payload("search")
		for _, person := range people {
			payload.People = append(payload.People, v.personPayloadOf(person))
		}
		printJSON(payload)
		if len(people) == 0 {
			return 1
		}
		return 0
	}
	if len(people) == 0 {
		fmt.Printf("关键字「%s」没有命中任何人。\n", v.searchLabel())
		return 1
	}
	fmt.Printf("关键字「%s」命中 %d 人：\n", v.searchLabel(), len(people))
	v.printPeople(people)
	return 0
}

// showLookupPhone 按完整手机号精确反查联系人：命中就列人，
// 没命中就说清楚「查无此人」，不拿一份空名单糊弄过去。
func (v contactsView) showLookupPhone() int {
	people := v.snapshot.LookupPhone(v.options.LookupPhone)
	found := len(people) > 0
	if v.options.JSONOut {
		payload := v.payload("lookup_phone")
		payload.MatchKind = contacts.LookupPhoneMatchKind
		payload.Keyword = v.phoneOf(v.options.LookupPhone)
		payload.Found = &found
		for _, person := range people {
			payload.People = append(payload.People, v.personPayloadOf(person))
		}
		if !found {
			payload.Hint = contacts.LookupPhoneMissHint
		}
		printJSON(payload)
		if !found {
			return 1
		}
		return 0
	}
	if !found {
		fmt.Println(contacts.LookupPhoneMissHint)
		return 1
	}
	fmt.Printf("手机号「%s」精确命中 %d 人：\n", v.phoneOf(v.options.LookupPhone), len(people))
	v.printPeople(people)
	return 0
}

// printPeople 打印人名、手机号与所属部门（一个人可能多个部门）。
func (v contactsView) printPeople(people []contacts.Person) {
	for index, person := range people {
		phone := person.PhoneNumber
		phone = v.phoneOf(phone)
		if phone == "" {
			phone = "-"
		}
		fmt.Printf("  %d. %s  %s  部门：%s\n", index+1, person.DisplayName(), phone, departmentNames(person))
	}
}

// departmentNames 把一个人的部门名串起来；一个部门都没有时说明未归属。
func departmentNames(person contacts.Person) string {
	if len(person.Departments) == 0 {
		return "未归属部门"
	}
	names := make([]string, 0, len(person.Departments))
	for _, item := range person.Departments {
		name := item.DepartmentName
		if name == "" {
			name = item.DepartmentID
		}
		names = append(names, name)
	}
	return strings.Join(names, "、")
}
