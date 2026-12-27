package web

import (
	"strings"
	"testing"

	"embed"
)

//go:embed static/index.html
var layoutStatic embed.FS

func TestStaticPageMaintainsUniformVerticalSpacing(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	if !strings.Contains(source, ".page>*+*{margin-top:24px}") {
		t.Fatal("页面顶层元素未统一使用 24px 垂直间距")
	}
	if strings.Contains(source, ".page>.section+.section") {
		t.Fatal("旧的顶层相邻选择器只覆盖部分卡片，会让配置清单与分组卡片相邻挤压")
	}
	if strings.Contains(source, ".status-body") {
		t.Fatal("状态容器只有 id，旧 class 选择器不会生效，会让考勤点卡片与上方卡片挤在一起")
	}
	if !strings.Contains(source, "#status-body>.section{margin-top:24px}") {
		t.Fatal("状态页相邻卡片未统一使用 24px 垂直间距")
	}
	for _, expected := range []string{`id="page-configs"`, `id="config-groups"`, `id="config-message"`} {
		if !strings.Contains(source, expected) {
			t.Fatalf("配置页缺关键布局节点：%s", expected)
		}
	}
}

func TestStaticPageKeepsBrandHeadingAtViewportTop(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	if !strings.Contains(source, "svg#art-defs{display:block}") {
		t.Fatal("隐藏的 SVG 定义不应占据标题上方的行盒空白")
	}
	if !strings.Contains(source, ".brand{min-height:var(--topbar-h)") || !strings.Contains(source, ".topbar{position:sticky;top:0;height:var(--topbar-h)") {
		t.Fatal("品牌标题与顶栏应继续共用统一高度")
	}
}

func TestStaticPageUsesLightProductivityTheme(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	for _, expected := range []string{
		"color-scheme:light",
		"--bg:#f4f7fb", "--fg:#162b48", "--muted:#546983",
		"--primary:#245ad6", "--accent:#087e69",
		"--shadow-soft:", "--shadow-card:",
	} {
		if !strings.Contains(source, expected) {
			t.Errorf("浅色主题缺少定义：%s", expected)
		}
	}
}

func TestStaticPageKeepsInlineSunriseBanner(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	for _, expected := range []string{
		`id="art-defs"`, `<symbol id="qmc-sunrise"`, `aria-label="原创插画：山湖日出"`,
		`href="#qmc-sunrise"`, `class="workbench-hero"`,
	} {
		if !strings.Contains(source, expected) {
			t.Errorf("横幅契约缺少：%s", expected)
		}
	}
}

func TestStaticPageKeepsProductivityLayoutAndStates(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	for _, expected := range []string{
		`class="workbench-hero-body"`,
		`id="status-kpis"`, `id="status-body"`,
		`class="notice ${kind}" role="alert"`, `class="empty"`, `class="chip mono"`,
		`role="dialog"`, `aria-modal="true"`, `id="confirm-overlay"`,
		`id="confirm-text"`, `!=='确认'`, `aria-live="polite"`,
	} {
		if !strings.Contains(source, expected) {
			t.Errorf("生产力布局或状态契约缺少：%s", expected)
		}
	}
}

func TestLoginPageUsesWorkbenchHeroBanner(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	for _, expected := range []string{
		`id="page-login"`, `id="login-user"`, `id="login-password"`, `id="login-button"`,
		`id="login-detail"`, `aria-hidden="true"`,
	} {
		if !strings.Contains(source, expected) {
			t.Errorf("登录页缺少平铺布局或品牌点缀：%s", expected)
		}
	}
	_, login, found := strings.Cut(source, `id="page-login"`)
	if !found {
		t.Fatal("登录页不存在")
	}
	login = strings.Split(login, "</section>")[0]
	if strings.Contains(login, `<aside`) || strings.Contains(login, `login-layout`) || strings.Contains(login, `login-banner`) {
		t.Fatal("登录页不应保留左栏布局或独立横幅样式")
	}
	if strings.Contains(login, `login-intro`) {
		t.Fatal("登录页不应保留左栏插画卡片")
	}
	if !strings.Contains(login, `class="workbench-hero"`) {
		t.Fatal("登录页应使用与状态总览一致的通栏横幅")
	}
	if strings.Contains(login, `class="grid form"`) == false {
		t.Fatal("登录页下方应是总览双栏卡片布局")
	}
	for _, expected := range []string{
		`class="workbench-hero"`, `<use href="#qmc-sunrise"/>`, `从山湖清晨开始`,
		`本机工作台只保存考勤 token，不保存或回显密码。`,
		`账号凭据`, `登录状态`,
	} {
		if !strings.Contains(login, expected) {
			t.Fatalf("登录介绍卡缺少：%s", expected)
		}
	}
	if strings.Count(login, `class="section"`) != 2 {
		t.Fatalf("登录页横幅下应有账号凭据和登录状态两个区块：%s", login)
	}
}

