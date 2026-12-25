package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"strings"
	"testing"
)

// 签到详情：没有记录时要说明白，别留空。
func TestPrintCheckinDetailHandlesMissingRecord(t *testing.T) {
	output := captureStdout(t, func() {
		printCheckinDetail(api.CheckinRecord{}, 121.4, 30.9, 12.5)
	})
	if !strings.Contains(output, "没有签到记录") {
		t.Errorf("该说明没有记录：%q", output)
	}

	output = captureStdout(t, func() {
		printCheckinDetail(api.CheckinRecord{
			ClockTime:  "19:20:11",
			NormalTime: "17:30:00",
			State:      "正常",
			Address:    "某地",
			RecordID:   "rid-1",
		}, 121.4, 30.9, 12.5)
	})
	for _, want := range []string{"19:20:11", "正常", "某地", "rid-1", "121.400000"} {
		if !strings.Contains(output, want) {
			t.Errorf("详情里该有 %q：%q", want, output)
		}
	}
}

// 登录命令：没给账号或密码时要说明缺什么，别直接去撞接口。
func TestRunLoginWithoutCredentialsExplains(t *testing.T) {
	output := captureStdout(t, func() {
		if code := RunLogin(&config.Config{}, Options{}); code != 1 {
			t.Errorf("没凭据时该返回 1，实际 %d", code)
		}
	})
	if !strings.Contains(output, "未登录") {
		t.Errorf("该提示未登录：%q", output)
	}
	if !strings.Contains(output, "QMC_PHONE") || !strings.Contains(output, "QMC_PASSWORD") {
		t.Errorf("该说明 .env 里能填哪两项：%q", output)
	}
}

// 账号的优先级：--user/--phone → .env 里的 QMC_PHONE → 提示输入。
func TestResolveAccountOrder(t *testing.T) {
	cfg := &config.Config{Phone: "13800000000"}

	// 命令行点名优先于 .env。
	user, named := resolveAccount(cfg, Options{User: "13900000000"})
	if user != "13900000000" {
		t.Errorf("该用命令行的账号，实际 %q", user)
	}
	if !named {
		t.Error("命令行点名的账号该算明确指定")
	}

	// --phone 是 --user 的别名。
	user, named = resolveAccount(cfg, Options{Phone: "13700000000"})
	if user != "13700000000" {
		t.Errorf("--phone 该跟 --user 一样管用，实际 %q", user)
	}
	if !named {
		t.Error("--phone 点名的账号该算明确指定")
	}

	// 没点名就用 .env 里存的。
	user, named = resolveAccount(cfg, Options{})
	if user != "13800000000" {
		t.Errorf("该用 .env 里的账号，实际 %q", user)
	}
	if named {
		t.Error(".env 里的账号不算明确指定，密码该照旧从 .env 取")
	}

	// .env 里也没有时问人；这里不是终端，问不出来。
	user, named = resolveAccount(&config.Config{}, Options{})
	if user != "" {
		t.Errorf("没凭据时不该凭空造出账号，实际 %q", user)
	}
	if named {
		t.Error("没问到账号时不该算明确指定")
	}
}

