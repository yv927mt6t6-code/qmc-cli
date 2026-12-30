package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"strings"
	"testing"
)

// contactsFixture 用占位数据造一份 contacts.data，返回对应的配置。
// 结构：示例公司（根）→ 技术部 → 平台组；示例公司 → 行政部。
func contactsFixture(t *testing.T) *config.Config {
	t.Helper()
	envFile := filepath.Join(t.TempDir(), ".env")
	store, err := contacts.OpenStore(envFile)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer store.Close()

	people := []contacts.Contact{
		{ContactID: "u-1", UserName: "张三", ContactName: "同事张三", PhoneNumber: "13800000001"},
		{ContactID: "u-2", UserName: "李四", ContactName: "同事李四", PhoneNumber: "13800000002"},
		{ContactID: "u-3", UserName: "王五", ContactName: "同事王五", PhoneNumber: "13900000003"},
	}
	departments := []contacts.Department{
		{DepartmentID: "d-root", DepartmentName: "示例公司"},
		{DepartmentID: "d-tech", ParentID: "d-root", DepartmentName: "技术部"},
		{DepartmentID: "d-platform", ParentID: "d-tech", DepartmentName: "平台组"},
		{DepartmentID: "d-admin", ParentID: "d-root", DepartmentName: "行政部"},
	}
	memberships := map[string][]contacts.Membership{
		"u-1": {
			{DepartmentID: "d-tech", DepartmentName: "技术部"},
			{DepartmentID: "d-platform", DepartmentName: "平台组"},
		},
		"u-2": {{DepartmentID: "d-platform", DepartmentName: "平台组"}},
		"u-3": {{DepartmentID: "d-admin", DepartmentName: "行政部"}},
	}
	if err := store.ReplaceAll(people, departments, memberships); err != nil {
		t.Fatalf("写入占位数据失败: %v", err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("加载测试配置失败: %v", err)
	}
	return cfg
}

// captureStderr 抓一段标准错误。
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("建管道失败: %v", err)
	}
	original := os.Stderr
	os.Stderr = writer
	fn()
	os.Stderr = original
	writer.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("读管道失败: %v", err)
	}
	reader.Close()
	return string(data)
}

// 没有数据时要明说，并给出去哪弄数据的命令，退出码 1。
func TestRunContactsWithoutDataExplains(t *testing.T) {
	cfg, err := config.LoadFrom(filepath.Join(t.TempDir(), ".env"))
	if err != nil {
		t.Fatalf("加载测试配置失败: %v", err)
	}
	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{}) })
	if code != 1 {
		t.Errorf("没有数据时该返回 1，实际 %d", code)
	}
	if !strings.Contains(output, "还没有联系人数据，先跑 qmc login 或 qmc contacts --refresh") {
		t.Errorf("该说清怎么弄到数据：%q", output)
	}
}

// --json 时报错走标准错误，标准输出留给脚本解析。
func TestRunContactsWithoutDataKeepsStdoutCleanForJSON(t *testing.T) {
	cfg, err := config.LoadFrom(filepath.Join(t.TempDir(), ".env"))
	if err != nil {
		t.Fatalf("加载测试配置失败: %v", err)
	}
	var code int
	stdout := captureStdout(t, func() { code = RunContacts(cfg, Options{JSONOut: true}) })
	stderr := captureStderr(t, func() { code = RunContacts(cfg, Options{JSONOut: true}) })
	if code != 1 {
		t.Errorf("没有数据时该返回 1，实际 %d", code)
	}
	if strings.TrimSpace(stdout) != "" {
		t.Errorf("--json 时标准输出不该有报错文本：%q", stdout)
	}
	if !strings.Contains(stderr, "还没有联系人数据") {
		t.Errorf("报错该走标准错误：%q", stderr)
	}
}

