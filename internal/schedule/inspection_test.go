package schedule

import (
	"os"
	"path/filepath"
	"qmc-attendance/internal/clock"
	"strings"
	"testing"
)

// 已装任务指向的二进制没了时，Inspect 要报「已失效」。
func TestInspectLaunchdReportsStaleTask(t *testing.T) {
	project := fakeRuntimeDir(t)
	target := filepath.Join(t.TempDir(), taskLabel+".plist")
	missing := filepath.Join(project, "gone", "qmc")
	writeLaunchdPlistForTest(t, target, missing, project)

	state := inspectLaunchd(target, nil)
	if !state.Installed {
		t.Fatal("plist 在就该算已安装")
	}
	if !state.Stale {
		t.Fatalf("二进制没了该报失效：%+v", state)
	}
	if !strings.Contains(state.Problem, "任务已失效") {
		t.Fatalf("该说明任务已失效：%q", state.Problem)
	}
	if !strings.Contains(state.Problem, missing) {
		t.Fatalf("该指出失效的路径：%q", state.Problem)
	}
	if !strings.Contains(state.Problem, "qmc schedule install") {
		t.Fatalf("该提示重新安装：%q", state.Problem)
	}
}

// 二进制还在时不该报失效。
func TestInspectLaunchdHealthyTask(t *testing.T) {
	project := fakeRuntimeDir(t)
	target := filepath.Join(t.TempDir(), taskLabel+".plist")
	writeLaunchdPlistForTest(t, target, runtimeBinary(project), project)

	state := inspectLaunchd(target, nil)
	if !state.Installed {
		t.Fatal("plist 在就该算已安装")
	}
	if state.Stale {
		t.Fatalf("二进制还在不该报失效：%+v", state)
	}
	if state.Problem != "" {
		t.Fatalf("不该有问题文案：%q", state.Problem)
	}
}

// 没装任务时不算失效。
func TestInspectLaunchdWithoutPlist(t *testing.T) {
	state := inspectLaunchd(filepath.Join(t.TempDir(), taskLabel+".plist"), nil)
	if state.Installed || state.Stale {
		t.Fatalf("没装任务不该算已安装或失效：%+v", state)
	}
}

// Inspect 要把失效状态接到结果里：网页面板靠 Stale 与 Error 认出「已失效」。
func TestInspectReportsStaleTask(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	missing := filepath.Join(project, "gone", "qmc")
	writeLaunchdPlistForTest(t, launchdPlistPath(home), missing, project)
	if _, err := os.Stat(missing); err == nil {
		t.Fatal("测试里的失效路径不该存在")
	}

	result := inspectBackend(testConfig(project), &launchdBackend{run: fakeListRunner(idleListOutput()).run})
	if !result.Installed || !result.Stale {
		t.Fatalf("任务装着但二进制没了，该报已安装且已失效：%+v", result)
	}
	if result.Binary != missing {
		t.Fatalf("该指出失效的路径 %s，实际 %q", missing, result.Binary)
	}
	if !strings.Contains(result.Error, "任务已失效") {
		t.Fatalf("该说明任务已失效：%q", result.Error)
	}
}

// 任务正在跑时，Inspect 要把进程号带出来：面板与 status 都要显示「运行中」。
func TestInspectLaunchdReportsRunningPID(t *testing.T) {
	project := fakeRuntimeDir(t)
	target := filepath.Join(t.TempDir(), taskLabel+".plist")
	writeLaunchdPlistForTest(t, target, runtimeBinary(project), project)

	state := inspectLaunchd(target, fakeListRunner(runningListOutput()).run)
	if state.PID != fakePID {
		t.Fatalf("该读出进程号 %d，实际 %d", fakePID, state.PID)
	}
}

func TestInspectReportsRunningTask(t *testing.T) {
	home := fakeHome(t)
	project := fakeRuntimeDir(t)
	writeLaunchdPlistForTest(t, launchdPlistPath(home), runtimeBinary(project), project)

	result := inspectBackend(testConfig(project), &launchdBackend{run: fakeListRunner(runningListOutput()).run})
	if !result.Loaded || !result.Running {
		t.Fatalf("任务在跑时该报运行中：%+v", result)
	}
	if result.PID != fakePID {
		t.Fatalf("该带出进程号 %d，实际 %d", fakePID, result.PID)
	}
}

