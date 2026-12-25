package schedule

import (
	"os"
	"path/filepath"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"strings"
	"testing"
)

// 没装过时：上班触发点 = 窗口起点 - 3 分钟，下班触发点 = 窗口起点。
func TestTriggerTimesDefaultsToWindowStart(t *testing.T) {
	cfg := &config.Config{MorningStart: "08:18", EveningStart: "19:20"}
	triggers := triggerTimes(cfg, nil)
	if len(triggers) != 2 {
		t.Fatalf("触发时刻应有 2 项，实际 %d", len(triggers))
	}
	if triggers[0] != (clock.Clock{Hour: 8, Minute: 15}) {
		t.Fatalf("上班触发时刻应为 08:15，实际 %s", triggers[0])
	}
	if triggers[1] != (clock.Clock{Hour: 19, Minute: 20}) {
		t.Fatalf("下班触发时刻应为 19:20，实际 %s", triggers[1])
	}
}

// 已经装过了就沿用原来的时刻，不按窗口重算。
func TestTriggerTimesKeepsExisting(t *testing.T) {
	cfg := &config.Config{MorningStart: "08:18", EveningStart: "19:20"}
	existing := []clock.Clock{{Hour: 7, Minute: 30}, {Hour: 18, Minute: 45}}
	triggers := triggerTimes(cfg, existing)
	if len(triggers) != 2 || triggers[0] != existing[0] || triggers[1] != existing[1] {
		t.Fatalf("已装的任务不该被改时刻，实际 %v", triggers)
	}
}

// .env 里写了 QMC_SCHEDULE_AT 时，它的优先级比已装配置还高：
// 用户点名改时刻，就该按新值重装。
func TestTriggerTimesPrefersConfiguredValue(t *testing.T) {
	cfg := &config.Config{MorningStart: "08:18", EveningStart: "19:20", ScheduleAt: "07:40,18:50"}
	existing := []clock.Clock{{Hour: 7, Minute: 30}, {Hour: 18, Minute: 45}}
	triggers := triggerTimes(cfg, existing)
	want := []clock.Clock{{Hour: 7, Minute: 40}, {Hour: 18, Minute: 50}}
	if len(triggers) != 2 || triggers[0] != want[0] || triggers[1] != want[1] {
		t.Fatalf("该用 .env 里的时刻 %v，实际 %v", want, triggers)
	}
}

// .env 里的时刻写坏了不能让程序装不下去：退回已装配置或默认值。
func TestTriggerTimesIgnoresBrokenConfiguredValue(t *testing.T) {
	cfg := &config.Config{MorningStart: "08:18", EveningStart: "19:20", ScheduleAt: "25:99"}
	triggers := triggerTimes(cfg, nil)
	if len(triggers) != 2 || triggers[0] != (clock.Clock{Hour: 8, Minute: 15}) {
		t.Fatalf("写坏的配置该被忽略，实际 %v", triggers)
	}
}

// 两个时刻都要能解析；只给一个时另一个沿用当前值。
func TestParseScheduleAt(t *testing.T) {
	cases := []struct {
		raw      string
		want     [2]clock.Clock
		wantBoth bool
	}{
		{raw: "08:15,19:20", want: [2]clock.Clock{{Hour: 8, Minute: 15}, {Hour: 19, Minute: 20}}, wantBoth: true},
		{raw: " 8:5 , 23:59 ", want: [2]clock.Clock{{Hour: 8, Minute: 5}, {Hour: 23, Minute: 59}}, wantBoth: true},
		{raw: "07:00", want: [2]clock.Clock{{Hour: 7, Minute: 0}, {}}},
		{raw: ",19:20", want: [2]clock.Clock{{}, {Hour: 19, Minute: 20}}},
	}
	for _, item := range cases {
		parsed, err := ParseScheduleAt(item.raw)
		if err != nil {
			t.Errorf("ParseScheduleAt(%q) 不该报错：%v", item.raw, err)
			continue
		}
		if parsed[0].Clock != item.want[0] || parsed[1].Clock != item.want[1] {
			t.Errorf("ParseScheduleAt(%q) = %v/%v，应为 %v/%v", item.raw, parsed[0].Clock, parsed[1].Clock, item.want[0], item.want[1])
		}
		if item.wantBoth && (!parsed[0].Given || !parsed[1].Given) {
			t.Errorf("ParseScheduleAt(%q) 该两个都算「用户给了」", item.raw)
		}
	}
}

