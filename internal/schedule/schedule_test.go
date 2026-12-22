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
	if code := Command(cfg, ""); code != 2 {
		t.Errorf("没给子命令时该返回 2，实际 %d", code)
	}
	if code := Command(cfg, "不存在的子命令"); code != 2 {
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
