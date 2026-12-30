package contacts

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"qmc-attendance/internal/config"
)

// ErrNoData 表示 contacts.data 还不存在（或里面还没有联系人表）：
// 一次都没同步过。查询侧不能假装有数据，由调用方提示用户先去同步。
var ErrNoData = errors.New("还没有联系人数据")

// SyncFunc 执行一次整表刷新；测试里换成假的，避免真的去撞服务端。
type SyncFunc func(*config.Config) (SyncResult, error)

// querySync 默认走 auth.SyncContacts；为避免 import 环，
// 这里由 MCP 层注入真正的同步函数。

// Reader 只读打开 contacts.data 做查询。它不建表、不写盘，
// 写入与整表重建仍然只有 Store 一条路。
type Reader struct {
	db *sql.DB
}

// OpenReader 只读打开 .env 同目录的 contacts.data。
// 文件不在、或者里面还没有联系人表时返回 ErrNoData。
func OpenReader(envFile string) (*Reader, error) {
	path := DataPath(envFile)
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNoData
		}
		return nil, fmt.Errorf("读取联系人数据库失败: %w", err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("联系人数据库路径是目录: %s", path)
	}
	db, err := database(path, "ro")
	if err != nil {
		return nil, fmt.Errorf("打开联系人数据库失败: %w", err)
	}
	reader := &Reader{db: db}
	if err := reader.requireTables(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return reader, nil
}

// Close 释放只读连接。
func (r *Reader) Close() error {
	if r == nil || r.db == nil {
		return nil
	}
	return r.db.Close()
}

