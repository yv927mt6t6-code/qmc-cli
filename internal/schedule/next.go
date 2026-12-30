package schedule

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/flow"
	"qmc-attendance/internal/runstore"
	"qmc-attendance/internal/workday"
)

// NextUsage 是 qmc schedule next 的用法。
const NextUsage = "用法：qmc schedule next [--days N] [--json]（默认只看下一次计划；N 为 1-31，逐日列出）"

// nextPlan 是「下一次会执行的触发」。
type nextPlan struct {
	Date  string `json:"date"`
	Time  string `json:"time"`
	Shift string `json:"shift"`
}

// nextRun 是某天的一个触发时刻及其状态。
type nextRun struct {
	Time       string  `json:"time"`
	Shift      string  `json:"shift"`
	Past       bool    `json:"past"`
	Paused     bool    `json:"paused"`
	PauseRules []int64 `json:"pause_rule_ids"`
	// Unknown 表示暂停规则读不到，无法判断这一场是否暂停。
	Unknown bool `json:"pause_unknown"`
}

// nextDay 是某天的日历与触发。
type nextDay struct {
	Date    string    `json:"date"`
	Weekday string    `json:"weekday"`
	Workday bool      `json:"workday"`
	DayType string    `json:"day_type"`
	Runs    []nextRun `json:"runs"`
}

// nextReport 是 qmc schedule next 的 JSON 形态。
type nextReport struct {
	AsOf         string    `json:"as_of"`
	Backend      string    `json:"backend"`
	Installed    bool      `json:"installed"`
	PauseUnknown bool      `json:"pause_unknown"`
	Loaded       bool      `json:"loaded"`
	Stale        bool      `json:"stale"`
	PlanKnown    bool      `json:"plan_known"`
	Triggers     []string  `json:"triggers"`
	Note         string    `json:"note"`
	Next         *nextPlan `json:"next"`
	Days         []nextDay `json:"days"`
}

var (
	// nextInspect 读取本机实际安装的触发时刻；测试里换成固定结果。
	nextInspect = Inspect
	// nextDayType 判断某天是不是工作日（含调休）；测试里换成固定结果。
	nextDayType = defaultDayType
)

// defaultDayType 判断日历：没配节假日 key 时按周一至周五本地判断，不联网也不刷日志。
func defaultDayType(cfg *config.Config, date time.Time) (bool, string) {
	if cfg.TianAPIKey != "" {
		return workday.CheckAt(cfg, date)
	}
	switch date.Weekday() {
	case time.Saturday, time.Sunday:
		return false, "休息日（本地判断，未配置 TIANAPI_KEY）"
	}
	return true, "工作日（本地判断，未配置 TIANAPI_KEY）"
}

