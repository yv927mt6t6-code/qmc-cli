package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// 有效的一对实打卡相减后截到整分钟，不扣午休；结果不带节点标识。
func TestBuildHistoryToolReportTruncatesWorkMinutes(t *testing.T) {
	report := BuildHistoryToolReport(HistoryReport{
		AsOf: "2026-12-31", Days: 2,
		Items: []HistoryDay{
			{Date: "2026-12-30", Records: []HistoryRecord{
				{ShiftType: ShiftOnDuty, ActualTime: "08:18:00", State: "正常"},
				{ShiftType: ShiftOffDuty, ActualTime: "18:02:00", State: "正常"},
			}},
			{Date: "2026-12-31", Records: []HistoryRecord{
				{ShiftType: ShiftOnDuty, ActualTime: "08:18:01", State: "正常"},
				{ShiftType: ShiftOffDuty, ActualTime: "18:02:00", State: "正常"},
			}},
		},
	})
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if strings.Contains(string(data), "node") || strings.Contains(string(data), "id") {
		t.Fatalf("结果不该带节点标识：%s", data)
	}
	if report.Items[0].CheckIn != "08:18:00" || report.Items[0].CheckOut != "18:02:00" {
		t.Fatalf("整分钟一对该原样给出时间：%+v", report.Items[0])
	}
	if report.Items[0].WorkMinutes == nil || *report.Items[0].WorkMinutes != 584 {
		t.Fatalf("整分钟一对工时应为 584：%+v", report.Items[0])
	}
	if report.Items[1].Status != "正常 / 正常" {
		t.Fatalf("状态该按场次合并：%+v", report.Items[1])
	}
	// 08:18:01 到 18:02:00 是 583 分 59 秒，相减后截到整分钟。
	if report.Items[1].WorkMinutes == nil || *report.Items[1].WorkMinutes != 583 {
		t.Fatalf("工时应相减后截到整分钟（583）：%+v", report.Items[1])
	}
}

// 缺卡的一侧不虚构时间，也不给工时；另一侧的真实打卡照常给出。
func TestBuildHistoryToolReportKeepsRealPunchWhenPairIncomplete(t *testing.T) {
	report := BuildHistoryToolReport(HistoryReport{Days: 1, Items: []HistoryDay{{
		Date: "2026-03-02",
		Records: []HistoryRecord{
			{ShiftType: ShiftOnDuty, ActualTime: "08:18:35", State: "正常"},
			{ShiftType: ShiftOffDuty, ActualTime: "", State: "缺卡"},
		},
	}}})
	item := report.Items[0]
	if item.CheckIn != "08:18:35" || item.CheckOut != "-" {
		t.Fatalf("缺卡一侧不该虚构时间：%+v", item)
	}
	if item.WorkMinutes != nil {
		t.Fatalf("缺卡不该给工时：%+v", item)
	}
	if item.Status != "正常 / 缺卡" {
		t.Fatalf("状态该按场次合并：%+v", item)
	}
}

// 无效打卡时间不展示、不参与工时。
func TestBuildHistoryToolReportHidesInvalidActualTime(t *testing.T) {
	report := BuildHistoryToolReport(HistoryReport{Days: 1, Items: []HistoryDay{{
		Date: "2026-03-02",
		Records: []HistoryRecord{
			{ShiftType: ShiftOnDuty, ActualTime: "08:18:00", State: "正常"},
			{ShiftType: ShiftOffDuty, ActualTime: "25:00", State: "异常"},
		},
	}}})
	item := report.Items[0]
	if item.CheckIn != "08:18:00" || item.CheckOut != "-" {
		t.Fatalf("无效打卡时间不该展示：%+v", item)
	}
	if item.WorkMinutes != nil {
		t.Fatalf("无效打卡时间不该计算工时：%+v", item)
	}
}

// 无需打卡的日子与只有一条记录的日子都不虚构时间或工时。
func TestBuildHistoryToolReportWithoutPunchPair(t *testing.T) {
	report := BuildHistoryToolReport(HistoryReport{Days: 2, Items: []HistoryDay{
		{Date: "2026-03-01"},
		{Date: "2026-03-02", Records: []HistoryRecord{
			{ShiftType: ShiftOnDuty, ActualTime: "08:18:00", State: "正常"},
		}},
	}})
	rest := report.Items[0]
	if rest.Status != noPunchStatus || rest.CheckIn != "-" || rest.CheckOut != "-" || rest.WorkMinutes != nil {
		t.Fatalf("无需打卡不该虚构数据：%+v", rest)
	}
	single := report.Items[1]
	if single.CheckIn != "-" || single.CheckOut != "-" || single.WorkMinutes != nil {
		t.Fatalf("单条记录不成对，不该给工时：%+v", single)
	}
}

// 下班时间早于上班时间时不给工时。
func TestBuildHistoryToolReportSkipsReversedPair(t *testing.T) {
	report := BuildHistoryToolReport(HistoryReport{Days: 1, Items: []HistoryDay{{
		Date: "2026-03-02",
		Records: []HistoryRecord{
			{ShiftType: ShiftOnDuty, ActualTime: "18:02:00", State: "正常"},
			{ShiftType: ShiftOffDuty, ActualTime: "08:18:00", State: "正常"},
		},
	}}})
	if report.Items[0].WorkMinutes != nil {
		t.Fatalf("时间倒挂不该给工时：%+v", report.Items[0])
	}
}
