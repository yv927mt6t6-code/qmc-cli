package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qmc-attendance/internal/cli"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
)

// oa 入口：子命令要写对，参数不对要在发请求之前就挡住。
// 空配置下这些命令都停在参数检查或「未登录」，全程不联网。
func TestRunOADispatchesSubcommands(t *testing.T) {
	emptyEnv(t)
	for _, item := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"oa"}, 2, "子命令"},
		{[]string{"oa", "bogus"}, 2, "未知的 qmc oa 子命令"},
		{[]string{"oa", "--help"}, 0, "qmc oa"},
		{[]string{"oa", "count"}, 1, "未登录"},
		{[]string{"oa", "list"}, 1, "未登录"},
		{[]string{"oa", "list", "--type", "乱写"}, 2, "口径"},
		{[]string{"oa", "list", "--page", "0"}, 2, "页码"},
		{[]string{"oa", "list", "--size", "999"}, 2, "每页条数"},
		{[]string{"oa", "list", "多出来的位置参数"}, 2, "位置参数"},
		{[]string{"oa", "detail"}, 2, "form-inst-id"},
		{[]string{"oa", "flow"}, 2, "process-instance-id"},
	} {
		var code int
		out, errOut := captureBoth(t, func() { code = run(item.args) })
		if code != item.code {
			t.Errorf("run(%v) 该返回 %d，实际 %d（输出 %q%q）", item.args, item.code, code, out, errOut)
		}
		if !strings.Contains(out+errOut, item.want) {
			t.Errorf("run(%v) 的输出里该有 %q：%q%q", item.args, item.want, out, errOut)
		}
	}
}

// oa 的参数说明里要有它自己的开关，不能混进考勤的参数。
func TestOAUsageListsItsOwnFlags(t *testing.T) {
	for command, names := range map[string][]string{
		"oa count":  {"json", "verbose"},
		"oa list":   {"type", "page", "size", "title", "json", "verbose"},
		"oa detail": {"form-inst-id", "form-key", "json", "verbose"},
		"oa flow":   {"process-instance-id", "json", "verbose"},
	} {
		flags, _ := newFlagSet(command)
		for _, name := range names {
			if flags.Lookup(name) == nil {
				t.Errorf("qmc %s 缺少 --%s", command, name)
			}
		}
		if flags.Lookup("month") != nil || flags.Lookup("no-probe") != nil {
			t.Errorf("qmc %s 不该带考勤的参数", command)
		}
	}
}

type oaTrap struct {
	calls int
}

func (trap *oaTrap) RoundTrip(request *http.Request) (*http.Response, error) {
	trap.calls++
	if request.Body != nil {
		request.Body.Close()
	}
	return nil, errors.New("private-test-secret")
}

func TestRunOAInvalidInputNeverAuthenticates(test *testing.T) {
	emptyEnv(test)
	test.Setenv("QMC_PHONE", "13000000000")
	test.Setenv("QMC_PASSWORD", "example-pass")
	test.Setenv("QMC_OA_TOKEN", "")
	trap := &oaTrap{}
	original, verbose := http.DefaultTransport, log.VerboseEnabled
	authentications := 0
	open := cli.OpenOA
	test.Cleanup(func() { http.DefaultTransport, log.VerboseEnabled, cli.OpenOA = original, verbose, open })
	http.DefaultTransport = trap
	cli.OpenOA = func(ctx context.Context, cfg *config.Config) (cli.OAReader, error) {
		authentications++
		return open(ctx, cfg)
	}
	for index, input := range [][]string{
		{"--help", "--help"}, {"list", "-h", "--help"}, {"list", "--page", "--json"},
		{"private-test-secret"}, {"count", "--private-test-secret"}, {"list", "--title"}, {"list", "--title", "--json"},
		{"list", "--title", "--help"}, {"list", "--title=-h"}, {"list", "--title", " \n "},
		{"list", "--title=示例\n注入"}, {"list", "--type="}, {"list", "--type", "--verbose"},
		{"list", "--page", "private-test-secret"}, {"list", "--page", "1", "-page=2"},
		{"list", "--title", "示例", "--title=另一个"}, {"count", "--json", "--json=false"},
		{"detail", "--form-inst-id", "--help"}, {"detail", "--form-inst-id=--json"},
		{"detail", "--form-inst-id", "123", "--form-key", "--json"}, {"detail", "--form-inst-id", "123", "--form-key="},
		{"detail", "--form-inst-id", "123", "--form-key=../file"}, {"detail", "--form-inst-id=1", "--form-inst-id=2"},
		{"detail", "--form-inst-id=0"}, {"detail", "--form-inst-id=null"}, {"flow", "--process-instance-id=undefined"},
		{"flow", "--process-instance-id", "--json"}, {"flow", "--process-instance-id=../bad"},
		{"flow", "--process-instance-id", "bad id"}, {"flow", "--process-instance-id", "bad\r\nid"},
		{"flow", "--process-instance-id=" + strings.Repeat("1", 512)}, {"flow", "--process-instance-id=1", "--"},
	} {
		var code int
		output, diagnostic := captureBoth(test, func() { code = run(append([]string{"oa"}, input...)) })
		if code != 2 || output != "" || diagnostic == "" || strings.Contains(diagnostic, "private-test-secret") {
			test.Errorf("错误参数 #%d 未在鉴权前安全拒绝，退出码 %d", index, code)
		}
	}
	if authentications != 0 || trap.calls != 0 {
		test.Errorf("错误参数触发了 %d 次认证，%d 次请求", authentications, trap.calls)
	}
}

func TestRunOAHelpNamesReferences(test *testing.T) {
	emptyEnv(test)
	for _, args := range [][]string{{"--help"}, {"oa", "--help"}, {"oa", "list", "--help"}, {"oa", "detail", "--help"}} {
		var code int
		output, diagnostic := captureBoth(test, func() { code = run(args) })
		if code != 0 || diagnostic != "" || !strings.Contains(output, "formModelCode") || !strings.Contains(output, "--form-key") {
			test.Errorf("帮助未说明表单编码的来源及用法：%v", args)
		}
	}
}

func TestOAConfigFailureUsesStderr(test *testing.T) {
	emptyEnv(test)
	path := filepath.Join(test.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("INVALID$=private-test-secret\n"), 0600); err != nil {
		test.Fatal(err)
	}
	test.Setenv("QMC_ENV_FILE", path)
	verbose := log.VerboseEnabled
	test.Cleanup(func() { log.VerboseEnabled = verbose })
	for _, args := range [][]string{{"oa", "count"}, {"oa", "count", "--json", "--verbose"}} {
		var code int
		output, diagnostic := captureBoth(test, func() { code = run(args) })
		if code != 1 || output != "" || !strings.Contains(diagnostic, "加载配置失败") || strings.Contains(diagnostic, "private-test-secret") {
			test.Error("配置错误应只写安全诊断到 stderr")
		}
	}
}