// 部门树概览：部门名 + 直属人数 + 含子部门人数。
func TestRunContactsShowsDepartmentTree(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{}) })
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, output)
	}
	for _, want := range []string{
		"共 3 位联系人，4 个部门，4 条人-部门关系",
		"示例公司[d-root]（0 / 3）",
		"技术部[d-tech]（1 / 2）",
		"平台组[d-platform]（2 / 2）",
		"行政部[d-admin]（1 / 1）",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("树里该有 %q：%q", want, output)
		}
	}
}

// --dept 精确命中：只列该部门的人，手机号默认打码。
func TestRunContactsDepartmentMasksPhoneByDefault(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{Dept: "技术部"}) })
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, output)
	}
	if !strings.Contains(output, "精确部门名") {
		t.Errorf("该说明命中方式：%q", output)
	}
	if !strings.Contains(output, "张三") {
		t.Errorf("该列出部门里的人：%q", output)
	}
	if strings.Contains(output, "李四") {
		t.Errorf("不带 --recursive 时不该带子部门的人：%q", output)
	}
	if !strings.Contains(output, "138****0001") {
		t.Errorf("手机号默认该打码：%q", output)
	}
	if strings.Contains(output, "13800000001") {
		t.Errorf("默认不该露出完整手机号：%q", output)
	}
	if !strings.Contains(output, "平台组、技术部") {
		t.Errorf("一个人多个部门时都该列出来：%q", output)
	}
}

// --show-phone 才显示完整手机号。
func TestRunContactsShowPhoneRevealsFullNumber(t *testing.T) {
	cfg := contactsFixture(t)
	originalResolver := newPhoneResolver
	newPhoneResolver = func(*config.Config) (contacts.FetchUserDetailFunc, error) {
		t.Fatal("本地查询不应登录")
		return nil, nil
	}
	defer func() { newPhoneResolver = originalResolver }()
	var code int
	output := captureStdout(t, func() {
		code = RunContacts(cfg, Options{Dept: "d-platform", ShowPhone: true})
	})
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, output)
	}
	if !strings.Contains(output, "精确 id") {
		t.Errorf("按 id 命中该说明命中方式：%q", output)
	}
	if !strings.Contains(output, "13800000001") || !strings.Contains(output, "13800000002") {
		t.Errorf("--show-phone 该给完整手机号：%q", output)
	}
}

// --recursive 把子部门的人也算进来。
func TestRunContactsDepartmentRecursive(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() {
		code = RunContacts(cfg, Options{Dept: "技术部", Recursive: true})
	})
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, output)
	}
	if !strings.Contains(output, "张三") || !strings.Contains(output, "李四") {
		t.Errorf("--recursive 该带上子部门的人：%q", output)
	}
}

// 部分匹配到多个部门时，要列出候选并让用户写精确些。
func TestRunContactsAmbiguousDepartmentListsCandidates(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{Dept: "部"}) })
	if code != 1 {
		t.Errorf("匹配到多个部门时该返回 1，实际 %d", code)
	}
	if !strings.Contains(output, "匹配到 2 个部门") {
		t.Errorf("该说清匹配到几个：%q", output)
	}
	if !strings.Contains(output, "技术部") || !strings.Contains(output, "行政部") {
		t.Errorf("该列出候选部门：%q", output)
	}
	if !strings.Contains(output, "--dept") {
		t.Errorf("该提示用 --dept 写精确：%q", output)
	}
}

// 匹配不到部门时说清楚，别给一份空名单。
func TestRunContactsUnknownDepartmentExplains(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{Dept: "没有这个部门"}) })
	if code != 1 {
		t.Errorf("匹配不到时该返回 1，实际 %d", code)
	}
	if !strings.Contains(output, "没有匹配") {
		t.Errorf("该说明没匹配上：%q", output)
	}
}

// --search 跨部门搜人，结果带上所属部门。
func TestRunContactsSearchShowsDepartments(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{Search: "13900000003"}) })
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, output)
	}
	if !strings.Contains(output, "命中 1 人") {
		t.Errorf("该报命中条数：%q", output)
	}
	if !strings.Contains(output, "王五") || !strings.Contains(output, "行政部") {
		t.Errorf("该带上人名与所属部门：%q", output)
	}
	if !strings.Contains(output, "139****0003") {
		t.Errorf("手机号默认该打码：%q", output)
	}
}

