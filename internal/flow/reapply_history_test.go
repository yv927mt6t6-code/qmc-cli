package flow

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

func TestMonthlyHistoryIsolation(t *testing.T) {
	cfg := &config.Config{Phone: "account-example", OrgID: "organization-example", Token: "mock-secret",
		EnvFile: filepath.Join(t.TempDir(), "private data", ".env")}
	history := NewMonthlyHistory(cfg)
	slot := fakeMonth().slots[0]
	key := historyKey(slot)
	if history.lookup(key) != localMissing {
		t.Fatal("新账号应无记录")
	}
	if ok, err := history.reserve(key); err != nil || !ok {
		t.Fatal("占位失败", err)
	}
	if err := history.finish(key, localSubmitted); err != nil {
		t.Fatal(err)
	}
	cfg.Token = "another-mock-secret"
	slot.Target.Time = "08:10"
	if NewMonthlyHistory(cfg).lookup(historyKey(slot)) != localSubmitted {
		t.Fatal("登录态和正常时间变化不应造成重复提交")
	}
	other := *cfg
	other.Phone = "another-example"
	if NewMonthlyHistory(&other).lookup(key) != localMissing {
		t.Fatal("账号之间必须隔离")
	}
	other.Phone, other.OrgID = cfg.Phone, "another-organization"
	if NewMonthlyHistory(&other).lookup(key) != localMissing {
		t.Fatal("组织之间必须隔离")
	}
	for _, field := range []string{"shift", "date", "node"} {
		different := slot
		switch field {
		case "shift":
			different.Target.Shift = api.ReapplyOffDuty
		case "date":
			different.Target.Date = "2026-01-02"
		case "node":
			different.NodeID = "another-node"
		}
		if history.lookup(historyKey(different)) != localMissing {
			t.Errorf("不同 %s 的记录不能混用", field)
		}
	}
	cfg.Phone = ""
	if NewMonthlyHistory(cfg).lookup(key) != localUnavailable {
		t.Fatal("不能用随登录变化的凭据作为账号标识")
	}
	info, err := os.Stat(history.path)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatal("数据库权限不符合要求")
	}
}

func TestMonthlyHistoryReservationRace(t *testing.T) {
	client := fakeMonth()
	history := monthOptions(t, client).History
	key := historyKey(client.slots[0])
	results := make(chan bool, 8)
	var group sync.WaitGroup
	for range cap(results) {
		group.Go(func() {
			ok, err := history.reserve(key)
			if err != nil {
				t.Error(err)
			}
			results <- ok
		})
	}
	group.Wait()
	close(results)
	count := 0
	for reserved := range results {
		if reserved {
			count++
		}
	}
	if count != 1 || history.lookup(key) != localPending {
		t.Fatal("同一节点只能有一个调用者成功占位")
	}
	options := monthOptions(t, client)
	options.History = history
	client.slots = client.slots[:1]
	report, err := ReapplyMonth(context.Background(), client, options)
	if err != nil || report.Skipped != 1 || report.Rows[0].Local != localPending || len(client.submissions) != 0 {
		t.Fatal("中断后遗留的占位不可重新发送")
	}
}

func TestMonthlyHistoryAcrossRuns(t *testing.T) {
	for _, item := range []struct {
		result api.MonthlyResult
		state  LocalApplication
	}{
		{api.MonthlyAccepted, localSubmitted},
		{api.MonthlyRejected, localRejected},
		{api.MonthlyUnconfirmed, localUnknown},
	} {
		client := fakeMonth()
		client.slots = client.slots[:1]
		client.results[0] = item.result
		options := monthOptions(t, client)
		history := options.History
		key := historyKey(client.slots[0])
		client.onSubmit = func() {
			if history.lookup(key) != localPending {
				t.Fatal("网络调用之前必须持久化占位")
			}
			if ok, err := history.reserve(key); err != nil || ok {
				t.Fatal("网络调用期间不能持有写事务或允许重复占位", err)
			}
		}
		report, err := ReapplyMonth(context.Background(), client, options)
		if err != nil || report.Rows[0].Local != item.state || history.lookup(key) != item.state {
			t.Fatal("应按业务结果持久化状态")
		}
		before, err := os.ReadFile(history.path)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{options.Reason, "张三", "SENTINEL", "node-start", "example-account", "example-org", "example_process"} {
			if bytes.Contains(before, []byte(secret)) {
				t.Fatal("记录库含多余数据")
			}
		}
		options.Reason = "另一示例理由"
		for _, dry := range []bool{true, false} {
			options.DryRun = dry
			next, err := ReapplyMonth(context.Background(), client, options)
			if err != nil || next.Skipped != 1 || next.Rows[0].Local != item.state || len(client.submissions) != 1 {
				t.Fatal("更换理由或再次运行不能重发")
			}
		}
		after, err := os.ReadFile(history.path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("只读检查不应更新记录")
		}
	}
}

func TestMonthlyHistoryNoWritesBeforeEligible(t *testing.T) {
	for _, mode := range []string{"default", "dry-run", "blocked", "missing identity"} {
		client := fakeMonth()
		options := monthOptions(t, client)
		path := options.History.path
		switch mode {
		case "default":
			options.Submit = false
		case "dry-run":
			options.DryRun = true
		case "blocked":
			for index := range client.slots {
				client.slots[index].Application = api.ApplicationUnknown
			}
		case "missing identity":
			options.History = MonthlyHistory{}
		}
		report, err := ReapplyMonth(context.Background(), client, options)
		if err != nil || client.previews != 2 || len(client.submissions) != 0 || len(report.Rows) != 2 {
			t.Fatalf("%s 预检次数或安全边界异常", mode)
		}
		if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
			t.Fatalf("%s 不应创建记录目录", mode)
		}
	}
}

func TestMonthlyHistoryUpdateFailure(t *testing.T) {
	client := fakeMonth()
	options := monthOptions(t, client)
	client.onSubmit = func() {
		db, err := options.History.open("rw")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec("CREATE TRIGGER fail_update BEFORE UPDATE ON applications BEGIN SELECT RAISE(ABORT, 'mock'); END"); err != nil {
			t.Fatal(err)
		}
	}
	report, err := ReapplyMonth(context.Background(), client, options)
	if err != nil || !report.Stopped || report.Unconfirmed != 1 || report.Skipped != 1 || len(client.submissions) != 1 {
		t.Fatal("落库失败应停止并提示人工核实")
	}
	if options.History.lookup(historyKey(client.slots[0])) != localPending {
		t.Fatal("落库失败后占位必须保留")
	}
}
