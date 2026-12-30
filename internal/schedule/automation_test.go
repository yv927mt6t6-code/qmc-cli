package schedule

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/runstore"
)

// 固定时钟：2026-12-30 周三 19:25，用来验证跨日 / 跨月 / 跨年的日期边界。
var automationFixed = time.Date(2026, 12, 30, 19, 25, 0, 0, time.Local)

// automationFixture 是自动化管理子命令的隔离环境：临时 HOME、临时 .env、固定时钟、假体检。
type automationFixture struct {
	t         *testing.T
	project   string
	cfg       *config.Config
	store     *runstore.Store
	inspect   Inspection
	dayTypes  map[string]bool
	workdayFn func(*config.Config, time.Time) (bool, string)
	queries   int
}

func newAutomationFixture(t *testing.T) *automationFixture {
	t.Helper()
	project := fakeRuntimeDir(t)
	fakeHome(t)
	fixture := &automationFixture{t: t, project: project, dayTypes: map[string]bool{}}
	fixture.cfg = testConfig(project)
	fixture.cfg.MorningSlotEndHour = config.DefaultMorningSlotEndHour
	fixture.cfg.Phone = "13800000000"
	store, err := runstore.Open(fixture.cfg.EnvFile)
	if err != nil {
		t.Fatal(err)
	}
	fixture.store = store
	originalNow, originalInspect, originalType := automationNow, nextInspect, nextDayType
	automationNow = func() time.Time { return automationFixed }
	nextInspect = func(*config.Config) Inspection { return fixture.inspect }
	nextDayType = func(cfg *config.Config, date time.Time) (bool, string) {
		fixture.queries++
		return fixture.workdayFn(cfg, date)
	}
	t.Cleanup(func() {
		automationNow, nextInspect, nextDayType = originalNow, originalInspect, originalType
		_ = store.Close()
	})
	fixture.workdayFn = func(_ *config.Config, date time.Time) (bool, string) {
		// 周六 2027-01-02 按调休上班算，其余按周一至周五。
		if date.Format(time.DateOnly) == "2027-01-02" {
			return true, "工作日（调休）"
		}
		switch date.Weekday() {
		case time.Saturday, time.Sunday:
			return false, "休息日"
		}
		return true, "工作日"
	}
	fixture.inspect = Inspection{Backend: "launchd", Installed: true, Loaded: true,
		Triggers: []clock.Clock{{Hour: 8, Minute: 15}, {Hour: 19, Minute: 20}}}
	return fixture
}

// run 执行一条 qmc schedule 子命令并收集标准输出。
func (f *automationFixture) run(action string, options Options) (int, string) {
	f.t.Helper()
	code := 0
	output := captureOutput(f.t, func() { code = Command(f.cfg, action, options) })
	return code, output
}

// seed 写入一条执行记录；ended 为空表示没收尾。
func (f *automationFixture) seed(started time.Time, ended time.Time, outcome string, pid int) {
	f.t.Helper()
	id, err := f.store.StartRun(f.cfg.AccountKey(), runstore.Run{StartedAt: started, Version: "v1.9.0-example", PID: pid,
		Slot: runstore.ShiftOnDuty, WaitSeconds: 120, PlannedAt: started.Add(2 * time.Minute)})
	if err != nil {
		f.t.Fatal(err)
	}
	if ended.IsZero() {
		return
	}
	if err := f.store.FinishRun(f.cfg.AccountKey(), runstore.Run{ID: id, EndedAt: ended, Outcome: outcome,
		Slot: runstore.ShiftOnDuty, Submit: "已提交", Review: "复查已确认", Notify: "已发送"}); err != nil {
		f.t.Fatal(err)
	}
}

