package main

import (
	"strings"
	"testing"

	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/cli"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/flow"
	"qmc-attendance/internal/log"
)

// 模拟同一个账号已有一次签到在进行。正式签到必须拦截，演练可以继续到未登录提示。
func TestRunManualCheckinModes(t *testing.T) {
	emptyEnv(t)
	dir := t.TempDir()
	for _, key := range []string{"XDG_CONFIG_HOME", "TMPDIR", "TEMP", "TMP"} {
		t.Setenv(key, dir)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	release, err := flow.BeginCheckin(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	const detail = "演练鉴权详情"
	ensure, verbose, output := cli.AuthEnsureToken, log.VerboseEnabled, log.Current()
	t.Cleanup(func() {
		cli.AuthEnsureToken, log.VerboseEnabled = ensure, verbose
		log.SetOutput(output)
	})
	log.SetOutput(nil)
	cli.AuthEnsureToken = func(*config.Config, bool) (string, error) {
		log.Verbose(detail)
		return "", auth.ErrNotLoggedIn
	}
	for _, test := range []struct {
		args    []string
		want    string
		verbose bool
	}{
		{nil, "同一账号正在签到", false},
		{[]string{"--dry-run=false"}, "同一账号正在签到", false},
		{[]string{"--dry-run"}, "未登录", false},
		{[]string{"--dry-run", "--verbose"}, "未登录", true},
	} {
		var code int
		out, diag := captureBoth(t, func() { code = run(append([]string{"att", "checkin"}, test.args...)) })
		if code != 1 || !strings.Contains(out, test.want) || strings.Contains(out+diag, detail) != test.verbose {
			t.Errorf("手动签到 %v 应提示 %q，退出码 %d，输出 %q %q", test.args, test.want, code, out, diag)
		}
	}
}