func TestInspectLaunchdUsesLoadedSchedule(t *testing.T) {
	home := fakeHome(t)
	cfg := testConfig(fakeRuntimeDir(t))
	cfg.ScheduleAt = "07:45,19:30"
	target := launchdPlistPath(home)
	blob, err := buildLaunchdPlist(cfg.ProjectDir, cfg.LogDir, []clock.Clock{{Hour: 8, Minute: 15}, {Hour: 18, Minute: 5}})
	if err != nil {
		t.Fatal(err)
	}
	if err := writeLaunchdPlist(blob, cfg.ProjectDir, target); err != nil {
		t.Fatal(err)
	}
	backend := &launchdBackend{cfg: cfg, run: func(args ...string) (int, string) {
		if strings.Join(args, " ") != "list "+taskLabel {
			t.Fatalf("意外操作 %q", args)
		}
		return 1, ""
	}}
	if got := inspectBackend(cfg, backend); !got.Installed || got.Loaded || got.Error != "定时任务未加载" {
		t.Fatalf("未加载的任务应报告异常 %+v", got)
	}
	backend.run = fakeListRunner(idleListOutput()).run
	if got := inspectBackend(cfg, backend); !got.Loaded || got.Error != "" || strings.Join(InspectionTriggers(got), ",") != "08:15,18:05" {
		t.Fatalf("应使用实际安装的时刻 %+v", got)
	}
	writeLaunchdPlistForTest(t, target, runtimeBinary(cfg.ProjectDir), cfg.ProjectDir)
	if got := inspectBackend(cfg, backend); got.Error != "未读到触发时刻" || len(got.Triggers) != 0 {
		t.Fatalf("运行目录副本和配置不能掩盖触发时刻缺失 %+v", got)
	}
}

func TestInspectCronNeedsCurrentBlock(t *testing.T) {
	cfg := testConfig(fakeRuntimeDir(t))
	tab := &fakeCrontab{content: "10 9 * * * /example/other\n"}
	backend := &cronBackend{cfg: cfg, tab: tab}
	if got := inspectBackend(cfg, backend); got.Installed || got.Loaded || len(got.Triggers) != 0 {
		t.Fatal("其他 crontab 条目不能算作已安装")
	}
	tab.content += buildCronBlock([]clock.Clock{{Hour: 8, Minute: 16}, {Hour: 18, Minute: 2}}, cfg.ProjectDir, cfg.LogDir)
	got := inspectBackend(cfg, backend)
	if !got.Installed || !got.Loaded || got.Error != "" || strings.Join(InspectionTriggers(got), ",") != "08:16,18:02" || tab.saved != 0 {
		t.Fatalf("crontab 状态错误 %+v", got)
	}
	if failed := inspectBackend(cfg, &cronBackend{cfg: cfg}); failed.Error == "" || failed.Installed {
		t.Fatal("无法读取 crontab 时应报告错误")
	}
}

func TestInspectSystemdUsesTimerAndActiveState(t *testing.T) {
	cfg := testConfig(fakeRuntimeDir(t))
	cfg.ScheduleAt = "07:45,19:30"
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	active := false
	backend := &systemdBackend{cfg: cfg, run: func(args ...string) (int, string) {
		if strings.Join(args, " ") != "is-active "+systemdUnitName+".timer" {
			t.Fatalf("意外操作 %q", args)
		}
		if active {
			return 0, "active"
		}
		return 3, "inactive"
	}}
	if got := inspectBackend(cfg, backend); got.Installed {
		t.Fatal("缺少 timer 仍报告已安装")
	}
	dir := systemdUnitDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	timer := buildSystemdTimer([]clock.Clock{{Hour: 8, Minute: 17}, {Hour: 18, Minute: 3}})
	if err := os.WriteFile(filepath.Join(dir, systemdUnitName+".timer"), []byte(timer), 0600); err != nil {
		t.Fatal(err)
	}
	for _, active = range []bool{false, true} {
		got := inspectBackend(cfg, backend)
		if !got.Installed || got.Loaded != active || strings.Join(InspectionTriggers(got), ",") != "08:17,18:03" {
			t.Fatalf("systemd 状态错误 %+v", got)
		}
		if active && got.Error != "" || !active && got.Error != "定时任务未加载" {
			t.Fatalf("systemd 加载状态与体检结论不一致 %+v", got)
		}
	}
}

func TestInspectWindowsTaskQueries(t *testing.T) {
	cfg := testConfig(fakeRuntimeDir(t))
	for _, installed := range []bool{false, true} {
		runner := &fakeRunner{reply: func(args []string) (int, string) {
			switch strings.Join(args, " ") {
			case "/Query /TN " + taskLabel:
				if installed {
					return 0, ""
				}
				return 1, ""
			case "/Query /TN " + taskLabel + " /XML":
				if !installed {
					t.Fatal("未注册的任务不应继续读取 XML")
				}
				return 0, buildTaskXML(cfg.ProjectDir, cfg.LogDir, []clock.Clock{{Hour: 7, Minute: 55}, {Hour: 17, Minute: 50}}, "example")
			default:
				t.Fatalf("意外操作 %q", args)
				return 1, ""
			}
		}}
		got := inspectBackend(cfg, &schtasksBackend{cfg: cfg, run: runner.run})
		if got.Installed != installed || got.Loaded != installed || installed && strings.Join(InspectionTriggers(got), ",") != "07:55,17:50" {
			t.Fatalf("任务计划程序状态错误 %+v", got)
		}
	}
}