// 搜不到人时返回 1，并说清没命中。
func TestRunContactsSearchWithoutHit(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{Search: "查无此人"}) })
	if code != 1 {
		t.Errorf("没命中时该返回 1，实际 %d", code)
	}
	if !strings.Contains(output, "没有命中") {
		t.Errorf("该说明没命中：%q", output)
	}
}

// 参数组合写错时返回 2，别默默忽略。
func TestRunContactsRejectsBadFlagCombinations(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() {
		code = RunContacts(cfg, Options{Dept: "技术部", Search: "张三"})
	})
	if code != 2 {
		t.Errorf("--dept 与 --search 一起用该返回 2，实际 %d", code)
	}
	if !strings.Contains(output, "不能一起用") {
		t.Errorf("该说明为什么不行：%q", output)
	}

	output = captureStdout(t, func() { code = RunContacts(cfg, Options{Recursive: true}) })
	if code != 2 {
		t.Errorf("--recursive 不带 --dept 该返回 2，实际 %d", code)
	}
	if !strings.Contains(output, "要配合 --dept") {
		t.Errorf("该说明 --recursive 要配合 --dept：%q", output)
	}
}

// --refresh 成功：先打刷新计数，再照常查询。
func TestRunContactsRefreshPrintsCounts(t *testing.T) {
	cfg := contactsFixture(t)
	original := syncContacts
	syncContacts = func(*config.Config) (contacts.SyncResult, error) {
		return contacts.SyncResult{ContactCount: 3, DepartmentCount: 4, MemberCount: 4}, nil
	}
	defer func() { syncContacts = original }()
	originalWithSelf := syncContactsWithSelfID
	syncContactsWithSelfID = func(cfg *config.Config, _ bool) (contacts.SyncResult, error) {
		return syncContacts(cfg)
	}
	defer func() { syncContactsWithSelfID = originalWithSelf }()

	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{Refresh: true}) })
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, output)
	}
	if !strings.Contains(output, "已刷新联系人数据：联系人 3 个，部门 4 个，人-部门关系 4 条") {
		t.Errorf("该打印刷新计数：%q", output)
	}
	if !strings.Contains(output, "示例公司[d-root]（0 / 3）") {
		t.Errorf("刷新后该照常查询：%q", output)
	}
}

// 部门树里每层都要带部门 id：名字后面的 [id] 让人能直接抄进 --dept。
func TestRunContactsTreeIncludesDepartmentIDs(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{}) })
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, output)
	}
	for _, want := range []string{"示例公司[d-root]", "技术部[d-tech]", "平台组[d-platform]", "行政部[d-admin]"} {
		if !strings.Contains(output, want) {
			t.Errorf("树输出该带部门 id（%s）：%q", want, output)
		}
	}
}

// --dept 命中后的输出也要带部门 id：名字后面直接给出 [<id>]。
func TestRunContactsDepartmentShowsID(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{Dept: "技术部"}) })
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, output)
	}
	if !strings.Contains(output, "部门：技术部[d-tech]（精确部门名 命中）") {
		t.Fatalf("--dept 输出该在部门名后带 [id]：%q", output)
	}
}

// --refresh 失败：必须报错退出，不能拿旧数据冒充新数据。
func TestRunContactsRefreshFailureDoesNotQuery(t *testing.T) {
	cfg := contactsFixture(t)
	original := syncContacts
	syncContacts = func(*config.Config) (contacts.SyncResult, error) {
		return contacts.SyncResult{}, errors.New("占位网络错误")
	}
	defer func() { syncContacts = original }()
	originalWithSelf := syncContactsWithSelfID
	syncContactsWithSelfID = func(cfg *config.Config, _ bool) (contacts.SyncResult, error) {
		return syncContacts(cfg)
	}
	defer func() { syncContactsWithSelfID = originalWithSelf }()

	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{Refresh: true}) })
	if code != 1 {
		t.Errorf("刷新失败该返回 1，实际 %d", code)
	}
	if !strings.Contains(output, "刷新联系人失败") {
		t.Errorf("该说明刷新失败：%q", output)
	}
	if strings.Contains(output, "示例公司") {
		t.Errorf("刷新失败后不该再拿旧数据出树：%q", output)
	}
}

