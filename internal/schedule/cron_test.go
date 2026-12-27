package schedule

import (
	"path/filepath"
	"qmc-attendance/internal/clock"
	"strings"
	"testing"
)

// crontab 条目形如：分 时 * * * cd '目录' && '二进制' att auto。
func TestCronEntryFormat(t *testing.T) {
	project := "/tmp/qmc run"
	logDir := "/tmp/logs"
	entries := buildCronEntries([]clock.Clock{{Hour: 8, Minute: 15}, {Hour: 19, Minute: 20}}, project, logDir)
	if len(entries) != 2 {
		t.Fatalf("条目应有 2 条，实际 %d", len(entries))
	}
	if !strings.HasPrefix(entries[0], "15 8 * * * ") {
		t.Fatalf("上班条目开头不对：%s", entries[0])
	}
	if !strings.HasPrefix(entries[1], "20 19 * * * ") {
		t.Fatalf("下班条目开头不对：%s", entries[1])
	}
	if !strings.Contains(entries[0], "cd '/tmp/qmc run'") {
		t.Fatalf("条目里没有切到运行目录：%s", entries[0])
	}
	if !strings.Contains(entries[0], "'/tmp/qmc run/qmc' att auto") {
		t.Fatalf("条目里没有跑运行目录里的 qmc：%s", entries[0])
	}
	if !strings.Contains(entries[0], ">> '/tmp/logs/cron.out.log' 2>> '/tmp/logs/cron.err.log'") {
		t.Fatalf("条目里没有重定向日志：%s", entries[0])
	}
}

// 装一次再装一次，只该有一份自己的块，且时刻被更新。
func TestUpsertCronBlockReplacesOldBlock(t *testing.T) {
	other := "0 3 * * * /usr/bin/backup.sh\n"
	first := buildCronBlock([]clock.Clock{{Hour: 8, Minute: 15}}, "/tmp/a", "/tmp/logs")
	second := buildCronBlock([]clock.Clock{{Hour: 9, Minute: 0}}, "/tmp/a", "/tmp/logs")

	content := upsertCronBlock(other, first)
	content = upsertCronBlock(content, second)
	if strings.Count(content, cronBlockStart) != 1 {
		t.Fatalf("自己的块只能有一份：\n%s", content)
	}
	if !strings.Contains(content, "0 9 * * *") {
		t.Fatalf("块里的时刻没更新：\n%s", content)
	}
	if !strings.Contains(content, other) {
		t.Fatalf("别人写的任务被弄丢了：\n%s", content)
	}
}

// 卸载只删自己那段，用户其它任务原样留着。
func TestRemoveCronBlockKeepsOtherEntries(t *testing.T) {
	other := "0 3 * * * /usr/bin/backup.sh\n"
	content := upsertCronBlock(other, buildCronBlock([]clock.Clock{{Hour: 8, Minute: 15}}, "/tmp/a", "/tmp/logs"))
	cleaned := removeCronBlock(content)
	if strings.Contains(cleaned, cronBlockStart) || strings.Contains(cleaned, "qmc' att auto") {
		t.Fatalf("自己的块没删干净：\n%s", cleaned)
	}
	if !strings.Contains(cleaned, "/usr/bin/backup.sh") {
		t.Fatalf("别人写的任务被弄丢了：\n%s", cleaned)
	}
}

// 本来没装过时，卸载就是什么也不做。
func TestRemoveCronBlockWithoutBlock(t *testing.T) {
	original := "0 3 * * * /usr/bin/backup.sh\n"
	if got := removeCronBlock(original); got != original {
		t.Fatalf("没装过时不该改内容，实际：\n%s", got)
	}
}

// crontab 写出再读回，触发时刻要一模一样。
func TestCronTriggersRoundTrip(t *testing.T) {
	triggers := []clock.Clock{{Hour: 8, Minute: 15}, {Hour: 19, Minute: 20}}
	block := buildCronBlock(triggers, "/tmp/a", "/tmp/logs")
	got := parseCronTriggers(block)
	if len(got) != 2 {
		t.Fatalf("触发时刻应有 2 项，实际 %d", len(got))
	}
	if got[0] != triggers[0] || got[1] != triggers[1] {
		t.Fatalf("触发时刻读回来对不上：%v", got)
	}
}

// 别人的 crontab 里同样的时间格式不该被当成自己的触发时刻。
func TestParseCronTriggersIgnoresForeignEntries(t *testing.T) {
	content := "0 3 * * * /usr/bin/backup.sh\n" + buildCronBlock([]clock.Clock{{Hour: 8, Minute: 15}}, "/tmp/a", "/tmp/logs")
	got := parseCronTriggers(content)
	if len(got) != 1 || got[0] != (clock.Clock{Hour: 8, Minute: 15}) {
		t.Fatalf("只该认自己块里的条目，实际 %v", got)
	}
}

// 路径里有空格也要能安全地写进 crontab。
func TestCronEntryQuotesPathsWithSpaces(t *testing.T) {
	project := filepath.Join("/tmp", "my project")
	entries := buildCronEntries([]clock.Clock{{Hour: 8, Minute: 15}}, project, "/tmp/logs")
	if !strings.Contains(entries[0], shellQuote(project)) {
		t.Fatalf("带空格的路径没加引号：%s", entries[0])
	}
}
