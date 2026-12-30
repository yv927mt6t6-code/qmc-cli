package analysis

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
)

// CSV 要正确转义引号、逗号与换行，并防住公式开头；JSON 只含考勤必需字段。
func TestExportEscapesAndStaysMinimal(t *testing.T) {
	now := time.Date(2026, 3, 5, 10, 0, 0, 0, time.UTC)
	period, _ := MonthPeriod("2026-03", now)
	days := []api.HistoryDay{{Date: "2026-03-04", Records: []api.HistoryRecord{
		{ShiftType: 7, Shift: "a\"b,c\nd", ClockState: api.ClockLate, ActualTime: "08:41", NormalTime: "08:30", State: "迟到"},
		{ShiftType: 8, Shift: "=SUM(A1)", ClockState: api.ClockNotClockedIn, ActualTime: "bad", NormalTime: "bad", State: "-"},
	}}}
	records := ExportRecords(days, period, now)
	if len(records) != 2 || records[1].Status != StatusUnverified || records[1].ActualTime != "" || records[1].NormalTime != "" {
		t.Fatalf("导出记录错误：%+v", records)
	}
	var buffer bytes.Buffer
	if err := WriteCSV(&buffer, records); err != nil {
		t.Fatal(err)
	}
	written := buffer.String()
	rows, err := csv.NewReader(&buffer).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("CSV 应能原样读回：%v\n%s", err, written)
	}
	if rows[0][0] != "date" || rows[1][1] != "a\"b,c\nd" || rows[2][1] != "'=SUM(A1)" || rows[2][3] != "" {
		t.Fatalf("CSV 转义错误：%q", rows)
	}
	// 表头、两行记录，外加引号字段内部的一个换行。
	if strings.Count(written, "\n") != 4 {
		t.Fatalf("CSV 行数错误：%q", written)
	}
	result := NewExport(period, []string{"2026-03"}, now)
	result.Items = records
	data, _ := json.Marshal(result)
	for _, forbidden := range []string{"\"node", "token", "phone", "place", "address", "\"id\"", "state", "account-a"} {
		if strings.Contains(string(data), forbidden) {
			t.Errorf("导出不该包含 %q：%s", forbidden, data)
		}
	}
	if !strings.Contains(string(data), `"missing_months":["2026-03"]`) || strings.Contains(string(data), `"data_complete":true`) {
		t.Fatalf("导出应标注数据不完整：%s", data)
	}
	if got := csvSafe("-1"); got != "'-1" {
		t.Fatalf("公式开头的文本应加前缀：%q", got)
	}
	if got := csvSafe("2026-03-04"); got != "2026-03-04" {
		t.Fatalf("普通文本不该改动：%q", got)
	}
}