func TestScheduleHistoryDefaultsAndFilters(t *testing.T) {
	fixture := newAutomationFixture(t)
	// 固定时钟 12-30 19:25；--days 7 回看到 12-24 零点。
	fixture.seed(time.Date(2026, 12, 30, 8, 15, 0, 0, time.Local), time.Date(2026, 12, 30, 8, 21, 0, 0, time.Local), runstore.StatusSuccess, 111)
	fixture.seed(time.Date(2026, 12, 29, 19, 20, 0, 0, time.Local), time.Date(2026, 12, 29, 19, 22, 0, 0, time.Local), runstore.StatusUnconfirmed, 112)
	fixture.seed(time.Date(2026, 12, 28, 8, 15, 0, 0, time.Local), time.Date(2026, 12, 28, 8, 16, 0, 0, time.Local), runstore.StatusFailed, 113)
	fixture.seed(time.Date(2026, 12, 27, 8, 15, 0, 0, time.Local), time.Time{}, "", 114)
	fixture.seed(time.Date(2026, 12, 20, 8, 15, 0, 0, time.Local), time.Date(2026, 12, 20, 8, 16, 0, 0, time.Local), runstore.StatusSkipped, 115)

	code, output := fixture.run("history", Options{})
	if code != 0 {
		t.Fatalf("history 退出码 %d：%s", code, output)
	}
	for _, want := range []string{"最近 7 天：2026-12-24 至 2026-12-30", "成功", "未确认", "失败", "未完成", "等待 120 秒", "v1.9.0-example", "不会倒推", "没有记录不等于当时未启动"} {
		if !strings.Contains(output, want) {
			t.Errorf("history 输出缺少 %q：\n%s", want, output)
		}
	}
	if strings.Contains(output, "2026-12-20") {
		t.Errorf("范围外的记录不该出现：\n%s", output)
	}

	code, output = fixture.run("history", Options{Last: true})
	if code != 0 || strings.Count(output, "#") != 1 || !strings.Contains(output, "2026-12-30 08:15:00") {
		t.Errorf("--last 应只留最新一条：%d\n%s", code, output)
	}

	code, output = fixture.run("history", Options{Failed: true})
	if code != 0 || strings.Contains(output, "复查已确认（") && strings.Contains(output, "成功\n") || strings.Contains(output, "2026-12-30 08:15") || !strings.Contains(output, "2026-12-29 19:20") {
		t.Errorf("--failed 只留失败、未确认与未完成：%d\n%s", code, output)
	}
	if strings.Contains(output, "2026-12-27") == false {
		t.Errorf("未完成也属于 --failed：\n%s", output)
	}

	code, output = fixture.run("history", Options{Days: 2, JSON: true})
	var report historyReport
	if code != 0 || json.Unmarshal([]byte(output), &report) != nil {
		t.Fatalf("--json 应输出合法 JSON：%d\n%s", code, output)
	}
	if report.Days != 2 || report.From != "2026-12-29" || len(report.Runs) != 2 || report.Runs[0].Status != "success" || report.Runs[1].Status != "unconfirmed" {
		t.Errorf("--days 2 的 JSON 报告不对：%+v", report)
	}
	if len(report.Account) != 12 || report.Runs[0].PID != 111 || report.Runs[0].Wait != 120 {
		t.Errorf("记录字段不对：%+v", report.Runs[0])
	}

	// 账号隔离：另一个账号看不到这些记录。
	other := *fixture.cfg
	other.Phone = "13900000000"
	code, output = fixture.run("history", Options{})
	_ = other
	fixture.cfg.Phone = "13900000000"
	code, output = fixture.run("history", Options{})
	if code != 0 || !strings.Contains(output, "没有符合条件") || strings.Contains(output, "#1") {
		t.Errorf("别的账号不该看到执行记录：%d\n%s", code, output)
	}

	for _, item := range []struct {
		options Options
		want    string
	}{
		{Options{Days: -1}, "--days 应为 1-90"},
		{Options{Days: 91}, "--days 应为 1-90"},
		{Options{Today: true}, "只接受"},
		{Options{From: "2026-12-30"}, "只接受"},
	} {
		if code, output := fixture.run("history", item.options); code != 2 || !strings.Contains(output, item.want) {
			t.Errorf("history %+v 应被拒绝（%s）：%d\n%s", item.options, item.want, code, output)
		}
	}
}

