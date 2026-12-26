package workday

import (
	"qmc-attendance/internal/config"
	"strings"
	"testing"
	"time"
)

// planConfig 造一份带窗口的配置。
func planConfig() *config.Config {
	return &config.Config{
		RandomStart:  true,
		MorningStart: "08:18",
		MorningEnd:   "08:25",
		EveningStart: "19:20",
		EveningEnd:   "20:30",
		WindowLead:   600,
	}
}

// 关掉随机延迟时不该等，直接返回空计划。
func TestPlanSkipsWhenRandomDisabled(t *testing.T) {
	cfg := planConfig()
	cfg.RandomStart = false
	plan := Plan(cfg, time.Date(2026, 12, 21, 8, 20, 0, 0, time.Local))
	if plan.HasTarget {
		t.Errorf("关掉随机延迟后不该排计划：%+v", plan)
	}
}

// 摇出来的时刻必须落在窗口内。
func TestPlanTargetStaysInsideWindow(t *testing.T) {
	cfg := planConfig()
	for round := 0; round < 50; round++ {
		plan := Plan(cfg, time.Date(2026, 12, 21, 8, 18, 0, 0, time.Local))
		if !plan.HasTarget {
			t.Fatal("窗口起点该能排出计划")
		}
		start := time.Date(2026, 12, 21, 8, 18, 0, 0, time.Local)
		end := time.Date(2026, 12, 21, 8, 25, 0, 0, time.Local)
		if plan.Target.Before(start) || plan.Target.After(end) {
			t.Fatalf("目标时刻 %s 掉到窗口 %s - %s 外面了", plan.Target, start, end)
		}
	}
}

// 早于窗口起点但在提前量以内：要等进窗口，不能立刻打。
func TestPlanWaitsForWindowStart(t *testing.T) {
	cfg := planConfig()
	now := time.Date(2026, 12, 21, 8, 10, 0, 0, time.Local)
	plan := Plan(cfg, now)
	if !plan.HasTarget {
		t.Fatal("提前量以内该排出计划")
	}
	if plan.Delay <= 0 {
		t.Errorf("该等进窗口，实际延时 %d 秒", plan.Delay)
	}
	if !strings.Contains(plan.Description, "上班卡") {
		t.Errorf("说明里该写清是哪个场次：%q", plan.Description)
	}
}

// 比提前量还早：不排计划（手动跑时不该莫名挂住半个钟头）。
func TestPlanIgnoresTimesTooEarly(t *testing.T) {
	cfg := planConfig()
	plan := Plan(cfg, time.Date(2026, 12, 21, 6, 0, 0, 0, time.Local))
	if plan.HasTarget {
		t.Errorf("太早不该排计划：%+v", plan)
	}
}

// 窗口已经过了：也不排计划。
func TestPlanIgnoresTimesAfterWindow(t *testing.T) {
	cfg := planConfig()
	plan := Plan(cfg, time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local))
	if plan.HasTarget {
		t.Errorf("上班窗口过了不该排计划：%+v", plan)
	}
}

// 下班窗口同样能用。
func TestPlanHandlesEveningWindow(t *testing.T) {
	cfg := planConfig()
	plan := Plan(cfg, time.Date(2026, 12, 21, 19, 20, 0, 0, time.Local))
	if !plan.HasTarget {
		t.Fatal("下班窗口该能排出计划")
	}
	if !strings.Contains(plan.Description, "下班卡") {
		t.Errorf("说明里该写清是下班卡：%q", plan.Description)
	}
}

// 窗口时间写坏了就跳过，别排出一个乱七八糟的计划。
func TestPlanSkipsBrokenWindows(t *testing.T) {
	cfg := planConfig()
	cfg.MorningStart = "不是时间"
	cfg.MorningEnd = "也不是"
	plan := Plan(cfg, time.Date(2026, 12, 21, 8, 20, 0, 0, time.Local))
	if plan.HasTarget {
		t.Errorf("窗口坏了不该排计划：%+v", plan)
	}
}

func TestPlanRespectsWallTime(test *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		test.Skip("无时区数据")
	}
	now := time.Date(2025, 3, 9, 8, 15, 0, 500000000, location)
	plan := Plan(planConfig(), now)
	if !plan.HasTarget || plan.Target.Hour() != 8 || now.Add(time.Duration(plan.Delay)*time.Second).Before(plan.Target) {
		test.Fatal("夏令时切换日仍应按本地时刻规划且不早于目标")
	}
}