// --json 给出稳定结构：部门树、人、所属部门、计数都在。
func TestRunContactsJSONHasStableShape(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{JSONOut: true}) })
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, output)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(output), &parsed); err != nil {
		t.Fatalf("输出该是合法 JSON：%v（%q）", err, output)
	}
	for _, key := range []string{"mode", "counts", "refreshed", "refresh", "keyword", "recursive", "matchKind", "department", "matches", "tree", "people"} {
		if _, ok := parsed[key]; !ok {
			t.Errorf("JSON 里该有 %q：%v", key, parsed)
		}
	}
	if parsed["mode"] != "tree" {
		t.Errorf("mode 该是 tree：%v", parsed["mode"])
	}
	counts, ok := parsed["counts"].(map[string]any)
	if !ok || counts["contacts"] != float64(3) || counts["departments"] != float64(4) || counts["members"] != float64(4) {
		t.Errorf("计数不对：%v", parsed["counts"])
	}
	tree, ok := parsed["tree"].([]any)
	if !ok || len(tree) != 1 {
		t.Fatalf("树该有一个根：%v", parsed["tree"])
	}
	root, _ := tree[0].(map[string]any)
	if root["name"] != "示例公司" || root["directCount"] != float64(0) || root["totalCount"] != float64(3) {
		t.Errorf("根节点不对：%v", root)
	}
	children, _ := root["children"].([]any)
	if len(children) != 2 {
		t.Errorf("根节点该有两个子部门：%v", root["children"])
	}
}

// --json 的部门查询：人带着所属部门，手机号同样默认打码。
func TestRunContactsJSONDepartmentPeople(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() {
		code = RunContacts(cfg, Options{Dept: "技术部", Recursive: true, JSONOut: true})
	})
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, output)
	}
	var parsed struct {
		Mode       string `json:"mode"`
		MatchKind  string `json:"matchKind"`
		Recursive  bool   `json:"recursive"`
		Department struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"department"`
		People []struct {
			ID          string `json:"id"`
			UserName    string `json:"userName"`
			Phone       string `json:"phone"`
			Departments []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"departments"`
		} `json:"people"`
	}
	if err := json.Unmarshal([]byte(output), &parsed); err != nil {
		t.Fatalf("输出该是合法 JSON：%v（%q）", err, output)
	}
	if parsed.Mode != "department" || parsed.MatchKind != "精确部门名" || !parsed.Recursive {
		t.Errorf("查询信息不对：%+v", parsed)
	}
	if parsed.Department.ID != "d-tech" || parsed.Department.Name != "技术部" {
		t.Errorf("部门不对：%+v", parsed.Department)
	}
	if len(parsed.People) != 2 {
		t.Fatalf("含子部门该有两个人：%+v", parsed.People)
	}
	if parsed.People[0].Phone != "138****0001" {
		t.Errorf("JSON 里手机号也该默认打码：%+v", parsed.People[0])
	}
	if len(parsed.People[0].Departments) != 2 {
		t.Errorf("张三该带着两个部门：%+v", parsed.People[0])
	}
}

// 手机号打码：11 位留前 3 后 4，太短的整串打码。
func TestMaskPhone(t *testing.T) {
	cases := map[string]string{
		"13800000001": "138****0001",
		"13912345678": "139****5678",
		"12345":       "*****",
		"":            "",
	}
	for input, want := range cases {
		if got := maskPhone(input); got != want {
			t.Errorf("maskPhone(%q) = %q，应是 %q", input, got, want)
		}
	}
}