// 非法输入要明确报错：不是 HH:MM、超出范围、写三个都不行。
func TestParseScheduleAtRejectsInvalidInput(t *testing.T) {
	for _, raw := range []string{"", "8", "0815", "08:15:00", "24:00", "08:60", "-1:20", "08:-1", "ab:cd", "08:15,19:20,20:00", "08:15,,19:20", ","} {
		if _, err := ParseScheduleAt(raw); err == nil {
			t.Errorf("ParseScheduleAt(%q) 该报错", raw)
		}
	}
}

// 错误提示要用中文说清该写成什么样。
func TestParseScheduleAtErrorsAreActionable(t *testing.T) {
	if _, err := ParseScheduleAt("25:00"); err == nil || !strings.Contains(err.Error(), "0-23") {
		t.Errorf("小时越界该提示范围，实际 %v", err)
	}
	if _, err := ParseScheduleAt("08:75"); err == nil || !strings.Contains(err.Error(), "0-59") {
		t.Errorf("分钟越界该提示范围，实际 %v", err)
	}
	if _, err := ParseScheduleAt("8点"); err == nil || !strings.Contains(err.Error(), "HH:MM") {
		t.Errorf("格式不对该提示写法，实际 %v", err)
	}
	if _, err := ParseScheduleAt("08:15,19:20,20:00"); err == nil || !strings.Contains(err.Error(), "两个") {
		t.Errorf("写三个该提示只能写两个，实际 %v", err)
	}
}

