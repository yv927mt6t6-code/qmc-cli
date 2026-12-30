package runstore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 用例里全部是虚构数据：账号只是摘要，时间为固定时钟。
var fixedNow = time.Date(2026, 12, 30, 19, 25, 0, 0, time.UTC)

func openTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := Open(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, dir
}

func TestOpenRejectsUnknownEnvFile(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Fatal("不知道 .env 在哪时不该把记录库建到当前目录")
	}
	if _, err := Open("  "); err == nil {
		t.Fatal("空白的路径也要拒绝")
	}
}

func TestOpenCreatesPrivateFileNextToEnv(t *testing.T) {
	_, dir := openTestStore(t)
	info, err := os.Stat(filepath.Join(dir, "runs.data"))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("记录库权限应为 600，实际 %o", mode)
	}
}

func TestRunStatusDependsOnEndAndProcess(t *testing.T) {
	store, _ := openTestStore(t)
	account := "account-a"
	finished, err := store.StartRun(account, Run{StartedAt: fixedNow, Version: "1.9.0", PID: 4242, Slot: ShiftOnDuty})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(account, Run{ID: finished, StartedAt: fixedNow, EndedAt: fixedNow.Add(time.Minute),
		Outcome: StatusSuccess, Slot: ShiftOnDuty, Submit: "已提交", Review: "已确认 08:21", Notify: "已发送"}); err != nil {
		t.Fatal(err)
	}
	interrupted, err := store.StartRun(account, Run{StartedAt: fixedNow.Add(time.Hour), PID: 7})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.StartRun(account, Run{StartedAt: fixedNow.Add(2 * time.Hour), PID: 8})
	if err != nil {
		t.Fatal(err)
	}
	alive := func(pid int) bool { return pid == 8 }
	runs, err := store.ListRuns(account, RunFilter{Since: fixedNow.Add(-time.Second)}, fixedNow.Add(3*time.Hour), alive)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 3 {
		t.Fatalf("应有 3 条记录，实际 %d", len(runs))
	}
	// 倒序：最新在前。
	statuses := []string{runs[0].Status(fixedNow, alive), runs[1].Status(fixedNow, alive), runs[2].Status(fixedNow, alive)}
	if statuses[0] != StatusRunning || statuses[1] != StatusIncomplete || statuses[2] != StatusSuccess {
		t.Fatalf("结果应为 运行中/未完成/成功，实际 %v", statuses)
	}
	if runs[2].ID != interrupted-1 || runs[2].Review != "已确认 08:21" || runs[2].Version != "1.9.0" || runs[2].PID != 4242 {
		t.Fatalf("收尾字段没有写回：%+v", runs[2])
	}
	if runs[1].ID != interrupted {
		t.Fatalf("被打断的记录编号错了：%+v", runs[1])
	}
	// 启动太久、进程号又被别的进程复用时，不能再算运行中。
	if runs[0].Status(fixedNow.Add(10*time.Hour), alive) != StatusIncomplete {
		t.Fatal("超过时限的未收尾记录应算未完成")
	}
	if text := StatusText(StatusUnconfirmed); text != "未确认" {
		t.Fatalf("未确认的说明错了：%q", text)
	}
}

func TestListRunsFilters(t *testing.T) {
	store, _ := openTestStore(t)
	account := "account-filters"
	for index, outcome := range []string{StatusSkipped, StatusFailed, StatusSuccess, StatusUnconfirmed} {
		id, err := store.StartRun(account, Run{StartedAt: fixedNow.Add(time.Duration(index) * time.Hour), PID: 0})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.FinishRun(account, Run{ID: id, EndedAt: fixedNow, Outcome: outcome, Reason: "示例原因"}); err != nil {
			t.Fatal(err)
		}
	}
	_, err := store.StartRun(account, Run{StartedAt: fixedNow.Add(5 * time.Hour), PID: 0})
	if err != nil {
		t.Fatal(err)
	}
	since := fixedNow.Add(-time.Minute)
	all, err := store.ListRuns(account, RunFilter{Since: since}, fixedNow.Add(6*time.Hour), nil)
	if err != nil || len(all) != 5 {
		t.Fatalf("全部记录应为 5 条：%v %v", all, err)
	}
	failed, err := store.ListRuns(account, RunFilter{Since: since, Failed: true}, fixedNow.Add(6*time.Hour), nil)
	if err != nil || len(failed) != 3 {
		t.Fatalf("--failed 应只留失败、未确认与未完成：%v %v", failed, err)
	}
	for _, run := range failed {
		if !IsProblem(run.Outcome) && run.EndedAt.IsZero() == false {
			t.Fatalf("混进了非问题记录：%+v", run)
		}
	}
	last, err := store.ListRuns(account, RunFilter{Since: since, Last: true}, fixedNow.Add(6*time.Hour), nil)
	if err != nil || len(last) != 1 || !last[0].EndedAt.IsZero() {
		t.Fatalf("--last 应只留最新一条：%v %v", last, err)
	}
	// Since 之后的才算：更早启动的记录不出现。
	recent, err := store.ListRuns(account, RunFilter{Since: fixedNow.Add(2 * time.Hour)}, fixedNow, nil)
	if err != nil || len(recent) != 3 {
		t.Fatalf("时间范围筛选错了：%v %v", recent, err)
	}
	other, err := store.ListRuns("another-account", RunFilter{Since: since}, fixedNow, nil)
	if err != nil || len(other) != 0 {
		t.Fatalf("别的账号不该看到这些记录：%v %v", other, err)
	}
}