func TestSchedulePauseResumeAndRules(t *testing.T) {
	fixture := newAutomationFixture(t)
	account := fixture.cfg.AccountKey()

	code, output := fixture.run("rules", Options{})
	if code != 0 || !strings.Contains(output, "没有生效中的暂停规则") {
		t.Fatalf("初始不该有规则：%d\n%s", code, output)
	}

	code, output = fixture.run("pause", Options{Today: true, Reason: "示例理由"})
	if code != 0 || !strings.Contains(output, "2026-12-30（全天）") || !strings.Contains(output, "示例理由") ||
		!strings.Contains(output, "手动签到（qmc att checkin）不受影响") || !strings.Contains(output, "qmc schedule resume") {
		t.Fatalf("pause --today 输出不对：%d\n%s", code, output)
	}
	// 相同规则不重复添加。
	if code, output = fixture.run("pause", Options{From: "2026-12-30"}); code != 0 || !strings.Contains(output, "没有重复添加") {
		t.Fatalf("相同规则不该重复：%d\n%s", code, output)
	}
	// 跨月跨年：从 12-31 到 01-02，只暂停下班。
	if code, output = fixture.run("pause", Options{From: "2026-12-31", To: "2027-01-02", Shift: "下班"}); code != 0 ||
		!strings.Contains(output, "2026-12-31 至 2027-01-02（下班）") || !strings.Contains(output, "--shift 下班") {
		t.Fatalf("跨年范围 + 场次输出不对：%d\n%s", code, output)
	}
	// --tomorrow 落在 12-31。
	if code, output = fixture.run("pause", Options{Tomorrow: true, Shift: "上班"}); code != 0 || !strings.Contains(output, "2026-12-31（上班）") {
		t.Fatalf("--tomorrow 输出不对：%d\n%s", code, output)
	}

	code, output = fixture.run("rules", Options{})
	for _, want := range []string{"3 条", "2026-12-30 至 2026-12-30（全天）", "2026-12-31 至 2027-01-02（下班）", "2026-12-31 至 2026-12-31（上班）"} {
		if code != 0 || !strings.Contains(output, want) {
			t.Errorf("rules 输出缺少 %q：%d\n%s", want, code, output)
		}
	}
	if code, output = fixture.run("rules", Options{JSON: true}); code != 0 {
		t.Fatalf("rules --json：%d\n%s", code, output)
	}
	var report rulesReport
	if err := json.Unmarshal([]byte(output), &report); err != nil || len(report.Rules) != 3 || report.Rules[2].Shift != "下班" || report.Rules[2].To != "2027-01-02" {
		t.Errorf("rules JSON 不对：%v %s", err, output)
	}

	// resume 整天：今天恢复。
	if code, output = fixture.run("resume", Options{Today: true}); code != 0 || !strings.Contains(output, "已解除 1 条") {
		t.Fatalf("resume --today：%d\n%s", code, output)
	}
	// resume 只恢复下班：跨年规则收窄，12-31 与 01-02 的上班仍暂停。
	if code, output = fixture.run("resume", Options{From: "2027-01-01", To: "2027-01-01", Shift: "下班"}); code != 0 || !strings.Contains(output, "已解除 1 条") {
		t.Fatalf("resume 场次收窄：%d\n%s", code, output)
	}
	rules, err := fixture.store.ListPauses(account, "2026-12-31")
	if err != nil || len(rules) != 3 {
		t.Fatalf("收窄后应剩 3 条规则：%v %v", rules, err)
	}
	// 范围外的 12-31 与 01-02 下班仍暂停；范围外的 12-31 上班未受影响；01-01 不再有规则。
	spans := map[string]bool{}
	for _, rule := range rules {
		spans[rule.From+".."+rule.To+"#"+runstore.ShiftText(rule.Shift)] = true
	}
	if !spans["2026-12-31..2026-12-31#上班"] || !spans["2026-12-31..2026-12-31#下班"] || !spans["2027-01-02..2027-01-02#下班"] || len(spans) != 3 {
		t.Errorf("只恢复 01-01 的下班不应放行范围外日期：%+v", rules)
	}
	if matched := runstore.MatchingPauses(rules, "2026-12-31", runstore.ShiftOffDuty); len(matched) != 1 {
		t.Errorf("12-31 的下班应仍然暂停：%+v", matched)
	}
	// 范围内没有规则时提示并返回非零。
	if code, output = fixture.run("resume", Options{Today: true}); code != 1 || !strings.Contains(output, "没有生效中的暂停规则") {
		t.Fatalf("resume 空范围：%d\n%s", code, output)
	}

	// 账号隔离：别的账号既看不到也解除不了本账号的规则。
	fixture.cfg.Phone = "13900000000"
	if code, output = fixture.run("rules", Options{}); code != 0 || !strings.Contains(output, "没有生效中的暂停规则") {
		t.Errorf("别的账号不该看到规则：%d\n%s", code, output)
	}
	if code, _ = fixture.run("resume", Options{From: "2026-12-31", To: "2027-01-02"}); code != 1 {
		t.Errorf("别的账号解除不到本账号的规则：%d", code)
	}
	fixture.cfg.Phone = "13800000000"
	if rules, _ = fixture.store.ListPauses(account, "2026-12-31"); len(rules) != 3 {
		t.Errorf("本账号规则不该被别的账号解除：%+v", rules)
	}

	// 非法参数一律提前拒绝，不写库。
	before := len(mustListPauses(t, fixture.store, account))
	for _, item := range []struct {
		action  string
		options Options
		want    string
	}{
		{"pause", Options{Today: true, Tomorrow: true}, "只能指定一个范围"},
		{"pause", Options{Today: true, From: "2026-12-30"}, "只能指定一个范围"},
		{"pause", Options{To: "2026-12-31"}, "--to 要和 --from 一起用"},
		{"pause", Options{}, "只能指定一个范围"},
		{"pause", Options{From: "2026/12/31"}, "YYYY-MM-DD"},
		{"pause", Options{From: "2026-02-30"}, "YYYY-MM-DD"},
		{"pause", Options{From: "2027-01-02", To: "2027-01-01"}, "不能晚于"},
		{"pause", Options{From: "2026-12-28", To: "2026-12-29"}, "已经过去"},
		{"pause", Options{Today: true, Shift: "中班"}, "--shift 只接受"},
		{"pause", Options{Today: true, Reason: "两行\n理由"}, "只能写一行"},
		{"pause", Options{Today: true, Days: 3}, "只接受"},
		{"pause", Options{Today: true, JSON: true}, "只接受"},
		{"pause", Options{Today: true, DaysSet: true}, "只接受"},
		{"pause", Options{Today: true, At: "08:15,19:20"}, "--at 只用于"},
		{"pause", Options{Today: true, Force: true}, "--force 只用于"},
		{"resume", Options{Today: true, Reason: "x"}, "--reason 只用于"},
		{"resume", Options{Tomorrow: true, Days: 1}, "只接受"},
		{"rules", Options{Today: true}, "只接受"},
		{"rules", Options{Days: 1}, "只接受"},
		{"next", Options{Days: 32}, "--days 应为 1-31"},
		{"next", Options{Today: true}, "只接受"},
	} {
		if code, output := fixture.run(item.action, item.options); code != 2 || !strings.Contains(output, item.want) {
			t.Errorf("%s %+v 应被拒绝（%s）：%d\n%s", item.action, item.options, item.want, code, output)
		}
	}
	if after := len(mustListPauses(t, fixture.store, account)); after != before {
		t.Errorf("非法参数不该写库：%d -> %d", before, after)
	}
	// 范围一头在过去、一头在未来是合法的：过去的日期不生效，未来照常暂停。
	if code, output = fixture.run("pause", Options{From: "2026-12-29", To: "2027-01-01"}); code != 0 || !strings.Contains(output, "2026-12-29 至 2027-01-01（全天）") {
		t.Errorf("跨到过去的范围应被接受：%d\n%s", code, output)
	}
	if code, _ = fixture.run("resume", Options{From: "2026-12-29", To: "2027-01-01"}); code != 0 {
		t.Errorf("解除跨到过去的范围：%d", code)
	}
	// 到期自动失效：把时钟拨到 2027-01-03，所有规则都过期。
	automationNow = func() time.Time { return time.Date(2027, 1, 3, 9, 0, 0, 0, time.Local) }
	if code, output = fixture.run("rules", Options{}); code != 0 || !strings.Contains(output, "没有生效中的暂停规则") {
		t.Errorf("到期规则应自动失效：%d\n%s", code, output)
	}
}

