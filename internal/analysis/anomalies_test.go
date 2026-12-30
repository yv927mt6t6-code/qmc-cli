package analysis

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
)

// 同一账号、日期、场次与异常类型只提醒一次；今天未到时间的缺卡标记不算异常。
func TestFindAnomaliesDeduplicates(t *testing.T) {
	now := time.Date(2026, 3, 5, 10, 0, 0, 0, time.UTC)
	missing := api.HistoryRecord{ShiftType: api.ShiftOffDuty, ClockState: api.ClockMissingCard, NormalTime: "18:00", State: "缺卡"}
	late := api.HistoryRecord{ShiftType: api.ShiftOnDuty, ClockState: api.ClockLate, ActualTime: "08:41", NormalTime: "08:30", State: "迟到"}
	yesterday := api.HistoryDay{Date: "2026-03-04", Records: []api.HistoryRecord{missing, missing}}
	today := api.HistoryDay{Date: "2026-03-05", Records: []api.HistoryRecord{
		missing, // 今天下班还没到 18:00，不算异常
		late, late,
	}}
	result := FindAnomalies([]api.HistoryDay{today, yesterday}, "account-a", "最近 2 天", now)
	if result.CheckedDays != 2 || len(result.Items) != 2 {
		t.Fatalf("异常应按账号、日期、场次、类型去重：%+v", result)
	}
	if result.Items[0].Date != "2026-03-04" || result.Items[0].Shift != "下班" || result.Items[0].Kind != AnomalyMissing {
		t.Fatalf("第一条异常错误：%+v", result.Items[0])
	}
	if result.Items[1].Kind != AnomalyLate || result.Items[1].Actual != "08:41" || result.Items[1].Expected != "08:30" {
		t.Fatalf("第二条异常错误：%+v", result.Items[1])
	}
	data, _ := json.Marshal(result)
	if strings.Contains(string(data), "account-a") || strings.Contains(string(data), "node") {
		t.Fatalf("异常结果不该带账号或节点标识：%s", data)
	}
	text := FormatAnomalies(result)
	if !strings.Contains(text, "  2026-03-04  下班  缺卡（正常时间 18:00）") ||
		!strings.Contains(text, "不推送通知，也不自动补卡") || strings.Contains(text, "\x1b") {
		t.Fatalf("异常提醒文本错误：%s", text)
	}

	if !strings.Contains(FormatAnomalies(FindAnomalies(nil, "account-a", "最近 1 天", now)), "未发现异常") {
		t.Fatal("没有异常时应有说明")
	}
	partial := FindAnomalies(nil, "account-a", "最近 1 天", now)
	partial.MissingMonths = []string{"2026-03"}
	if text := FormatAnomalies(partial); !strings.Contains(text, "数据不完整：2026-03") {
		t.Fatalf("数据不完整时应有说明：%s", text)
	}
}
