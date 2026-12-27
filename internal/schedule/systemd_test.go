package schedule

import (
	"path/filepath"
	"qmc-attendance/internal/clock"
	"strings"
	"testing"
)

// service 要跑运行目录里的 qmc att auto，工作目录也指向运行目录。
func TestSystemdServicePointsAtProjectBinary(t *testing.T) {
	project := t.TempDir()
	logDir := t.TempDir()
	service := buildSystemdService(project, logDir)
	if !strings.Contains(service, "ExecStart="+filepath.Join(project, "qmc")+" att auto\n") {
		t.Fatalf("service 里 ExecStart 不对:\n%s", service)
	}
	if !strings.Contains(service, "WorkingDirectory="+project+"\n") {
		t.Fatalf("service 里 WorkingDirectory 不对:\n%s", service)
	}
	if !strings.Contains(service, "Type=oneshot\n") {
		t.Fatalf("service 里 Type 不对:\n%s", service)
	}
	if !strings.Contains(service, "StandardOutput=append:"+filepath.Join(logDir, "systemd.out.log")) {
		t.Fatalf("service 里没有标准输出日志路径:\n%s", service)
	}
}

// timer 要有两个触发时刻，且补跑开关打开。
func TestSystemdTimerHasTwoTriggers(t *testing.T) {
	triggers := []clock.Clock{{Hour: 8, Minute: 15}, {Hour: 19, Minute: 20}}
	timer := buildSystemdTimer(triggers)
	if !strings.Contains(timer, "OnCalendar=*-*-* 08:15:00\n") {
		t.Fatalf("timer 里缺少上班触发:\n%s", timer)
	}
	if !strings.Contains(timer, "OnCalendar=*-*-* 19:20:00\n") {
		t.Fatalf("timer 里缺少下班触发:\n%s", timer)
	}
	if !strings.Contains(timer, "Persistent=true\n") {
		t.Fatalf("timer 里缺少 Persistent:\n%s", timer)
	}
	if !strings.Contains(timer, "Unit="+systemdUnitName+".service\n") {
		t.Fatalf("timer 里没有指向 service:\n%s", timer)
	}
	if !strings.Contains(timer, "WantedBy=timers.target\n") {
		t.Fatalf("timer 里没有 WantedBy:\n%s", timer)
	}
}

// timer 写出再读回，触发时刻要一模一样。
func TestSystemdTimerRoundTrip(t *testing.T) {
	triggers := []clock.Clock{{Hour: 8, Minute: 15}, {Hour: 19, Minute: 20}}
	got := parseSystemdTriggers([]byte(buildSystemdTimer(triggers)))
	if len(got) != 2 {
		t.Fatalf("触发时刻应有 2 项，实际 %d", len(got))
	}
	if got[0] != triggers[0] || got[1] != triggers[1] {
		t.Fatalf("触发时刻读回来对不上：%v", got)
	}
}

// 不是 OnCalendar 的行不该被当成触发时刻。
func TestParseSystemdTriggersIgnoresOtherLines(t *testing.T) {
	content := "[Unit]\nDescription=随便什么\n[Timer]\nOnCalendar=*-*-* 07:05:00\nPersistent=true\n"
	got := parseSystemdTriggers([]byte(content))
	if len(got) != 1 || got[0] != (clock.Clock{Hour: 7, Minute: 5}) {
		t.Fatalf("只该解析出 OnCalendar 那一行，实际 %v", got)
	}
}