func mustListPauses(t *testing.T, store *runstore.Store, account string) []runstore.PauseRule {
	t.Helper()
	rules, err := store.ListPauses(account, automationNow().Format(time.DateOnly))
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func TestScheduleNextUsesInstalledTriggers(t *testing.T) {
	fixture := newAutomationFixture(t)
	// 未安装：计划未知，退出码 1，不猜默认时刻。
	fixture.inspect = Inspection{Backend: "launchd"}
	code, output := fixture.run("next", Options{})
	if code != 1 || !strings.Contains(output, "未安装") || strings.Contains(output, "08:15") {
		t.Fatalf("未安装时须明确说明计划未知：%d\n%s", code, output)
	}
	if code, output = fixture.run("next", Options{JSON: true}); code != 1 {
		t.Fatalf("未安装 JSON 也应返回 1：%d\n%s", code, output)
	}
	var unknown nextReport
	if json.Unmarshal([]byte(output), &unknown) != nil || unknown.PlanKnown || unknown.Next != nil || !strings.Contains(unknown.Note, "未安装") {
		t.Fatalf("未安装 JSON 不对：%s", output)
	}

	// 已安装：19:25 已过两个触发时刻，下一次是明天 08:15 上班卡。
	fixture.inspect = Inspection{Backend: "launchd", Installed: true, Loaded: true,
		Triggers: []clock.Clock{{Hour: 8, Minute: 15}, {Hour: 19, Minute: 20}}}
	code, output = fixture.run("next", Options{})
	if code != 0 || !strings.Contains(output, "下一次计划：2026-12-31（周四）08:15 唤醒，上班卡") ||
		!strings.Contains(output, "不是实际打卡时间") || strings.Contains(output, "自 2026") {
		t.Fatalf("next 默认输出不对：%d\n%s", code, output)
	}

	// --days 3 逐日：12-30 今天时间已过、12-31 正常、01-01 周五正常、01-02 周六调休。
	code, output = fixture.run("next", Options{Days: 4})
	for _, want := range []string{"2026-12-30 周三", "时间已过", "2026-12-31 周四", "2027-01-01 周五", "2027-01-02 周六", "调休", "计划执行"} {
		if code != 0 || !strings.Contains(output, want) {
			t.Errorf("next --days 输出缺少 %q：%d\n%s", want, code, output)
		}
	}
	if strings.Contains(output, "非工作日，唤醒后跳过") {
		t.Errorf("调休上班日不该被当成非工作日：\n%s", output)
	}

	// 暂停明天上班 + 周六全天后，下一次变成明天 19:20 的下班卡。
	if code, output = fixture.run("pause", Options{Tomorrow: true, Shift: "上班"}); code != 0 {
		t.Fatal(output)
	}
	if code, output = fixture.run("pause", Options{From: "2027-01-02"}); code != 0 {
		t.Fatal(output)
	}
	if code, output = fixture.run("next", Options{}); code != 0 || !strings.Contains(output, "2026-12-31（周四）19:20 唤醒，下班卡") {
		t.Fatalf("暂停后下一次计划应顺延：%d\n%s", code, output)
	}
	if code, output = fixture.run("next", Options{Days: 4}); code != 0 || !strings.Contains(output, "已暂停（规则 #1）") {
		t.Fatalf("逐日预览应标出暂停：%d\n%s", code, output)
	}

	code, output = fixture.run("next", Options{Days: 2, JSON: true})
	var report nextReport
	if code != 0 || json.Unmarshal([]byte(output), &report) != nil {
		t.Fatalf("next --json：%d\n%s", code, output)
	}
	if !report.PlanKnown || report.Next == nil || report.Next.Date != "2026-12-31" || report.Next.Time != "19:20" ||
		len(report.Days) != 2 || len(report.Days[1].Runs) != 2 || !report.Days[1].Runs[0].Paused || report.Days[1].Runs[1].Paused || !report.Days[0].Runs[0].Past {
		t.Errorf("next JSON 不对：%+v", report)
	}
	// 未指定天数只看下一次。显式零值属于参数错误。
	if code, _ = fixture.run("next", Options{Days: 0}); code != 0 {
		t.Errorf("默认计划：%d", code)
	}

	if code, _ = fixture.run("next", Options{DaysSet: true}); code != 2 {
		t.Fatal("显式零天数")
	}
	// 规则库读不出来时暂停状态标为未知，不猜「没暂停」。
	if err := os.Remove(filepath.Join(fixture.project, "runs.data")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(fixture.project, "runs.data"), 0o700); err != nil {
		t.Fatal(err)
	}
	code, output = fixture.run("next", Options{Days: 1})
	if code != 1 || !strings.Contains(output, "暂停状态未知") || !strings.Contains(output, "暂停规则读取失败") {
		t.Errorf("规则读不出来须标未知：%d\n%s", code, output)
	}
}

// 原有调度入口不接受自动化参数；自动化子命令不碰系统定时任务。
func TestLegacyScheduleActionsKeepTheirContract(t *testing.T) {
	fixture := newAutomationFixture(t)
	for _, item := range []struct {
		action  string
		options Options
	}{
		{"status", Options{Days: 3}},
		{"check", Options{JSON: true}},
		{"print", Options{Last: true}},
		{"install", Options{Today: true}},
		{"uninstall", Options{Reason: "x"}},
	} {
		if code, output := fixture.run(item.action, item.options); code != 2 || !strings.Contains(output, "只用于 qmc schedule history") {
			t.Errorf("%s 不该接受自动化参数：%d\n%s", item.action, code, output)
		}
	}
	code, output := fixture.run("", Options{})
	if code != 2 || !strings.Contains(output, "qmc schedule history") || !strings.Contains(output, "qmc schedule pause") {
		t.Errorf("用法里要列出自动化子命令：%d\n%s", code, output)
	}
	// 未知的子命令同样只给用法。
	if code, _ = fixture.run("pausee", Options{Today: true}); code != 2 {
		t.Errorf("未知子命令退出码：%d", code)
	}
}

func TestNextAvailabilityAndSlotByTime(t *testing.T) {
	f := newAutomationFixture(t)
	read := func(code int) nextReport {
		t.Helper()
		got, out := f.run("next", Options{JSON: true, Days: 2})
		var r nextReport
		if got != code || json.Unmarshal([]byte(out), &r) != nil {
			t.Fatalf("code=%d %s", got, out)
		}
		return r
	}
	for _, failure := range []Inspection{{Installed: true}, {Installed: true, Loaded: true, Stale: true}, {Installed: true, Loaded: true, Error: "示例体检失败"}} {
		failure.Triggers = f.inspect.Triggers
		f.inspect = failure
		if r := read(1); r.Next != nil || r.PlanKnown || len(r.Triggers) == 0 || f.queries != 0 {
			t.Fatalf("不可运行的计划 %+v", r)
		}
	}
	f.inspect = Inspection{Installed: true, Loaded: true, Triggers: []clock.Clock{{Hour: 19, Minute: 20}}}
	if code, out := f.run("pause", Options{Tomorrow: true, Shift: "下班"}); code != 0 {
		t.Fatal(out)
	}
	r := read(0)
	if r.Next == nil || r.Next.Date != "2027-01-01" || r.Next.Shift != "下班" || !r.Days[1].Runs[0].Paused || f.queries != 3 {
		t.Fatalf("单晚场 %+v 查询 %d 次", r, f.queries)
	}
	f.inspect.Triggers = []clock.Clock{{Hour: 10}, {Hour: 8}}
	f.queries = 0
	r = read(0)
	if r.Next == nil || r.Next.Time != "08:00" || r.Days[1].Runs[1].Shift != "上班" || f.queries != 2 {
		t.Fatalf("乱序同场 %+v 查询 %d 次", r, f.queries)
	}
	f.cfg.EnvFile = ""
	if r = read(1); !r.PauseUnknown || r.Next != nil || !r.Days[1].Runs[0].Unknown {
		t.Fatalf("暂停未知 %+v", r)
	}
}
