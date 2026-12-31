package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"qmc-attendance/internal/localguard"
	"strings"
	"testing"
	"time"
)

func TestAccountSwitch(test *testing.T) {
	path := writeEnvFile(test, "QMC_PHONE=account-a\nQMC_PASSWORD=example\nQMC_ORG_ID=org-a\nQMC_OWN_CONTACT_ID=self-a\nQMC_ATTENDANCE_TOKEN=example-token\n")
	current, err := LoadFrom(path)
	if err != nil {
		test.Fatal(err)
	}
	old := *current
	candidate := current.ForLogin("account-b", "new")
	if candidate.OrgID != "" || candidate.OwnContactID != "" || candidate.Token != "" {
		test.Fatal("切换不能继承身份")
	}
	if err := candidate.SaveLogin("new-token", false); err != nil {
		test.Fatal(err)
	}
	if err := old.SaveLogin("stale", false); err == nil {
		test.Fatal("旧进程不能覆盖新账号")
	}
	if err := current.Refresh(); err != nil {
		test.Fatal(err)
	}
	if current.Phone != "account-b" || current.Password != "" || current.OwnContactID != "" || current.OrgID != "" || current.Token != "new-token" {
		test.Fatal("网页登录不应留下旧密码或身份")
	}
	if current.ContactPath() == old.ContactPath() || strings.Contains(current.ContactPath(), "account-b") {
		test.Fatal("账号路径隔离失败")
	}
	if err := SaveValue(current, "QMC_PHONE", "account-a"); err != nil {
		test.Fatal(err)
	}
	if current.Token != "" || current.ContactPath() != old.ContactPath() {
		test.Fatal("切回账号时应复用该账号缓存但不能复用其他账号 token")
	}
}

// 换账号的候选不能把旧账号的身份值带进落盘路径：
// SaveLogin 只写新账号的 token，QMC_OWN_CONTACT_ID 等旧键留在原文件不动。
func TestForLoginCandidateDropsIdentityFileValues(test *testing.T) {
	path := writeEnvFile(test, "QMC_PHONE=account-a\nQMC_PASSWORD=example\nQMC_ORG_ID=org-a\nQMC_OWN_CONTACT_ID=self-a\n")
	current, err := LoadFrom(path)
	if err != nil {
		test.Fatal(err)
	}
	candidate := current.ForLogin("account-b", "new")
	if candidate.SaveLogin("new-token", false) != nil {
		test.Fatal("落盘不该失败")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		test.Fatal(err)
	}
	for _, forbidden := range []string{"QMC_OWN_CONTACT_ID", "QMC_ORG_ID", "QMC_ORG_NAME"} {
		if strings.Contains(string(content), forbidden+"=") {
			test.Fatalf("换账号落盘不该写旧身份键 %s：%s", forbidden, content)
		}
	}
	refreshed, err := LoadFrom(path)
	if err != nil {
		test.Fatal(err)
	}
	if refreshed.Phone != "account-b" || refreshed.OwnContactID != "" {
		test.Fatalf("新账号不该继承旧身份：%+v", refreshed)
	}
}