// --lookup-phone 精确命中：只列号码完全相等的那个人，号码默认打码。
func TestRunContactsLookupPhoneHit(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{LookupPhone: "13900000003"}) })
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, output)
	}
	if !strings.Contains(output, "精确命中 1 人") {
		t.Errorf("该说明是精确命中：%q", output)
	}
	if !strings.Contains(output, "王五") || !strings.Contains(output, "行政部") {
		t.Errorf("该列出命中的人与所属部门：%q", output)
	}
	if !strings.Contains(output, "139****0003") {
		t.Errorf("手机号默认该打码：%q", output)
	}
	if strings.Contains(output, "13900000003") {
		t.Errorf("默认不该露出完整手机号：%q", output)
	}
	if strings.Contains(output, "张三") || strings.Contains(output, "李四") {
		t.Errorf("精确反查不该带出别人：%q", output)
	}
}

// --lookup-phone 没命中：说清楚查无此人，而不是给一份空白。
func TestRunContactsLookupPhoneMiss(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() { code = RunContacts(cfg, Options{LookupPhone: "13700000000"}) })
	if code != 1 {
		t.Errorf("没命中时该返回 1，实际 %d", code)
	}
	if !strings.Contains(output, contacts.LookupPhoneMissHint) {
		t.Errorf("该明确说未找到：%q", output)
	}
	if strings.Contains(output, "王五") {
		t.Errorf("没命中时不该列出任何人：%q", output)
	}
}

// 精确性：号码片段（少一位、只有前缀）一律不命中。
func TestRunContactsLookupPhoneRejectsFragments(t *testing.T) {
	cfg := contactsFixture(t)
	for _, needle := range []string{"1390000000", "1390000"} {
		var code int
		output := captureStdout(t, func() { code = RunContacts(cfg, Options{LookupPhone: needle}) })
		if code != 1 {
			t.Errorf("%q 只是片段，该返回 1，实际 %d", needle, code)
		}
		if !strings.Contains(output, contacts.LookupPhoneMissHint) {
			t.Errorf("%q 只是片段，该说未找到：%q", needle, output)
		}
	}
}

// --lookup-phone 与 --search / --dept 互斥：写错组合返回 2。
func TestRunContactsLookupPhoneRejectsBadCombinations(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() {
		code = RunContacts(cfg, Options{LookupPhone: "13900000003", Search: "王五"})
	})
	if code != 2 {
		t.Errorf("--lookup-phone 与 --search 一起用该返回 2，实际 %d", code)
	}
	if !strings.Contains(output, "不能一起用") {
		t.Errorf("该说明为什么不行：%q", output)
	}

	output = captureStdout(t, func() {
		code = RunContacts(cfg, Options{LookupPhone: "13900000003", Dept: "技术部"})
	})
	if code != 2 {
		t.Errorf("--lookup-phone 与 --dept 一起用该返回 2，实际 %d", code)
	}
	if !strings.Contains(output, "不能一起用") {
		t.Errorf("该说明为什么不行：%q", output)
	}
}