var weekdayNames = []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// runNext 预览接下来的定时计划：以本机实际安装的触发时刻为准，叠加工作日与暂停规则。
// 退出码：0 正常；1 定时任务未安装或读不到触发时刻（计划未知）；2 参数错误。
func runNext(cfg *config.Config, options Options) int {
	now := automationNow()
	inspection := nextInspect(cfg)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	report := nextReport{
		AsOf: now.Format(time.RFC3339), Backend: inspection.Backend, Installed: inspection.Installed,
		Triggers: InspectionTriggers(inspection), Days: []nextDay{},
	}
	sort.Strings(report.Triggers)
	report.Loaded, report.Stale = inspection.Loaded, inspection.Stale
	report.PlanKnown = inspection.Installed && inspection.Loaded && !inspection.Stale && inspection.Error == "" && len(report.Triggers) > 0
	if !report.PlanKnown {
		report.Note = "定时任务未安装或读不到触发时刻，无法预览计划。"
		if report.Stale {
			report.Note = "定时任务目标已失效，无法预览计划。"
		} else if report.Installed && !report.Loaded {
			report.Note = "定时任务未加载，无法预览计划。"
		} else if inspection.Error != "" && report.Installed {
			report.Note = "定时任务体检异常，无法预览计划。"
		}
		if inspection.Error != "" {
			report.Note += inspection.Error + "。"
		}
		report.Note += "先运行 qmc schedule install，再用 qmc schedule status 检查。"
	} else {
		report.Note = "触发时刻只是唤醒程序的时刻，不是实际打卡时间：实际提交时刻由随机窗口决定，" +
			"还要经过工作日、场次、是否已打卡与暂停规则的判断。"
	}
	var rules []runstore.PauseRule
	if report.PlanKnown {
		if store, err := runstore.Open(cfg.EnvFile); err != nil {
			report.Note += " 暂停规则读取失败，暂停状态未知。"
			report.PauseUnknown = true
		} else {
			if rules, err = store.ListPauses(cfg.AccountKey(), today.Format(time.DateOnly)); err != nil {
				report.Note += " 暂停规则读取失败，暂停状态未知。"
				report.PauseUnknown = true
			}
			_ = store.Close()
		}
	}
	// 「下一次」总是从今天往后找到为止（最多 31 天）；
	// 带 --days N 时另外逐日列出 N 天的安排。
	for index := 0; index < config.MaxNextDays; index++ {
		if !report.PlanKnown || report.PauseUnknown && index >= options.Days {
			break
		}
		date := today.AddDate(0, 0, index)
		isWorkday, dayType := nextDayType(cfg, date)
		day := nextDay{Date: date.Format(time.DateOnly), Weekday: weekdayNames[date.Weekday()],
			Workday: isWorkday, DayType: dayType, Runs: []nextRun{}}
		for _, trigger := range report.Triggers {
			at, err := time.ParseInLocation("15:04", trigger, now.Location())
			if err != nil {
				report.Note = "触发时刻无效。"
				report.PlanKnown = false
				report.Next = nil
				break
			}
			slot := flow.SlotAt(cfg, at)
			run := nextRun{Time: trigger, Shift: runstore.ShiftText(slot),
				Past: index == 0 && trigger <= now.Format("15:04"), PauseRules: []int64{}}
			run.Unknown = report.PauseUnknown
			for _, rule := range runstore.MatchingPauses(rules, day.Date, slot) {
				run.Paused = true
				run.PauseRules = append(run.PauseRules, rule.ID)
			}
			if report.Next == nil && !run.Unknown && isWorkday && !run.Past && !run.Paused {
				report.Next = &nextPlan{Date: day.Date, Time: run.Time, Shift: run.Shift}
			}
			day.Runs = append(day.Runs, run)
		}
		if options.Days > 0 && index < options.Days {
			report.Days = append(report.Days, day)
		}
		if report.Next != nil && index+1 >= options.Days {
			break
		}
	}
	exit := 0
	if !report.PlanKnown || report.PauseUnknown {
		exit = 1
	}
	if options.JSON {
		if err := automationJSON(report); err != nil {
			return 1
		}
	} else {
		printNextText(report, options.Days)
	}
	return exit
}

func printNextText(report nextReport, requested int) {
	if !report.PlanKnown {
		fmt.Println(report.Note)
		return
	}
	if report.PauseUnknown {
		fmt.Println("无法确认下一次计划。")
	} else if report.Next == nil {
		fmt.Println("预览范围内没有会执行的触发时刻（都落在非工作日或已暂停）。")
	} else {
		fmt.Printf("下一次计划：%s（%s）%s 唤醒，%s卡\n", report.Next.Date, weekdayOf(report.Next.Date), report.Next.Time, report.Next.Shift)
	}
	if requested > 0 {
		fmt.Printf("自 %s 起 %d 天的定时计划（后端 %s，触发时刻 %s）：\n", report.Days[0].Date, requested, report.Backend, strings.Join(report.Triggers, "、"))
		for _, day := range report.Days {
			if !day.Workday {
				fmt.Printf("  %s %s  %-22s 非工作日，唤醒后跳过\n", day.Date, day.Weekday, day.DayType)
				continue
			}
			parts := make([]string, 0, len(day.Runs))
			for _, run := range day.Runs {
				state := "计划执行"
				switch {
				case run.Past:
					state = "时间已过"
				case run.Unknown:
					state = "暂停状态未知"
				case run.Paused:
					state = fmt.Sprintf("已暂停（规则 #%d）", run.PauseRules[0])
				}
				parts = append(parts, fmt.Sprintf("%s %s卡（%s）", run.Time, run.Shift, state))
			}
			fmt.Printf("  %s %s  %-22s %s\n", day.Date, day.Weekday, day.DayType, strings.Join(parts, "  "))
		}
	}
	fmt.Printf("说明：%s\n", report.Note)
}

func weekdayOf(date string) string {
	parsed, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return ""
	}
	return weekdayNames[parsed.Weekday()]
}
