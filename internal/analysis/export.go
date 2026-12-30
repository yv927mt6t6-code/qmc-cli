package analysis

import (
	"encoding/csv"
	"io"
	"strings"
	"time"

	"qmc-attendance/internal/api"
)

// ExportRecord 是导出里的一行：日期、场次、统一状态、实打卡时间与正常时间。
// 只保留考勤必需字段，不含姓名、账号、凭据、考勤点或地址。
type ExportRecord struct {
	Date       string `json:"date"`
	Shift      string `json:"shift"`
	Status     Status `json:"status"`
	ActualTime string `json:"actual_time,omitempty"`
	NormalTime string `json:"normal_time,omitempty"`
}

// Export 是结构化导出的外层：统计区间、截止日期与逐场次记录。
type Export struct {
	Period
	AsOf          string         `json:"as_of"`
	DataComplete  bool           `json:"data_complete"`
	MissingMonths []string       `json:"missing_months,omitempty"`
	Items         []ExportRecord `json:"items"`
}

// ExportRecords 把区间内的按日记录整理成逐场次的导出行。
func ExportRecords(days []api.HistoryDay, period Period, now time.Time) []ExportRecord {
	records := []ExportRecord{}
	for _, day := range days {
		if !period.Contains(day.Date) || len(day.Records) == 0 {
			continue
		}
		for _, record := range day.Records {
			records = append(records, ExportRecord{Date: day.Date, Shift: ShiftName(record),
				Status: Classify(record, day.Date, now), ActualTime: ActualTimeOf(record), NormalTime: NormalTimeOf(record)})
		}
	}
	return records
}

// NewExport 生成导出外层；记录由 ExportRecords 另行生成。
func NewExport(period Period, missingMonths []string, now time.Time) Export {
	return Export{Period: period, AsOf: now.Format(time.DateOnly), DataComplete: len(missingMonths) == 0,
		MissingMonths: append([]string(nil), missingMonths...), Items: []ExportRecord{}}
}

// WriteCSV 按 CSV 写出记录，字段按 RFC 4180 转义。
func WriteCSV(writer io.Writer, records []ExportRecord) error {
	csvWriter := csv.NewWriter(writer)
	if err := csvWriter.Write([]string{"date", "shift", "status", "actual_time", "normal_time"}); err != nil {
		return err
	}
	for _, record := range records {
		row := []string{record.Date, record.Shift, string(record.Status), record.ActualTime, record.NormalTime}
		for index, value := range row {
			row[index] = csvSafe(value)
		}
		if err := csvWriter.Write(row); err != nil {
			return err
		}
	}
	csvWriter.Flush()
	return csvWriter.Error()
}

// csvSafe 防止以公式符号开头的服务端文本在表格软件里被当成公式执行。
func csvSafe(value string) string {
	if value != "" && strings.ContainsRune("=+-@\t\r", rune(value[0])) {
		return "'" + value
	}
	return value
}