func TestOAAccountSwitch(test *testing.T) {
	const old = "example-oa-old"
	path := writeEnvFile(test, "QMC_PHONE=account-a\nQMC_PASSWORD=example\nQMC_OA_TOKEN="+old+"\nQMC_ATTENDANCE_TOKEN=example-att\n")
	current, err := LoadFrom(path)
	if err != nil {
		test.Fatal(err)
	}
	current.Set("QMC_OA_TOKEN", old)
	same := current.ForLogin("account-a", "next")
	if same.OAToken != old || same.Token != "example-att" {
		test.Fatal("同一账号候选应保留原身份")
	}
	test.Run("environment", func(test *testing.T) {
		test.Setenv("QMC_PHONE", "account-b")
		overridden, err := LoadFrom(path)
		if err != nil || overridden.OAToken != "" || overridden.Get("QMC_OA_TOKEN") != "" || overridden.Token != "" {
			test.Fatal("进程切换账号继承了旧票据")
		}
	})
	check := func(cfg *Config) {
		test.Helper()
		if cfg.OAToken != "" {
			test.Error("旧账号 OA 字段未清除")
		}
		for _, values := range []map[string]string{cfg.pending, cfg.fileValues, cfg.values} {
			if _, present := values["QMC_OA_TOKEN"]; present {
				test.Error("候选或落盘配置仍持有旧账号 OA 映射")
			}
		}
	}
	candidate := current.ForLogin("account-b", "next")
	check(&candidate)
	if candidate.base["QMC_OA_TOKEN"] != old {
		test.Fatal("必须保留并发比较基准")
	}
	if current.OAToken != old || current.Get("QMC_OA_TOKEN") != old || current.base["QMC_OA_TOKEN"] != old || current.pending["QMC_OA_TOKEN"] != old {
		test.Fatal("切换时不能修改原账号")
	}
	test.Run("save", func(child *testing.T) {
		child.Setenv("QMC_OA_TOKEN", old)
		if err := candidate.SaveLogin("example-att-new", true); err != nil {
			child.Fatal(err)
		}
		check(&candidate)
	})
	saved, err := LoadFrom(path)
	if err != nil || saved.Token != "example-att-new" || saved.Phone != "account-b" {
		test.Fatal("切换账号影响了考勤登录")
	}
	check(saved)
}

func TestOAAccountSwitchDropsPendingToken(test *testing.T) {
	path := writeEnvFile(test, "QMC_PHONE=account-a\nQMC_OA_TOKEN=old-oa\n")
	cfg, err := LoadFrom(path)
	if err != nil {
		test.Fatal(err)
	}
	cfg.Set("QMC_OA_TOKEN", "old-oa")
	if err := SaveValue(cfg, "QMC_PHONE", "account-b"); err != nil {
		test.Fatal(err)
	}
	saved, err := LoadFrom(path)
	if err != nil || cfg.OAToken != "" || cfg.Get("QMC_OA_TOKEN") != "" || saved.OAToken != "" {
		test.Error("切换账号不能把旧账号待保存的 OA 凭据写入新账号")
	}
}

func TestConfigProcesses(test *testing.T) {
	if path := os.Getenv("QMC_TEST_LOCK_FILE"); path != "" {
		cfg, err := LoadFrom(path)
		if err != nil {
			test.Fatal(err)
		}
		key := os.Getenv("QMC_TEST_UPDATE")
		if key == "" {
			lock, err := localguard.Acquire(path+".lock", 0)
			if err != nil {
				test.Fatal(err)
			}
			defer lock.Close()
			os.Exit(0)
		}
		if err := os.WriteFile(path+"."+key, nil, 0600); err != nil {
			test.Fatal(err)
		}
		if err := SaveValue(cfg, key, "ok"); err != nil {
			test.Fatal(err)
		}
		return
	}
	path := filepath.Join(test.TempDir(), ".env")
	child := func(key string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestConfigProcesses$")
		cmd.Env = append(os.Environ(), "QMC_TEST_LOCK_FILE="+path, "QMC_TEST_UPDATE="+key)
		return cmd
	}
	if err := child("").Run(); err != nil {
		test.Fatal(err)
	}
	lock, err := localguard.Acquire(path+".lock", 0)
	if err != nil {
		test.Fatal("进程退出应释放锁")
	}
	defer lock.Close()
	if _, err := localguard.Acquire(path+".lock", 30*time.Millisecond); err != localguard.ErrBusy {
		test.Fatal("锁等待应超时")
	}
	var children []*exec.Cmd
	for _, key := range []string{"FIRST", "SECOND", "THIRD"} {
		cmd := child(key)
		if err := cmd.Start(); err != nil {
			test.Fatal(err)
		}
		children = append(children, cmd)
	}
	deadline := time.Now().Add(4 * time.Second)
	for _, key := range []string{"FIRST", "SECOND", "THIRD"} {
		for {
			if _, err := os.Stat(path + "." + key); err == nil {
				break
			}
			if time.Now().After(deadline) {
				test.Fatal("子进程准备超时")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		test.Fatal("锁持有期间不应写文件")
	}
	lock.Close()
	for _, cmd := range children {
		if err := cmd.Wait(); err != nil {
			test.Fatal(err)
		}
	}
	values, err := readEnvFile(path)
	if err != nil || len(values) != 3 {
		test.Fatal("多进程合并失败")
	}
}