// 没给 --user 时，.env 里存了账号与密码就该直接用这对凭据，
// 不再追问密码（无人值守的刷新 token 场景）。
func TestRunLoginUsesEnvCredentialsWhenNoUserGiven(t *testing.T) {
	directory := t.TempDir()
	envFile := filepath.Join(directory, ".env")
	if err := os.WriteFile(envFile, []byte("QMC_PHONE=13800000000\nQMC_PASSWORD=存的密码\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatal(err)
	}

	original := loginForToken
	loginForToken = func(cfg *config.Config) (string, string, error) {
		if cfg.Phone != "13800000000" {
			return "", "", fmt.Errorf("该用 .env 里的账号，实际 %q", cfg.Phone)
		}
		if cfg.Password != "存的密码" {
			return "", "", fmt.Errorf("该用 .env 里的密码，实际 %q", cfg.Password)
		}
		// 真实的登录链会把组织信息取回来写进 .env，这里照着做。
		cfg.OrgID = "1001"
		cfg.OrgName = "示例科技"
		return "ticket", "token", nil
	}
	defer func() { loginForToken = original }()

	originalProfile := fetchProfile
	fetchProfile = func(cfg *config.Config, token string) (api.UserProfile, error) {
		return api.UserProfile{Name: "张三"}, nil
	}
	defer func() { fetchProfile = originalProfile }()

	output := captureStdout(t, func() {
		if code := RunLogin(cfg, Options{}); code != 0 {
			t.Errorf("用 .env 里的凭据该登录成功，实际 %d", code)
		}
	})
	if !strings.Contains(output, "13800000000") {
		t.Errorf("该显示登录的账号：%q", output)
	}
	if !strings.Contains(output, "1001") {
		t.Errorf("该显示密信接口给的组织 id：%q", output)
	}
	if !strings.Contains(output, "示例科技") {
		t.Errorf("该显示组织名作为公司：%q", output)
	}
}

// 账号资料：缺字段时用占位符，别打空行。
func TestPrintProfile(t *testing.T) {
	output := captureStdout(t, func() {
		printProfile(api.UserProfile{Name: "张三", Depart: "技术部", Company: "某公司"})
	})
	for _, want := range []string{"张三", "技术部", "某公司"} {
		if !strings.Contains(output, want) {
			t.Errorf("资料里该有 %q：%q", want, output)
		}
	}

	empty := captureStdout(t, func() { printProfile(api.UserProfile{}) })
	if !strings.Contains(empty, "未提供") {
		t.Errorf("缺字段时该给占位符：%q", empty)
	}
}

// 登录失败时不该把错的密码写进 .env：
// 写进去的话，定时任务会一直拿这个错密码去续期。
func TestRunLoginDoesNotPersistPasswordWhenLoginFails(t *testing.T) {
	directory := t.TempDir()
	envFile := filepath.Join(directory, ".env")
	if err := os.WriteFile(envFile, []byte("QMC_PHONE=13800000000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatal(err)
	}

	original := loginForToken
	loginForToken = func(cfg *config.Config) (string, string, error) {
		return "", "", fmt.Errorf("密码登录失败: %w", auth.ErrWrongPassword)
	}
	defer func() { loginForToken = original }()

	output := captureStdout(t, func() {
		if code := RunLogin(cfg, Options{User: "13800000000", Pass: "密码 docker ps"}); code != 1 {
			t.Errorf("登录失败该返回 1，实际 %d", code)
		}
	})
	if !strings.Contains(output, "空格") {
		t.Errorf("密码里有空格该提醒一句：%q", output)
	}
	if !strings.Contains(output, "多余字符") {
		t.Errorf("该说明多余字符是怎么来的：%q", output)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "docker ps") {
		t.Errorf("登录失败不该把密码写进 .env：\n%s", data)
	}
}

// 服务端说密码不对时，要补一句排查方向，别只甩一句「账号或密码错误」。
func TestRunLoginExplainsWrongPassword(t *testing.T) {
	directory := t.TempDir()
	envFile := filepath.Join(directory, ".env")
	if err := os.WriteFile(envFile, []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatal(err)
	}

	original := loginForToken
	loginForToken = func(cfg *config.Config) (string, string, error) {
		return "", "", fmt.Errorf("密码登录失败: %w", auth.ErrWrongPassword)
	}
	defer func() { loginForToken = original }()

	output := captureStdout(t, func() {
		RunLogin(cfg, Options{User: "13800000000", Pass: "wrong"})
	})
	if !strings.Contains(output, "提示输入密码") {
		t.Errorf("该给出交互式登录的写法：%q", output)
	}
}

// 联系人同步失败时登录本身已经成功：凭据照常落盘、退出码 0，
// 同步失败单独报一句（文档写的就是「同步失败不影响登录」）。
func TestRunLoginKeepsSuccessWhenContactSyncFails(t *testing.T) {
	directory := t.TempDir()
	envFile := filepath.Join(directory, ".env")
	if err := os.WriteFile(envFile, []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatal(err)
	}

	original := loginForToken
	loginForToken = func(cfg *config.Config) (string, string, error) {
		return "ticket", "token", fmt.Errorf("%w（登录已成功）", contacts.LoginError{Err: errors.New("占位同步错误")})
	}
	defer func() { loginForToken = original }()

	originalProfile := fetchProfile
	fetchProfile = func(cfg *config.Config, token string) (api.UserProfile, error) {
		return api.UserProfile{Name: "张三"}, nil
	}
	defer func() { fetchProfile = originalProfile }()

	var code int
	output := captureStdout(t, func() {
		code = RunLogin(cfg, Options{User: "13800000000", Pass: "占位密码"})
	})
	if code != 0 {
		t.Errorf("联系人同步失败不该让登录失败，实际 %d（%q）", code, output)
	}
	if !strings.Contains(output, "已登录") {
		t.Errorf("该说明登录成功：%q", output)
	}
	if !strings.Contains(output, "联系人同步失败") {
		t.Errorf("该把同步失败单独报出来：%q", output)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "QMC_ATTENDANCE_TOKEN=token") {
		t.Errorf("登录成功就该把 token 写进 .env：\n%s", data)
	}
}

// 不是终端时（脚本、管道、cron）不能干等输入，
// 要退回 .env 里存的那份密码。
func TestResolvePasswordFallsBackToEnvWithoutTerminal(t *testing.T) {
	if isTerminal() {
		t.Skip("标准输入是终端，会真的去等输入")
	}
	cfg := &config.Config{Password: "已存的密码"}
	password, source := resolvePassword(cfg, Options{User: "13800000000"}, true)
	if password != "已存的密码" {
		t.Errorf("该退回 .env 里的密码，实际 %q", password)
	}
	if source != passwordFromEnv {
		t.Errorf("来源该是 .env，实际 %v", source)
	}
}

// --pass 优先于其它来源。
func TestResolvePasswordPrefersArgument(t *testing.T) {
	password, source := resolvePassword(&config.Config{Password: "已存的密码"}, Options{Pass: "命令行给的"}, true)
	if password != "命令行给的" || source != passwordFromArgument {
		t.Errorf("该用 --pass 给的密码，实际 %q / %v", password, source)
	}
}

// 第一个非空的字符串；全是空就返回空串。
func TestFirstNonEmpty(t *testing.T) {
	if got := firstNonEmpty("", "  ", "有值"); got != "有值" {
		t.Errorf("该返回第一个非空的：%q", got)
	}
	if got := firstNonEmpty("", "  "); got != "" {
		t.Errorf("全是空时该返回空串：%q", got)
	}
	if got := firstNonEmpty(); got != "" {
		t.Errorf("没有参数时该返回空串：%q", got)
	}
}

// --use 按名字选点并写进 .env：写的是规范名称，匹配不上要报错。
func TestUsePlaceWritesCanonicalName(t *testing.T) {
	directory := t.TempDir()
	envFile := filepath.Join(directory, ".env")
	if err := os.WriteFile(envFile, []byte("QMC_PLACE_NAME=旧点位\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatal(err)
	}
	locations := []api.Location{
		{Name: "星海广场", Lng: 121.4, Lat: 30.9},
		{Name: "星海广场C座", Lng: 121.4006, Lat: 30.9004},
	}

	output := captureStdout(t, func() {
		if code := usePlace(cfg, locations, "星海广场C"); code != 0 {
			t.Errorf("该设置成功，实际 %d", code)
		}
	})
	if !strings.Contains(output, "星海广场C座") {
		t.Errorf("该回显选中的点：%q", output)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "QMC_PLACE_NAME=星海广场C座") {
		t.Errorf(".env 里该写规范名称：\n%s", data)
	}

	// 匹配不上时不能乱写。
	output = captureStdout(t, func() {
		if code := usePlace(cfg, locations, "没有这个点"); code != 1 {
			t.Errorf("匹配不上时该返回 1，实际 %d", code)
		}
	})
	if !strings.Contains(output, "没有名为") {
		t.Errorf("该说明没找到：%q", output)
	}
	data, _ = os.ReadFile(envFile)
	if !strings.Contains(string(data), "QMC_PLACE_NAME=星海广场C座") {
		t.Errorf("匹配不上时不该改 .env：\n%s", data)
	}
}