// install --at 08:30,18:45 要把两个时刻写进 .env，下次不带参数还能沿用。
func TestCommandInstallSavesTriggerTimes(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	if err := os.WriteFile(envFile, []byte("QMC_PLACE_NAME=示例园区\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		EnvFile:      envFile,
		ProjectDir:   dir,
		ScheduleAt:   "",
		MorningStart: "08:18",
		EveningStart: "19:20",
	}
	if code := Command(cfg, "install", Options{At: "08:30,18:45"}); code != 1 {
		t.Fatalf("运行目录不完整时该返回 1，实际 %d", code)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "QMC_SCHEDULE_AT=08:30,18:45") {
		t.Fatalf(".env 里没写进触发时刻：%s", data)
	}
	// 保存后 cfg 里的值也要更新，后续后端才能读到新时刻。
	if cfg.ScheduleAt != "08:30,18:45" {
		t.Fatalf("cfg.ScheduleAt 没更新，实际 %q", cfg.ScheduleAt)
	}
}

// 只给一个时刻时，另一个沿用当前值（默认值或已保存的值）。
func TestCommandInstallWithOneTimeKeepsTheOther(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	cfg := &config.Config{
		EnvFile:      envFile,
		ProjectDir:   dir,
		MorningStart: "08:18",
		EveningStart: "19:20",
	}
	if err := saveScheduleAt(cfg, "08:30"); err != nil {
		t.Fatalf("saveScheduleAt: %v", err)
	}
	if cfg.ScheduleAt != "08:30,19:20" {
		t.Fatalf("只给上班时刻时下班该沿用默认值，实际 %q", cfg.ScheduleAt)
	}
	if err := saveScheduleAt(cfg, ",18:45"); err != nil {
		t.Fatalf("saveScheduleAt: %v", err)
	}
	if cfg.ScheduleAt != "08:30,18:45" {
		t.Fatalf("只给下班时刻时上班该沿用已保存的值，实际 %q", cfg.ScheduleAt)
	}
}

// 时刻不合法时不能静默忽略，也不能动 .env。
func TestCommandInstallRejectsInvalidTriggerTimes(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	original := []byte("QMC_PLACE_NAME=示例园区\n")
	if err := os.WriteFile(envFile, original, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		EnvFile:      envFile,
		ProjectDir:   dir,
		MorningStart: "08:18",
		EveningStart: "19:20",
	}
	output := captureOutput(t, func() {
		if code := Command(cfg, "install", Options{At: "24:00"}); code != 2 {
			t.Errorf("非法时刻该返回 2，实际 %d", code)
		}
	})
	if !strings.Contains(output, "0-23") {
		t.Errorf("该给出明确的中文错误提示：%q", output)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(original) {
		t.Fatalf("失败时不该改 .env：%s", data)
	}
}

// --at 只跟着 install 走，别的子命令带上它要说清用法。
func TestCommandRejectsAtOutsideInstall(t *testing.T) {
	cfg := &config.Config{}
	output := captureOutput(t, func() {
		if code := Command(cfg, "status", Options{At: "08:30"}); code != 2 {
			t.Errorf("该返回 2，实际 %d", code)
		}
	})
	if !strings.Contains(output, "只用于 qmc schedule install") {
		t.Errorf("该说明 --at 只用于 install：%q", output)
	}
}

// --force 只跟着 install / uninstall 走：status 与 print 不动系统。
func TestCommandRejectsForceOutsideInstallUninstall(t *testing.T) {
	cfg := &config.Config{}
	for _, action := range []string{"status", "print"} {
		output := captureOutput(t, func() {
			if code := Command(cfg, action, Options{Force: true}); code != 2 {
				t.Errorf("%s 该返回 2，实际 %d", action, code)
			}
		})
		if !strings.Contains(output, "--force 只用于") {
			t.Errorf("该说明 --force 的适用范围：%q", output)
		}
	}
}

// 不带参数的 install 要沿用 .env 里的时刻，不能退回默认值。
func TestTriggerTimesUsesSavedValueWithoutFlag(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	cfg := &config.Config{
		EnvFile:      envFile,
		ProjectDir:   dir,
		MorningStart: "08:18",
		EveningStart: "19:20",
	}
	if err := saveScheduleAt(cfg, "07:40,18:50"); err != nil {
		t.Fatalf("saveScheduleAt: %v", err)
	}
	loaded, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatal(err)
	}
	triggers := triggerTimes(loaded, nil)
	want := []clock.Clock{{Hour: 7, Minute: 40}, {Hour: 18, Minute: 50}}
	if len(triggers) != 2 || triggers[0] != want[0] || triggers[1] != want[1] {
		t.Fatalf("该沿用 .env 里的时刻 %v，实际 %v", want, triggers)
	}
}

// 上班窗口跨过零点时，偏移也要正确回绕。
func TestShiftClockWrapsAround(t *testing.T) {
	cases := []struct {
		hour   int
		minute int
		delta  int
		want   clock.Clock
	}{
		{hour: 0, minute: 10, delta: -3, want: clock.Clock{Hour: 0, Minute: 7}},
		{hour: 0, minute: 1, delta: -3, want: clock.Clock{Hour: 23, Minute: 58}},
		{hour: 23, minute: 59, delta: 3, want: clock.Clock{Hour: 0, Minute: 2}},
	}
	for _, item := range cases {
		got := shiftClock(item.hour, item.minute, item.delta)
		if got != item.want {
			t.Errorf("shiftClock(%d, %d, %d) = %s，应为 %s", item.hour, item.minute, item.delta, got, item.want)
		}
	}
}

// 运行目录里缺二进制或缺 .env 都要拦下来：装出来的任务指向不存在的文件更糟。
func TestCheckRuntimeDir(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(t.TempDir(), ".env")
	if err := checkRuntimeDir(dir, envFile); err == nil {
		t.Error("缺二进制时该报错")
	}

	binary := filepath.Join(dir, "qmc")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := checkRuntimeDir(dir, envFile); err == nil {
		t.Error("缺 .env 时该报错")
	}
	if err := os.WriteFile(envFile, []byte("QMC_TOKEN=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkRuntimeDir(dir, envFile); err != nil {
		t.Errorf("二进制与 .env 都在时不该报错：%v", err)
	}
}

// 缺 .env 时的提示要说清在哪儿缺，别让人猜。
func TestCheckRuntimeDirNamesTheMissingFile(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(t.TempDir(), ".env")
	err := checkRuntimeDir(dir, envFile)
	if err == nil {
		t.Fatal("该报错")
	}
	if !strings.Contains(err.Error(), "qmc") {
		t.Errorf("提示里该点名二进制：%v", err)
	}
}

// .env 不在运行目录里（固定位置在别处）时，提示要点名那个真实路径。
func TestCheckRuntimeDirNamesTheEnvFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "qmc"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(t.TempDir(), ".env")
	err := checkRuntimeDir(dir, envFile)
	if err == nil {
		t.Fatal("该报错")
	}
	if !strings.Contains(err.Error(), envFile) {
		t.Errorf("提示里该点名配置文件 %s：%v", envFile, err)
	}
}

// 没给子命令、或者子命令写错了，都要用法提示并返回 2。
func TestCommandRejectsBadAction(t *testing.T) {
	cfg := &config.Config{}
	if code := Command(cfg, "", Options{}); code != 2 {
		t.Errorf("没给子命令时该返回 2，实际 %d", code)
	}
	if code := Command(cfg, "不存在的子命令", Options{}); code != 2 {
		t.Errorf("子命令写错时该返回 2，实际 %d", code)
	}
}

// 后端名不能为空：用法里要靠它告诉用户本机走哪套机制。
func TestBackendNameIsNotEmpty(t *testing.T) {
	if strings.TrimSpace(BackendName()) == "" {
		t.Error("后端名不能为空")
	}
}

// shellQuote 要能处理路径里的单引号。
func TestShellQuoteEscapesSingleQuote(t *testing.T) {
	got := shellQuote("/tmp/it's here")
	if got != `'/tmp/it'\''s here'` {
		t.Errorf("shellQuote 转义不对：%s", got)
	}
}
