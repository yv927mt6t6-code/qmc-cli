package schedule

import (
	"path/filepath"
	"qmc-attendance/internal/clock"
	"strings"
	"testing"
)

// 任务计划里要有两个日历触发器，時刻要跟配置对上。
func TestTaskXMLHasTwoCalendarTriggers(t *testing.T) {
	project := t.TempDir()
	triggers := []clock.Clock{{Hour: 8, Minute: 15}, {Hour: 19, Minute: 20}}
	document := buildTaskXML(project, project, triggers, "CORP\\someone")
	if strings.Count(document, "<CalendarTrigger>") != 2 {
		t.Fatalf("触发器应有 2 个:\n%s", document)
	}
	if !strings.Contains(document, "<StartBoundary>2020-01-01T08:15:00</StartBoundary>") {
		t.Fatalf("缺少上班触发时刻:\n%s", document)
	}
	if !strings.Contains(document, "<StartBoundary>2020-01-01T19:20:00</StartBoundary>") {
		t.Fatalf("缺少下班触发时刻:\n%s", document)
	}
}

// 任务要跑运行目录里的 qmc.exe，工作目录也指向运行目录。
func TestTaskXMLPointsAtProjectBinary(t *testing.T) {
	project := t.TempDir()
	document := buildTaskXML(project, project, []clock.Clock{{Hour: 8, Minute: 15}}, "CORP\\someone")
	if !strings.Contains(document, windowsBinary(project)) {
		t.Fatalf("任务里没有运行目录里的 qmc.exe:\n%s", document)
	}
	if !strings.Contains(document, "<WorkingDirectory>"+project+"</WorkingDirectory>") {
		t.Fatalf("任务里没有工作目录:\n%s", document)
	}
	if !strings.Contains(document, "<UserId>CORP\\someone</UserId>") {
		t.Fatalf("任务里没有账号:\n%s", document)
	}
	if !strings.Contains(document, "<LogonType>S4U</LogonType>") {
		t.Fatalf("任务里没有用 S4U 登录方式:\n%s", document)
	}
}

// 路径里有 & 之类的字符要转义，否则 XML 解析不出来。
func TestTaskXMLEscapesSpecialCharacters(t *testing.T) {
	project := filepath.Join("C:\\", "a&b")
	document := buildTaskXML(project, project, []clock.Clock{{Hour: 8, Minute: 15}}, "CORP\\a&b")
	if !strings.Contains(document, "a&amp;b") {
		t.Fatalf("特殊字符没转义:\n%s", document)
	}
}

// 任务调的是 qmc att auto：新装的任务要传 att 和 auto 两个参数。
func TestTaskXMLUsesNewCommand(t *testing.T) {
	project := t.TempDir()
	document := buildTaskXML(project, project, []clock.Clock{{Hour: 8, Minute: 15}}, "CORP\\someone")
	if !strings.Contains(document, " att auto &gt;&gt; ") {
		t.Fatalf("任务里该调 qmc att auto:\n%s", document)
	}
}

// 任务定义写出再读回，触发时刻要一模一样。
func TestTaskTriggersRoundTrip(t *testing.T) {
	project := t.TempDir()
	triggers := []clock.Clock{{Hour: 8, Minute: 15}, {Hour: 19, Minute: 20}}
	document := buildTaskXML(project, project, triggers, "CORP\\someone")
	got := parseTaskTriggers([]byte(document))
	if len(got) != 2 {
		t.Fatalf("触发时刻应有 2 项，实际 %d", len(got))
	}
	if got[0] != triggers[0] || got[1] != triggers[1] {
		t.Fatalf("触发时刻读回来对不上：%v", got)
	}
}
