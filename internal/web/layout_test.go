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
	for _, expected := range []string{`id="page-configs"`, `id="config-groups"`, `id="config-message"`} {
		if !strings.Contains(source, expected) {
			t.Fatalf("配置页缺关键布局节点：%s", expected)
		}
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
		`href="#qmc-sunrise"`, `class="workbench-hero"`, `class="login-banner"`,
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
		`class="workbench-hero-body"`, `class="login-banner-body"`,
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