func TestContactsPageUsesLocalDirectory(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	for _, expected := range []string{
		`data-page="contacts"`, `id="page-contacts"`, `contacts:'组织架构'`,
		`if(name==='contacts')loadContacts()`, `jsonFetch('/api/contacts')`,
		`id="department-tree"`, `class="dept-id">${escapeHTML(node.id)}`,
		`id="contacts-list"`, `id="contacts-recursive" checked`,
		`person.departments.some(item=>ids.has(item.id))`, `escapeHTML(text(person.phone))`,
		`$('contacts-refresh').addEventListener('click',loadContacts)`,
	} {
		if !strings.Contains(source, expected) {
			t.Errorf("组织架构页缺少：%s", expected)
		}
	}
}

func TestConfigRowsUseActualSetStateColor(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	_, configLoader, found := strings.Cut(source, "async function loadConfigs()")
	if !found {
		t.Fatal("配置页缺加载器")
	}
	configLoader = strings.Split(configLoader, "function page(")[0]
	for _, expected := range []string{
		`class="pill ${item.set?'ok':'neutral'}"`,
		`<i aria-hidden="true"></i>${item.set?'已设置':'未设置'}`,
	} {
		if !strings.Contains(configLoader, expected) {
			t.Fatalf("配置项状态标签未按 set 状态使用既有语义色：%s", expected)
		}
	}
	if strings.Contains(configLoader, `class="pill neutral">${item.set`) {
		t.Fatal("配置项状态标签固定用 neutral，会掩盖已设置状态")
	}
}

func TestReapplyPageIsPreviewOnly(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	for _, expected := range []string{
		`data-page="reapply"`, `id="page-reapply"`, `id="reapply-month"`, `id="reapply-reason"`,
		`id="reapply-preview"`, `/api/reapply-preview`, `不会提交补卡申请`, `不写入本机防重记录`,
		`local_status`, `status==='可申请'`, `没有符合条件的缺卡记录`,
	} {
		if !strings.Contains(source, expected) {
			t.Errorf("补卡预检页缺少：%s", expected)
		}
	}
	reapply := strings.Split(source, "function renderReapply")[1]
	reapply = strings.Split(reapply, "function resetReapply")[0]
	if strings.Contains(reapply, `confirm:true`) || strings.Contains(reapply, `submit`) {
		t.Fatal("补卡页面不得出现确认或提交字段")
	}
}

func TestReapplyPeopleUseStructuredRoles(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	_, helper, found := strings.Cut(source, "function reapplyPeople")
	if !found {
		t.Fatal("补卡页面缺审批人辅助函数")
	}
	helper = strings.Split(helper, "function renderReapply")[0]
	if strings.Contains(helper, "操作人：") {
		t.Fatal("审批与抄送不能共用「操作人」标签")
	}
	for _, expected := range []string{
		"`${label}：${operators}`",
		`reapplyPeople(row.approval,'审批人')`, `reapplyPeople(row.cc,'抄送人')`,
		"text(people?.status,'未核实')",
	} {
		if !strings.Contains(helper+strings.Split(source, "function reapplyPeople")[1], expected) {
			t.Errorf("补卡人员展示缺少：%s", expected)
		}
	}
	if approval := strings.Index(source, `reapplyPeople(row.approval,'审批人')`); approval < 0 {
		t.Fatal("审批人标签未绑定 approval 字段")
	} else if cc := strings.Index(source, `reapplyPeople(row.cc,'抄送人')`); cc < approval {
		t.Fatal("抄送人标签未绑定 cc 字段")
	}
	if strings.Contains(source, "候选：${candidates}") || strings.Contains(source, "candidates") {
		t.Fatal("补卡网页结果不应展示候选人")
	}
}

// 定时任务指向的二进制没了时，面板要显示「已失效」，不能还说「已安装」。
func TestSchedulePageShowsStaleState(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	_, loader, found := strings.Cut(source, "async function loadSchedule()")
	if !found {
		t.Fatal("定时任务页缺加载器")
	}
	loader = strings.Split(loader, "function page(")[0]
	for _, expected := range []string{"s.stale", "已失效", "stale?'bad'"} {
		if !strings.Contains(loader, expected) {
			t.Fatalf("定时任务页缺失效态展示（%s）：%s", expected, loader)
		}
	}
}

// 面板要能看出任务此刻在不在跑：在跑时显示「运行中」并带上进程号。
func TestSchedulePageShowsRunningState(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	_, loader, found := strings.Cut(source, "async function loadSchedule()")
	if !found {
		t.Fatal("定时任务页缺加载器")
	}
	loader = strings.Split(loader, "function page(")[0]
	for _, expected := range []string{"s.running", "运行中", "未运行"} {
		if !strings.Contains(loader, expected) {
			t.Fatalf("定时任务页缺运行状态展示（%s）：%s", expected, loader)
		}
	}
}