// requireTables 确认基础三张表都在：文件在但表不全，等于没有可用数据。
// contact_phones 是后续加入的持久化手机号表，只读打开时允许它暂时不存在。
func (r *Reader) requireTables() error {
	var count int
	err := r.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table'
		AND name IN ('contacts', 'departments', 'contact_members')`).Scan(&count)
	if err != nil {
		return fmt.Errorf("读取联系人数据库失败: %w", err)
	}
	if count < 3 {
		return ErrNoData
	}
	return nil
}

// Person 是一个联系人的只读视图：基本信息加上他所属的部门（可能多个）。
type Person struct {
	revision    string
	ContactID   string
	UserName    string
	ContactName string
	PhoneNumber string
	EncryptFlag bool
	Departments []Membership
}

// DisplayName 给出展示用的名字：优先 userName，其次 contactName，都没有就退回 id。
func (p Person) DisplayName() string {
	if name := strings.TrimSpace(p.UserName); name != "" {
		return name
	}
	if name := strings.TrimSpace(p.ContactName); name != "" {
		return name
	}
	return p.ContactID
}

// DepartmentNode 是部门树上的一个节点：直属人数 + 含子部门的总人数。
type DepartmentNode struct {
	DepartmentID   string
	ParentID       string
	DepartmentName string
	Path           string
	DirectCount    int
	TotalCount     int
	Children       []DepartmentNode
}

// DepartmentMatch 是 --dept 命中的一条候选部门。
type DepartmentMatch struct {
	DepartmentID   string
	DepartmentName string
	Path           string
	DirectCount    int
	TotalCount     int
}

// MatchKind 说明 --dept 是怎么命中部门的。
type MatchKind int

const (
	// MatchNone 表示一个部门都没匹配上。
	MatchNone MatchKind = iota
	// MatchExactID 表示按部门 id 精确命中。
	MatchExactID
	// MatchExactName 表示按完整部门名（不区分大小写）命中。
	MatchExactName
	// MatchPartialName 表示按部门名的部分匹配命中。
	MatchPartialName
)

// String 给出命中方式的中文说法。
func (k MatchKind) String() string {
	switch k {
	case MatchExactID:
		return "精确 id"
	case MatchExactName:
		return "精确部门名"
	case MatchPartialName:
		return "部分匹配"
	default:
		return "未命中"
	}
}

// Snapshot 是 contacts.data 的一份只读快照。一个人所在组织的规模是几百到
// 几千行，一次读进内存再算，比拼递归 SQL 更容易保证「按人去重」：
// 一个人挂多个部门时，直属人数与含子部门人数都不能重复数。
type Snapshot struct {
	Departments []Department
	People      []Person
	MemberCount int

	departmentByID map[string]Department
	childrenByID   map[string][]string
	roots          []string
	directMembers  map[string]map[string]bool
	peopleByID     map[string]int
	pathByID       map[string]string
	parentByID     map[string]string
	directByID     map[string]int
	totalByID      map[string]int
}

// memberRow 是 contact_members 表的一行。
type memberRow struct {
	contactID      string
	departmentID   string
	departmentName string
}

// Load 把基础表和持久化手机号表读成一份快照。
func (r *Reader) Load() (*Snapshot, error) {
	return r.load(nil)
}

// LoadFor 核实已同步目录的账号与组织后再返回数据。
func (r *Reader) LoadFor(cfg *config.Config) (*Snapshot, error) {
	return r.load(cfg)
}

func (r *Reader) load(cfg *config.Config) (*Snapshot, error) {
	tx, err := r.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	revision, err := directoryRevision(tx, cfg)
	if err != nil {
		return nil, err
	}
	reader := snapshotReader{tx}
	departments, err := reader.loadDepartments()
	if err != nil {
		return nil, err
	}
	people, err := reader.loadPeople()
	if err != nil {
		return nil, err
	}
	members, err := reader.loadMembers()
	if err != nil {
		return nil, err
	}
	phones, err := reader.loadPhoneNumbers()
	if err != nil {
		return nil, err
	}
	for index := range people {
		people[index].revision = revision
		if phone := phones[people[index].ContactID]; phone != "" && strings.TrimSpace(people[index].PhoneNumber) == "" {
			people[index].PhoneNumber = phone
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return newSnapshot(departments, people, members), nil
}

type snapshotReader struct{ db *sql.Tx }

func (r snapshotReader) loadDepartments() ([]Department, error) {
	rows, err := r.db.Query(`SELECT COALESCE(department_id, ''), COALESCE(parent_id, ''),
		COALESCE(department_name, '') FROM departments`)
	if err != nil {
		return nil, fmt.Errorf("读取部门失败: %w", err)
	}
	defer rows.Close()
	result := []Department{}
	for rows.Next() {
		var item Department
		if err := rows.Scan(&item.DepartmentID, &item.ParentID, &item.DepartmentName); err != nil {
			return nil, fmt.Errorf("读取部门失败: %w", err)
		}
		if item.DepartmentID == "" {
			continue
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取部门失败: %w", err)
	}
	return result, nil
}

func (r snapshotReader) loadPhoneNumbers() (map[string]string, error) {
	exists, err := r.tableExists("contact_phones")
	if err != nil {
		return nil, err
	}
	if !exists {
		return map[string]string{}, nil
	}
	rows, err := r.db.Query(`SELECT COALESCE(user_id, ''), COALESCE(phone_number, '')
		FROM contact_phones`)
	if err != nil {
		return nil, fmt.Errorf("读取联系人手机号失败: %w", err)
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var contactID, phone string
		if err := rows.Scan(&contactID, &phone); err != nil {
			return nil, fmt.Errorf("读取联系人手机号失败: %w", err)
		}
		if contactID == "" || phone == "" {
			continue
		}
		result[contactID] = phone
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取联系人手机号失败: %w", err)
	}
	return result, nil
}

func (r snapshotReader) tableExists(name string) (bool, error) {
	var count int
	if err := r.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&count); err != nil {
		return false, fmt.Errorf("读取联系人数据库失败: %w", err)
	}
	return count > 0, nil
}

func (r snapshotReader) loadPeople() ([]Person, error) {
	rows, err := r.db.Query(`SELECT COALESCE(contact_id, ''), COALESCE(user_name, ''),
		COALESCE(contact_name, ''), COALESCE(phone_number, ''), COALESCE(encrypt_flag, false) FROM contacts`)
	if err != nil {
		return nil, fmt.Errorf("读取联系人失败: %w", err)
	}
	defer rows.Close()
	result := []Person{}
	for rows.Next() {
		var item Person
		if err := rows.Scan(&item.ContactID, &item.UserName, &item.ContactName, &item.PhoneNumber, &item.EncryptFlag); err != nil {
			return nil, fmt.Errorf("读取联系人失败: %w", err)
		}
		if item.ContactID == "" {
			continue
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取联系人失败: %w", err)
	}
	return result, nil
}

func (r snapshotReader) loadMembers() ([]memberRow, error) {
	rows, err := r.db.Query(`SELECT COALESCE(contact_id, ''), COALESCE(department_id, ''),
		COALESCE(department_name, '') FROM contact_members`)
	if err != nil {
		return nil, fmt.Errorf("读取部门关系失败: %w", err)
	}
	defer rows.Close()
	result := []memberRow{}
	for rows.Next() {
		var item memberRow
		if err := rows.Scan(&item.contactID, &item.departmentID, &item.departmentName); err != nil {
			return nil, fmt.Errorf("读取部门关系失败: %w", err)
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取部门关系失败: %w", err)
	}
	return result, nil
}

// newSnapshot 把三张表的原始行拼成带索引的快照。
func newSnapshot(departments []Department, people []Person, members []memberRow) *Snapshot {
	snapshot := &Snapshot{
		Departments:    departments,
		People:         people,
		MemberCount:    len(members),
		departmentByID: make(map[string]Department, len(departments)),
		childrenByID:   map[string][]string{},
		directMembers:  map[string]map[string]bool{},
		peopleByID:     make(map[string]int, len(people)),
		pathByID:       map[string]string{},
		parentByID:     map[string]string{},
		directByID:     map[string]int{},
		totalByID:      map[string]int{},
	}
	for _, department := range departments {
		snapshot.departmentByID[department.DepartmentID] = department
	}
	// 父部门不在表里（或者自己指自己）的节点当根处理，免得树断成孤岛。
	for _, department := range departments {
		parent := department.ParentID
		if parent == department.DepartmentID {
			parent = ""
		}
		if parent != "" {
			if _, ok := snapshot.departmentByID[parent]; !ok {
				parent = ""
			}
		}
		snapshot.childrenByID[parent] = append(snapshot.childrenByID[parent], department.DepartmentID)
	}
	for parent := range snapshot.childrenByID {
		snapshot.sortDepartments(snapshot.childrenByID[parent])
	}
	snapshot.roots = append([]string{}, snapshot.childrenByID[""]...)

	sort.SliceStable(people, func(left, right int) bool {
		leftName, rightName := people[left].DisplayName(), people[right].DisplayName()
		if leftName != rightName {
			return leftName < rightName
		}
		return people[left].ContactID < people[right].ContactID
	})
	for index := range people {
		snapshot.peopleByID[people[index].ContactID] = index
	}

	for _, row := range members {
		if row.departmentID == "" {
			continue
		}
		set := snapshot.directMembers[row.departmentID]
		if set == nil {
			set = map[string]bool{}
			snapshot.directMembers[row.departmentID] = set
		}
		set[row.contactID] = true
		index, ok := snapshot.peopleByID[row.contactID]
		if !ok {
			continue
		}
		name := row.departmentName
		if department, exists := snapshot.departmentByID[row.departmentID]; exists && department.DepartmentName != "" {
			name = department.DepartmentName
		}
		if !hasMembership(people[index].Departments, row.departmentID) {
			people[index].Departments = append(people[index].Departments, Membership{
				DepartmentID:   row.departmentID,
				DepartmentName: name,
			})
		}
	}
	for index := range people {
		snapshot.sortMemberships(people[index].Departments)
	}
	snapshot.index()
	return snapshot
}

func hasMembership(list []Membership, departmentID string) bool {
	for _, item := range list {
		if item.DepartmentID == departmentID {
			return true
		}
	}
	return false
}

func (s *Snapshot) sortDepartments(ids []string) {
	sort.SliceStable(ids, func(left, right int) bool {
		leftName := s.departmentByID[ids[left]].DepartmentName
		rightName := s.departmentByID[ids[right]].DepartmentName
		if leftName != rightName {
			return leftName < rightName
		}
		return ids[left] < ids[right]
	})
}

func (s *Snapshot) sortMemberships(list []Membership) {
	sort.SliceStable(list, func(left, right int) bool {
		if list[left].DepartmentName != list[right].DepartmentName {
			return list[left].DepartmentName < list[right].DepartmentName
		}
		return list[left].DepartmentID < list[right].DepartmentID
	})
}

// index 从根部门走一遍树，算出每个部门的路径、直属人数与含子部门人数。
// 每个部门只会被走到一次，环不会让遍历停不下来。
func (s *Snapshot) index() {
	seen := map[string]bool{}
	for _, id := range s.roots {
		if !seen[id] {
			s.walk(id, "", "", seen)
		}
	}
	// 成环的部门从任何根都走不到：剩下的当根再走一遍，保证不丢部门。
	for _, department := range s.Departments {
		if !seen[department.DepartmentID] {
			s.roots = append(s.roots, department.DepartmentID)
			s.walk(department.DepartmentID, "", "", seen)
		}
	}
}

func (s *Snapshot) walk(id, parentID, parentPath string, seen map[string]bool) map[string]bool {
	department := s.departmentByID[id]
	path := department.DepartmentName
	if parentPath != "" {
		path = parentPath + "/" + department.DepartmentName
	}
	s.pathByID[id] = path
	s.parentByID[id] = parentID
	seen[id] = true

	members := map[string]bool{}
	for contactID := range s.directMembers[id] {
		members[contactID] = true
	}
	s.directByID[id] = len(members)
	for _, childID := range s.childrenByID[id] {
		if seen[childID] {
			continue
		}
		for contactID := range s.walk(childID, id, path, seen) {
			members[contactID] = true
		}
	}
	s.totalByID[id] = len(members)
	return members
}

// Counts 返回联系人、部门、人-部门关系三条计数。
func (s *Snapshot) Counts() (int, int, int) {
	return len(s.People), len(s.Departments), s.MemberCount
}

// Tree 返回部门树：每个节点带直属人数与含子部门的总人数（都按人去重）。
func (s *Snapshot) Tree() []DepartmentNode {
	nodes := []DepartmentNode{}
	for _, id := range s.roots {
		nodes = append(nodes, s.nodeOf(id))
	}
	for _, department := range s.Departments {
		if _, ok := s.pathByID[department.DepartmentID]; !ok {
			nodes = append(nodes, s.nodeOf(department.DepartmentID))
		}
	}
	return nodes
}

func (s *Snapshot) nodeOf(id string) DepartmentNode {
	department := s.departmentByID[id]
	node := DepartmentNode{
		DepartmentID:   id,
		ParentID:       s.parentByID[id],
		DepartmentName: department.DepartmentName,
		Path:           s.pathByID[id],
		DirectCount:    s.directByID[id],
		TotalCount:     s.totalByID[id],
		Children:       []DepartmentNode{},
	}
	for _, childID := range s.childrenByID[id] {
		// 只挂真正认这个父部门的子部门：成环的节点在别处已经挂过了。
		if s.parentByID[childID] != id {
			continue
		}
		node.Children = append(node.Children, s.nodeOf(childID))
	}
	return node
}

// MatchDepartments 按「精确 id → 完整部门名 → 部门名部分匹配」的顺序找部门，
// 不区分大小写。返回命中的候选与命中方式；匹配到多个时由调用方让用户写精确些。
func (s *Snapshot) MatchDepartments(keyword string) ([]DepartmentMatch, MatchKind) {
	needle := strings.TrimSpace(keyword)
	if needle == "" {
		return nil, MatchNone
	}
	for _, department := range s.Departments {
		if department.DepartmentID == needle {
			return []DepartmentMatch{s.matchOf(department.DepartmentID)}, MatchExactID
		}
	}
	lower := strings.ToLower(needle)
	exact := []DepartmentMatch{}
	partial := []DepartmentMatch{}
	for _, department := range s.Departments {
		name := strings.ToLower(strings.TrimSpace(department.DepartmentName))
		switch {
		case name == lower:
			exact = append(exact, s.matchOf(department.DepartmentID))
		case strings.Contains(name, lower):
			partial = append(partial, s.matchOf(department.DepartmentID))
		}
	}
	if len(exact) > 0 {
		s.sortMatches(exact)
		return exact, MatchExactName
	}
	if len(partial) > 0 {
		s.sortMatches(partial)
		return partial, MatchPartialName
	}
	return nil, MatchNone
}

func (s *Snapshot) matchOf(id string) DepartmentMatch {
	department := s.departmentByID[id]
	return DepartmentMatch{
		DepartmentID:   id,
		DepartmentName: department.DepartmentName,
		Path:           s.pathByID[id],
		DirectCount:    s.directByID[id],
		TotalCount:     s.totalByID[id],
	}
}

func (s *Snapshot) sortMatches(list []DepartmentMatch) {
	sort.SliceStable(list, func(left, right int) bool {
		if list[left].Path != list[right].Path {
			return list[left].Path < list[right].Path
		}
		return list[left].DepartmentID < list[right].DepartmentID
	})
}

// subtreeIDs 返回一个部门及其全部子部门的 id。
func (s *Snapshot) subtreeIDs(id string) []string {
	result := []string{id}
	for _, childID := range s.childrenByID[id] {
		if s.parentByID[childID] != id {
			continue
		}
		result = append(result, s.subtreeIDs(childID)...)
	}
	return result
}

// MembersOf 返回某个部门的人；recursive 为真时把子部门的人也算进来。
// 一个人在本部门与子部门都有关系时只出现一次。
func (s *Snapshot) MembersOf(departmentID string, recursive bool) []Person {
	if _, ok := s.departmentByID[departmentID]; !ok {
		return nil
	}
	ids := []string{departmentID}
	if recursive {
		ids = s.subtreeIDs(departmentID)
	}
	wanted := map[string]bool{}
	for _, id := range ids {
		for contactID := range s.directMembers[id] {
			wanted[contactID] = true
		}
	}
	result := []Person{}
	for _, person := range s.People {
		if wanted[person.ContactID] {
			result = append(result, person)
		}
	}
	return result
}

// Search 按姓名、手机号、用户 id 搜人（不区分大小写的部分匹配）。
func (s *Snapshot) Search(keyword string) []Person {
	needle := strings.ToLower(strings.TrimSpace(keyword))
	if needle == "" {
		return nil
	}
	result := []Person{}
	for _, person := range s.People {
		fields := []string{person.UserName, person.ContactName, person.PhoneNumber, person.ContactID}
		for _, field := range fields {
			if strings.Contains(strings.ToLower(field), needle) {
				result = append(result, person)
				break
			}
		}
	}
	return result
}

// DepartmentsOf 返回某个人所属的部门（可能多个）。
func (s *Snapshot) DepartmentsOf(contactID string) []Membership {
	index, ok := s.peopleByID[contactID]
	if !ok {
		return nil
	}
	return append([]Membership{}, s.People[index].Departments...)
}

// PeopleWithoutKnownPhone returns contacts that still need an on-demand
// detail lookup. Contacts already backed by contact_phones are skipped so a
// bulk run never repeats requests for numbers cached from earlier runs.
func (s *Snapshot) PeopleWithoutKnownPhone() []Person {
	result := []Person{}
	for _, person := range s.People {
		if person.PhoneNumber == "" {
			result = append(result, person)
		}
	}
	return result
}

// QueryParams 是 qmc_contacts 的参数，与 CLI 的 flags 一一对应。
type QueryParams struct {
	// Department 是部门名或部门 id；给了解决部门的人。
	Department string
	// Search 是按姓名 / 手机号 / 用户 id 搜人的关键字。
	Search string
	// LookupPhone 是完整手机号；给了就按号码精确反查联系人，
	// 与 Department、Search 互斥。
	LookupPhone string
	// Recursive 配合 Department：把子部门的人也算进来。
	Recursive bool
	// Refresh 为真时先整表刷新联系人数据，再查询。
	Refresh bool
	// ShowPhone 为真时给完整手机号，默认打码。
	ShowPhone      bool
	PrepareDetails DetailFactory
}
