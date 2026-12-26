package api

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestParseCensusSummary(t *testing.T) {
	for _, test := range []struct {
		name   string
		result map[string]any
		want   map[string]float64
	}{
		{
			name:   "完整",
			result: map[string]any{"late": 1.0, "leaEarly": 2.0, "missCard": 3.0, "absent": 0.5, "avgTimes": 7.75},
			want:   map[string]float64{"late_times": 1, "early_times": 2, "miss_times": 3, "absent_days": 0.5, "avg_hours": 7.75},
		},
		{
			name:   "部分",
			result: map[string]any{"late": nil, "leaEarly": 2, "missCard": 1.5, "absent": -1, "avgTimes": "未知", "workDays": 20},
			want:   map[string]float64{"early_times": 2},
		},
		{
			name:   "全零",
			result: map[string]any{"late": 0.0, "leaEarly": 0.0, "missCard": 0.0, "absent": 0.0, "avgTimes": 0.0},
			want:   map[string]float64{"late_times": 0, "early_times": 0, "miss_times": 0, "absent_days": 0, "avg_hours": 0},
		},
		{
			name:   "只有一项为零",
			result: map[string]any{"missCard": 0.0},
			want:   map[string]float64{"miss_times": 0},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			summary, ok := ParseCensusSummary(test.result)
			if !ok {
				t.Fatal("未识别有效汇总")
			}
			encoded, err := json.Marshal(summary)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]float64
			if err := json.Unmarshal(encoded, &got); err != nil || !reflect.DeepEqual(got, test.want) {
				t.Errorf("汇总 = %s，期望 %v", encoded, test.want)
			}
		})
	}
}

func TestParseCensusSummaryWithoutData(t *testing.T) {
	for _, result := range []map[string]any{
		nil, {}, {"late": nil}, {"late": false, "absent": "", "missCard": []any{}},
		{"late": 0.25, "leaEarly": -1, "missCard": 1e30, "avgTimes": math.NaN(), "absent": math.Inf(1)},
		{"clockTotal": map[string]any{"late": 5}, "UserData": map[string]any{"workDays": 10, "avgTimes": 7}},
		{"workDays": 3, "lateNum": 2, "missDays": 4},
	} {
		if summary, ok := ParseCensusSummary(result); ok || summary != (CensusSummary{}) {
			t.Errorf("不应将 %v 识别为有效汇总", result)
		}
	}
}

func censusDay(date string, nodes ...any) map[string]any {
	shifts := []any{}
	if len(nodes) > 0 {
		shifts = append(shifts, map[string]any{
			"times": []any{map[string]any{"censusNodes": nodes}},
		})
	}
	return map[string]any{"dayOfMonth": date, "preOrNext": float64(2), "attShiftInfoList": shifts}
}

func censusNode(id string, required, state int) map[string]any {
	return map[string]any{"id": id, "isNeedclock": float64(required), "clockState": float64(state)}
}

func TestParseCensusDetailsMonthGrids(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	padding := censusDay("2026-12-01")
	padding["preOrNext"] = 3
	missing := censusNode("first", 1, ClockMissingCard)
	day := censusDay("2026-12-01", missing, missing, censusNode("second", 1, ClockMissingCard))
	rest := censusDay("2026-12-02", censusNode("rest", 0, ClockLeaveEarly), censusNode("off", 0, ClockNotClockedIn))
	multi := censusDay("2026-12-03", censusNode("late", 1, ClockLate))
	multi["attShiftInfoList"] = append(multi["attShiftInfoList"].([]any), map[string]any{
		"times": []any{
			map[string]any{"censusNodes": []any{censusNode("early", 1, ClockLeaveEarly)}},
			map[string]any{"censusNodes": []any{censusNode("late2", 1, ClockLate)}},
		},
	})
	groups := []any{
		[]any{censusDay("2026-11-30", missing), padding},
		[]any{day, rest, multi, day, censusDay("2026-12-04"),
			censusDay("2026-12-05", missing), censusDay("2026-12-06", missing)},
	}
	details, stats := ParseCensusDetails(groups, "2026-12", now)
	want := CensusMonthStats{Through: "2026-12-04", WorkDays: 2, LateDays: 1, EarlyDays: 1, MissingDays: 1, MissingCount: 2}
	if stats == nil || *stats != want || len(details) != 2 || len(details[0].States) != 2 || len(details[1].States) != 3 {
		t.Fatalf("明细核对不正确：%+v %+v", details, stats)
	}
}

func TestParseCensusDetailsRequiresCompletePeriod(t *testing.T) {
	now := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
	var days []any
	for date := now.AddDate(0, 0, -29); date.Before(now); date = date.AddDate(0, 0, 1) {
		days = append(days, censusDay(date.Format(time.DateOnly), censusNode("one", 1, ClockSuccess)))
	}
	_, stats := ParseCensusDetails(days, "2024-02", now)
	if stats == nil || stats.WorkDays != 29 || stats.Through != "2024-02-29" {
		t.Fatalf("闰月：%+v", stats)
	}
	for _, input := range [][]any{nil, days[:28], append(days, censusDay("2024-02-02"))} {
		if _, stats := ParseCensusDetails(input, "2024-02", now); stats != nil {
			t.Errorf("不完整或冲突的日历不应有统计：%+v", stats)
		}
	}
	if _, stats := ParseCensusDetails(days, "2024-03", now); stats != nil {
		t.Fatal("月初不应统计今天")
	}
}

func TestParseCensusDetailsUnknownIsNotZero(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	for _, node := range []any{
		nil, map[string]any{"clockState": 3}, map[string]any{"isNeedclock": 1},
		map[string]any{"isNeedclock": 1, "clockState": 3.5},
		censusNode("unknown", 1, 99), censusNode("pending", 1, ClockToBeEffective),
		censusNode("off", 0, ClockMissingCard), censusNode("not-clocked", 1, ClockNotClockedIn),
	} {
		if _, stats := ParseCensusDetails([]any{censusDay("2026-01-01", node)}, "2026-01", now); stats != nil {
			t.Errorf("无可核对节点不应有统计：%+v", stats)
		}
	}
}
