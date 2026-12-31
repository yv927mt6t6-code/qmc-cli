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
	for _, rule := range []string{
		".page.open,#status-body,.config-groups,.form,.modal-body{display:grid;gap:24px",
		".grid{display:grid;gap:24px",
		".page>:empty",
	} {
		if !strings.Contains(source, rule) {
			t.Errorf("页面、分组和状态区块应统一间距，空消息不占位：%s", rule)
		}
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
	if !strings.Contains(source, "svg#art-defs{display:block;position:absolute}") {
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
		":focus-visible{outline:3px", "@media(prefers-reduced-motion:reduce)",
		"@media(max-width:580px)", ".responsive td[data-label]::before",
		"document.querySelector('.shell').inert=sidebarOpen", `aria-controls="sidebar"`,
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
		`id="today"`, `records.map(renderRecord)`, `item.clockTime`, `item.normalTime`,
		`item.clocked`, `item.address`, `id="start-checkin"`, `id="status-body"`,
		`class="notice ${kind}" role="alert"`, `class="empty"`, `class="chip mono"`,
		`role="dialog"`, `aria-modal="true"`, `id="confirm-overlay"`,
		`id="confirm-text"`, `!=='确认'`, `aria-live="polite"`,
	} {
		if !strings.Contains(source, expected) {
			t.Errorf("生产力布局或状态契约缺少：%s", expected)
		}
	}
}

func TestStatusCompletionSummaryUsesWorkDurationSuffix(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	_, summary, found := strings.Cut(source, "const summary=")
	if !found {
		t.Fatal("状态总览缺今日考勤汇总")
	}
	summary = strings.Split(summary, "\n")[0]
	if summary != `next?text(next.shift,'本场')+'尚未签到':'今日签到已完成'+text(s.work_duration,'');` {
		t.Fatalf("已完成文案未用同一句追加工时后缀：%s", summary)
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
	if !strings.Contains(login, `class="grid login-grid"`) ||
		!strings.Contains(source, ".login-grid{align-items:stretch}") ||
		!strings.Contains(source, ".login-grid .section{display:grid;grid-template-rows:auto 1fr auto}") ||
		!strings.Contains(source, "@media(max-width:760px){\n .checkin-grid .section,.login-grid .section{display:block}") {
		t.Fatal("登录页双栏应随较高卡片拉伸，单栏时卡片使用自然高度")
	}
	for _, expected := range []string{
		`class="workbench-hero"`, `<use href="#qmc-sunrise"/>`, `登录量子密信`,
		`本机工作台只保存考勤 token，不保存或回显密码。`,
		`账号凭据`, `登录状态`,
	} {
		if !strings.Contains(login, expected) {
			t.Fatalf("登录介绍卡缺少：%s", expected)
		}
	}
	if strings.Contains(login, "已登录") || !strings.Contains(login, `type="password"`) {
		t.Fatal("登录状态必须由接口决定，密码应使用密码输入框")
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
		`person.departments.some(item=>ids.has(item.id))`, `id="contact-search"`, `post('/api/contacts/phone'`,
		`button.setAttribute('aria-pressed'`, `view!==phoneView`, `if(activePage==='contacts')hidePhones()`,
		`class="sidebar-foot">命令行工作台`, `class="grid checkin-grid"`, `.checkin-grid,.login-grid{align-items:stretch}`,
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

func TestStaticPageGuardsCheckinAndSensitiveFields(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	for _, expected := range []string{
		`post('/api/checkin',{place,confirm:false})`,
		`data.result?.dryRun!==true||data.result.placeName!==place`,
		`$('place').addEventListener('change',renderCheckin)`,
		"function renderCheckin(){\n resetPreview()",
		`$('confirm-overlay').showModal()`,
		`if(!$('confirm-overlay').open||$('confirm-text').value.trim()!=='确认')return`,
		`input.type=item.secret?'password':'text'`,
		`input.value=item.set&&!item.secret?item.value:''`,
		`$('config-overlay').onclose=()=>$('config-edit-value').value=''`,
	} {
		if !strings.Contains(source, expected) {
			t.Errorf("缺少签到确认或敏感信息保护：%s", expected)
		}
	}
	_, submit, found := strings.Cut(source, "async function submitCheckin()")
	submit = strings.Split(submit, "function currentAttendanceMonth")[0]
	guard := strings.Index(submit, `if(!state.preview||state.preview.placeName!==$('place').value)return`)
	write := strings.Index(submit, `post('/api/checkin',{place,confirm:true,previewId})`)
	if !found || guard < 0 || write <= guard || strings.Count(source, "confirm:true") != 1 {
		t.Fatal("仅可在核对当前预检地点并明确确认后提交一次")
	}
	if strings.Contains(source, "show_phone") || strings.Count(source, "/api/schedule") != 1 ||
		!strings.Contains(source, "jsonFetch('/api/schedule')") {
		t.Fatal("组织架构禁止批量显示号码，定时任务只允许读取")
	}
	_, onsubmit, found := strings.Cut(source, "$('login-form').onsubmit=async event=>{")
	if !found || !strings.Contains(onsubmit, "if($('login-button').disabled)return;") ||
		!strings.Contains(source, `id="login-button" type="submit" disabled`) ||
		!strings.Contains(source, "$('login-form').addEventListener('input',updateLoginButton)") ||
		!strings.Contains(source, "loggingIn||!$('login-user').value.trim()||!$('login-password').value") ||
		!strings.Contains(onsubmit, "loggingIn=false;\n  updateLoginButton()") {
		t.Fatal("凭据为空、提交中或提交后密码清空时，登录按钮应保持禁用")
	}
}