// --json 的精确反查：found 区分命中与否，people 始终是数组。
func TestRunContactsLookupPhoneJSON(t *testing.T) {
	cfg := contactsFixture(t)
	var code int
	output := captureStdout(t, func() {
		code = RunContacts(cfg, Options{LookupPhone: "13900000003", JSONOut: true})
	})
	if code != 0 {
		t.Fatalf("该返回 0，实际 %d（%q）", code, output)
	}
	var hit struct {
		Mode      string `json:"mode"`
		MatchKind string `json:"matchKind"`
		Found     bool   `json:"found"`
		Hint      string `json:"hint"`
		People    []struct {
			UserName string `json:"userName"`
			Phone    string `json:"phone"`
		} `json:"people"`
	}
	if err := json.Unmarshal([]byte(output), &hit); err != nil {
		t.Fatalf("输出该是合法 JSON：%v（%q）", err, output)
	}
	if hit.Mode != "lookup_phone" || hit.MatchKind != contacts.LookupPhoneMatchKind || !hit.Found {
		t.Fatalf("命中结构不对：%+v", hit)
	}
	if len(hit.People) != 1 || hit.People[0].UserName != "王五" || hit.People[0].Phone != "139****0003" {
		t.Fatalf("命中的人不对：%+v", hit.People)
	}
	if hit.Hint != "" {
		t.Errorf("命中时不该带未找到提示：%q", hit.Hint)
	}

	output = captureStdout(t, func() {
		code = RunContacts(cfg, Options{LookupPhone: "13700000000", JSONOut: true})
	})
	if code != 1 {
		t.Errorf("没命中时该返回 1，实际 %d", code)
	}
	var miss struct {
		Mode   string           `json:"mode"`
		Found  bool             `json:"found"`
		Hint   string           `json:"hint"`
		People []map[string]any `json:"people"`
	}
	if err := json.Unmarshal([]byte(output), &miss); err != nil {
		t.Fatalf("输出该是合法 JSON：%v（%q）", err, output)
	}
	if miss.Mode != "lookup_phone" || miss.Found {
		t.Fatalf("没命中时 found 该是 false：%+v", miss)
	}
	if miss.People == nil || len(miss.People) != 0 {
		t.Fatalf("没命中时 people 该是空数组：%v", miss.People)
	}
	if miss.Hint == "" {
		t.Fatalf("没命中时该带提示：%+v", miss)
	}
}

func TestBackfillNoDataDoesNotLogin(test *testing.T) {
	cfg, err := config.LoadFrom(test.TempDir() + "/.env")
	if err != nil {
		test.Fatal(err)
	}
	cfg.OwnContactID = "example"
	original := newPhoneResolver
	defer func() { newPhoneResolver = original }()
	newPhoneResolver = func(*config.Config) (contacts.FetchUserDetailFunc, error) {
		test.Fatal("无本地数据不应登录")
		return nil, nil
	}
	if _, _, err := syncMissingPhones(cfg); err == nil {
		test.Fatal("无数据不能报成功")
	}
}

func TestCLIPhoneOnDemand(test *testing.T) {
	cfg := contactsFixture(test)
	store, err := contacts.OpenStore(cfg.EnvFile)
	if err != nil {
		test.Fatal(err)
	}
	defer store.Close()
	if err := store.ReplaceAll([]contacts.Contact{{ContactID: "a", UserName: "示例甲"}, {ContactID: "b", UserName: "示例乙"}, {ContactID: "c", UserName: "其他"}}, nil, nil); err != nil {
		test.Fatal(err)
	}
	original := newPhoneResolver
	defer func() { newPhoneResolver = original }()
	prepared, calls := 0, 0
	newPhoneResolver = func(*config.Config) (contacts.FetchUserDetailFunc, error) {
		prepared++
		return func(id string) (*contacts.UserDetail, error) {
			calls++
			if id == "c" {
				test.Fatal("不能补查询范围外的号码")
			}
			return &contacts.UserDetail{UserID: id, PhoneNumber: map[string]string{"a": "13800000011", "b": "13800000012"}[id]}, nil
		}, nil
	}
	run := func(options Options) string {
		return captureStdout(test, func() {
			if RunContacts(cfg, options) != 0 {
				test.Error("查询应成功")
			}
		})
	}
	run(Options{ShowPhone: true})
	run(Options{Search: "示例"})
	if prepared != 0 {
		test.Fatal("查树或打码查询不应登录")
	}
	for _, jsonOut := range []bool{true, false} {
		output := run(Options{Search: "示例", ShowPhone: true, JSONOut: jsonOut})
		if !strings.Contains(output, "13800000011") || !strings.Contains(output, "13800000012") || prepared != 1 || calls != 2 {
			test.Fatal("只应登录一次且只补匹配到的缺号，后续使用本地缓存")
		}
	}
}