func TestPauseRulesAreAccountScopedAndVisibleAcrossProcesses(t *testing.T) {
	store, dir := openTestStore(t)
	today := "2026-12-30"
	id, created, err := store.AddPause("account-a", PauseRule{From: today, To: today, Reason: "示例理由", CreatedAt: fixedNow}, today)
	if err != nil || !created || id == 0 {
		t.Fatalf("新增暂停规则失败：%v %v %d", err, created, id)
	}
	if _, created, err = store.AddPause("account-a", PauseRule{From: today, To: today}, today); err != nil || created {
		t.Fatalf("完全相同的规则不该重复写入：%v %v", err, created)
	}
	// 另一个进程（另一条连接）打开同一个库，立刻能看到这条规则。
	second, err := Open(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	rules, err := second.ListPauses("account-a", today)
	if err != nil || len(rules) != 1 || rules[0].ID != id || rules[0].Reason != "示例理由" || rules[0].Shift != ShiftAll {
		t.Fatalf("跨进程应读到同一条规则：%v %v", rules, err)
	}
	if others, err := second.ListPauses("account-b", today); err != nil || len(others) != 0 {
		t.Fatalf("暂停规则必须按账号隔离：%v %v", others, err)
	}
	if run, _ := second.ListRuns("account-a", RunFilter{Since: fixedNow.Add(-time.Hour)}, fixedNow, nil); len(run) != 0 {
		t.Fatalf("不该有执行记录：%v", run)
	}
}

func TestPauseMatchingByShift(t *testing.T) {
	rules := []PauseRule{
		{ID: 1, From: "2026-12-30", To: "2026-12-31"},
		{ID: 2, From: "2026-12-31", To: "2027-01-03", Shift: ShiftOffDuty},
	}
	cases := []struct {
		date  string
		shift int
		want  int
	}{
		{"2026-12-29", ShiftOnDuty, 0},
		{"2026-12-30", ShiftOnDuty, 1},
		{"2026-12-31", ShiftOffDuty, 2},
		{"2027-01-01", ShiftOnDuty, 0},
		{"2027-01-03", ShiftOffDuty, 1},
		{"2027-01-04", ShiftOffDuty, 0},
	}
	for _, item := range cases {
		if got := len(MatchingPauses(rules, item.date, item.shift)); got != item.want {
			t.Errorf("%s 场次 %d 命中 %d 条，应为 %d", item.date, item.shift, got, item.want)
		}
	}
	shift, err := ParseShift("下班")
	if err != nil || shift != ShiftOffDuty {
		t.Fatalf("下班应解析成 %d：%v", ShiftOffDuty, err)
	}
	if _, err := ParseShift("中班"); err == nil {
		t.Fatal("非法场次应被拒绝")
	}
	if err := ValidatePauseReason("多行\n理由"); err == nil {
		t.Fatal("多行理由应被拒绝")
	}
	if err := ValidatePauseReason(""); err != nil {
		t.Fatalf("理由可以省略：%v", err)
	}
}

func TestPauseExpiresAndResumeNarrows(t *testing.T) {
	store, _ := openTestStore(t)
	account := "account-expire"
	// 跨月跨年的规则：全天暂停 2026-12-31 至 2027-01-02。
	if _, _, err := store.AddPause(account, PauseRule{From: "2026-12-31", To: "2027-01-02", Reason: "示例"}, "2026-12-30"); err != nil {
		t.Fatal(err)
	}
	// 只恢复中间两天的下班：其余日期仍然全天暂停，中间两天只暂停上班。
	removed, err := store.Resume(account, "2027-01-01", "2027-01-01", ShiftOffDuty, "2026-12-30")
	if err != nil || removed != 1 {
		t.Fatalf("应解除 1 条规则：%v %d", err, removed)
	}
	rules, err := store.ListPauses(account, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	type span struct {
		from, to string
		shift    int
	}
	var got []span
	for _, rule := range rules {
		got = append(got, span{rule.From, rule.To, rule.Shift})
	}
	want := []span{{"2026-12-31", "2026-12-31", ShiftAll}, {"2027-01-01", "2027-01-01", ShiftOnDuty}, {"2027-01-02", "2027-01-02", ShiftAll}}
	if len(got) != len(want) {
		t.Fatalf("收窄后的规则错了：%+v", got)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("收窄后的规则错了：第 %d 段 %+v，应为 %+v", index, got[index], want[index])
		}
	}
	// 中间两天的下班已放行，上班仍暂停；两端仍是全天暂停。
	if len(MatchingPauses(rules, "2027-01-01", ShiftOffDuty)) != 0 || len(MatchingPauses(rules, "2027-01-01", ShiftOnDuty)) != 1 {
		t.Fatal("只恢复下班不应放行上班")
	}
	// 不指定场次整条解除：重叠的全删。
	if removed, err := store.Resume(account, "2026-12-25", "2027-01-05", ShiftAll, "2026-12-30"); err != nil || removed != 3 {
		t.Fatalf("整条解除应删 3 条：%v %d", err, removed)
	}
	// 到期自动失效：结束日期早于今天的规则不再出现。
	if _, _, err := store.AddPause(account, PauseRule{From: "2026-12-01", To: "2026-12-31"}, "2026-12-31"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.AddPause(account, PauseRule{From: "2027-01-01", To: "2027-01-01"}, "2026-12-31"); err != nil {
		t.Fatal(err)
	}
	rules, err = store.ListPauses(account, "2027-01-01")
	if err != nil || len(rules) != 1 || rules[0].From != "2027-01-01" {
		t.Fatalf("到期规则应自动失效：%v %v", rules, err)
	}
	// 收尾时间零值不落库、计划时刻能写回。
	id, err := store.StartRun(account, Run{StartedAt: fixedNow, PID: 0, WaitSeconds: 300, PlannedAt: fixedNow.Add(5 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetRunPlan(account, Run{ID: id, WaitSeconds: 300, PlannedAt: fixedNow.Add(5 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(account, Run{ID: id, EndedAt: fixedNow.Add(time.Minute), Outcome: StatusSkipped, Reason: TrimDetail("  示例\n 原因 ", 10)}); err != nil {
		t.Fatal(err)
	}
	runs, err := store.ListRuns(account, RunFilter{Since: fixedNow.Add(-time.Hour)}, fixedNow, nil)
	if err != nil || len(runs) != 1 || runs[0].WaitSeconds != 300 || runs[0].PlannedAt.IsZero() || runs[0].Reason != "示例 原因" {
		t.Fatalf("等待与计划时刻没有记下：%+v %v", runs, err)
	}
	if got := TrimDetail("错误", 1); got != "错…" {
		t.Fatalf("过长的说明应截断：%q", got)
	}
	var missing *Store
	if err := missing.Close(); err != nil && !errors.Is(err, os.ErrInvalid) {
		t.Fatal("空库关闭不应报错")
	}
}

func TestConcurrentPauseAndResume(t *testing.T) {
	a, dir := openTestStore(t)
	b, err := Open(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	day := fixedNow.Format(time.DateOnly)
	for round := 0; round < 12; round++ {
		for _, resume := range []bool{false, true} {
			start := make(chan struct{})
			done := make(chan error, 2)
			for i, s := range []*Store{a, b} {
				go func() {
					<-start
					if resume {
						_, err := s.Resume("account", day, day, []int{ShiftOnDuty, ShiftOffDuty}[i], day)
						done <- err
					} else {
						_, _, err := s.AddPause("account", PauseRule{From: day, To: day, CreatedAt: fixedNow}, day)
						done <- err
					}
				}()
			}
			close(start)
			for range 2 {
				if err := <-done; err != nil {
					t.Error(err)
				}
			}
			rules, err := a.ListPauses("account", day)
			if err != nil || resume && len(rules) != 0 || !resume && (len(rules) != 1 || rules[0].Shift != ShiftAll) {
				t.Fatalf("第 %d 轮 resume=%v 规则 %+v %v", round, resume, rules, err)
			}
		}
	}
}

func TestPauseMigrationDeduplicatesScope(t *testing.T) {
	s, dir := openTestStore(t)
	_, err := s.db.Exec(`DROP INDEX pause_scope;PRAGMA user_version=0;
 INSERT INTO pauses(account,from_day,to_day,created_at) VALUES
 ('a','2026-12-30','2026-12-30',''),('a','2026-12-30','2026-12-30',''),('b','2026-12-30','2026-12-30','')`)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	migrated, err := Open(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	for _, account := range []string{"a", "b"} {
		rules, err := migrated.ListPauses(account, "2026-12-30")
		if err != nil || len(rules) != 1 {
			t.Fatalf("%v %v", rules, err)
		}
	}
}
