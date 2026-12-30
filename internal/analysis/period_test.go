package analysis

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// 区间计算要正确处理闰日、跨月、跨年与裁剪到今天。
func TestPeriodsAcrossBoundaries(t *testing.T) {
	leap := time.Date(2024, 2, 29, 9, 0, 0, 0, time.UTC)
	month, err := MonthPeriod("2024-02", leap)
	if err != nil || month.End != "2024-02-29" {
		t.Fatalf("闰月区间 = %+v, %v", month, err)
	}
	days, err := DaysPeriod(3, leap)
	if err != nil || days.Start != "2024-02-27" || days.End != "2024-02-29" || strings.Join(days.Months, ",") != "2024-02" {
		t.Fatalf("闰日最近 3 天 = %+v, %v", days, err)
	}

	crossing := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	days, err = DaysPeriod(3, crossing)
	if err != nil || days.Start != "2026-02-27" || strings.Join(days.Months, ",") != "2026-02,2026-03" {
		t.Fatalf("跨月最近 3 天 = %+v, %v", days, err)
	}
	if previous := days.Previous(crossing); previous.Start != "2026-02-24" || previous.End != "2026-02-26" {
		t.Fatalf("此前 3 天 = %+v", previous)
	}

	newYear := time.Date(2027, 1, 3, 8, 0, 0, 0, time.UTC)
	week, err := WeekPeriod("2027-01-03", newYear)
	if err != nil || week.Label != "2026-W53" || week.Start != "2026-12-28" || week.End != "2027-01-03" ||
		strings.Join(week.Months, ",") != "2026-12,2027-01" {
		t.Fatalf("跨年周 = %+v, %v", week, err)
	}
	if previous := week.Previous(newYear); previous.Label != "2026-W52" || previous.End != "2026-12-27" {
		t.Fatalf("上一周 = %+v", previous)
	}
	year, err := YearPeriod("2026", newYear)
	if err != nil || len(year.Months) != 12 || year.End != "2026-12-31" {
		t.Fatalf("年份区间 = %+v, %v", year, err)
	}
	if previous := year.Previous(newYear); previous.Label != "2025" || previous.Start != "2025-01-01" || previous.End != "2025-12-31" {
		t.Fatalf("上一年 = %+v", previous)
	}

	december := time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)
	current, err := YearPeriod("2026", december)
	if err != nil {
		t.Fatal(err)
	}
	if clipped := current.Clip(december); clipped.End != "2026-12-30" || len(clipped.Months) != 12 {
		t.Fatalf("当年裁剪 = %+v", clipped)
	}
	january, _ := MonthPeriod("2026-01", december)
	if previous := january.Previous(december); previous.Label != "2025-12" || previous.End != "2025-12-31" {
		t.Fatalf("跨年的上月 = %+v", previous)
	}
	if previous := january.Clip(december); previous.End != "2026-01-31" {
		t.Fatalf("已过去的区间不该被裁剪：%+v", previous)
	}
}

// 格式不对或还没开始的区间直接报错。
func TestPeriodsRejectInvalidInput(t *testing.T) {
	now := time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)
	for _, month := range []string{"2026-13", "2026-1", "2027-01", "abc"} {
		if _, err := MonthPeriod(month, now); err == nil || errors.Is(err, ErrFutureMonth) != (month == "2027-01") {
			t.Errorf("MonthPeriod(%q) 应区分月份格式与未来月份，实际 %v", month, err)
		}
	}
	for _, days := range []int{0, -1, 32} {
		if _, err := DaysPeriod(days, now); err == nil {
			t.Errorf("DaysPeriod(%d) 该报错", days)
		}
	}
	if _, err := WeekPeriod("2027-01-04", now); err == nil {
		t.Error("未来一周该报错")
	}
	if _, err := WeekPeriod("2026-12-30", now); err != nil {
		t.Errorf("当前周不该报错：%v", err)
	}
	if _, err := YearPeriod("2027", now); err == nil {
		t.Error("未来年份该报错")
	}
	if _, err := YearPeriod("26", now); err == nil {
		t.Error("两位年份该报错")
	}
	if month, err := ParseMonth("", now); err != nil || month != "2026-12" {
		t.Errorf("空月份应取当月：%q, %v", month, err)
	}
}
