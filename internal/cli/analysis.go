package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"qmc-attendance/internal/analysis"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
)

// analysisPeriod 把区间参数解析成一个统计区间；几个区间参数互斥，都不给时取当月。
func analysisPeriod(options Options, now time.Time) (analysis.Period, error) {
	given := 0
	for _, value := range []string{options.Month, options.Week, options.Year} {
		if strings.TrimSpace(value) != "" {
			given++
		}
	}
	if options.DaysSet || options.Days != 0 {
		given++
	}
	if given > 1 {
		return analysis.Period{}, errors.New("参数冲突：--month、--week、--year 与 --days 只能指定一个")
	}
	switch {
	case strings.TrimSpace(options.Month) != "":
		return analysis.MonthPeriod(options.Month, now)
	case strings.TrimSpace(options.Week) != "":
		return analysis.WeekPeriod(options.Week, now)
	case strings.TrimSpace(options.Year) != "":
		return analysis.YearPeriod(options.Year, now)
	case options.DaysSet || options.Days != 0:
		return analysis.DaysPeriod(options.Days, now)
	}
	return analysis.MonthPeriod("", now)
}

// analysisDays 拉取各月份的月历明细，复用 qmc att history 的接口与解析。
// 请求失败或不完整的月份记入 missing，不拿半份月历充数。
func analysisDays(client *api.AttendanceClient, months []string, now time.Time) ([]api.HistoryDay, []string) {
	var days []api.HistoryDay
	var missing []string
	for _, month := range months {
		groups, err := AttendanceHistoryOf(client, month)
		if err != nil {
			missing = append(missing, month)
			continue
		}
		monthDays, ok := api.ParseHistoryMonth(groups, month, now)
		if !ok {
			missing = append(missing, month)
			continue
		}
		days = append(days, monthDays...)
	}
	return days, missing
}

// allMissing 报告一个区间需要的月份是否全部没拿到数据。
func allMissing(months, missing []string) bool {
	return len(months) > 0 && len(missingWithin(months, missing)) == len(months)
}

// missingWithin 挑出一个区间需要的月份里缺失的那些。
func missingWithin(months, missing []string) []string {
	var found []string
	for _, month := range months {
		if slices.Contains(missing, month) {
			found = append(found, month)
		}
	}
	return found
}

// analysisToken 校验区间参数后取登录态；参数错误退出码 2，查询失败 1。
func analysisToken(cfg *config.Config, options Options) (string, int, bool) {
	token, err := AuthEnsureToken(cfg, !options.NoProbe)
	if err != nil {
		return "", analysisProblem(options, err.Error(), 1), false
	}
	return token, 0, true
}

// printJSONResult 输出机器结果：写出失败按普通错误返回非零，不再回退到 Go 值打印。
func printJSONResult(options Options, value any) int {
	if err := printJSON(value); err != nil {
		return analysisProblem(options, "JSON 写出失败", 1)
	}
	return 0
}

func analysisProblem(options Options, message string, code int) int {
	if options.JSONOut || options.Format == "json" {
		fmt.Fprintln(os.Stderr, message)
	} else {
		fmt.Println(message)
	}
	return code
}

// RunSlots 只读一个月的月历。整月无法核对时，不能把查询结果报成零场次。
func RunSlots(cfg *config.Config, options Options, state int) int {
	now := CensusMonthOf()
	period, err := analysis.MonthPeriod(options.Month, now)
	if err != nil {
		if errors.Is(err, analysis.ErrFutureMonth) {
			fmt.Fprintln(os.Stderr, "--month", analysis.ErrFutureMonth)
		} else {
			fmt.Fprintln(os.Stderr, "--month 月份格式应为 YYYY-MM")
		}
		return 2
	}
	token, err := AuthEnsureToken(cfg, !options.NoProbe)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrNotLoggedIn):
			printNotLoggedInTo(os.Stderr, cfg, "")
		case errors.Is(err, auth.ErrWrongPassword):
			fmt.Fprintf(os.Stderr, "%s。别连续重试，可能会锁账号。\n", auth.ErrWrongPassword)
		default:
			fmt.Fprintln(os.Stderr, "考勤身份验证失败，请检查登录状态")
		}
		return 1
	}
	days, missing := analysisDays(clientFor(cfg, token), period.Months, now)
	if len(missing) != 0 {
		fmt.Fprintln(os.Stderr, period.Label, "考勤月历查询失败或不完整，无法统计场次")
		return 1
	}
	report, ok := analysis.FilterSlots(days, period.Clip(now), state)
	if !ok {
		fmt.Fprintln(os.Stderr, period.Label, "考勤场次信息不完整或存在冲突，无法统计场次")
		return 1
	}
	if options.JSONOut {
		return printJSONResult(options, report)
	}
	fmt.Println(analysis.FormatSlots(report))
	return 0
}

// RunAnomalies 检查一段时间内的考勤异常，只在终端展示，不推送、不补卡。
func RunAnomalies(cfg *config.Config, options Options) int {
	now := CensusMonthOf()
	period, err := analysisPeriod(options, now)
	if err != nil {
		return analysisProblem(options, err.Error(), 2)
	}
	token, code, ok := analysisToken(cfg, options)
	if !ok {
		return code
	}
	days, missing := analysisDays(clientFor(cfg, token), period.Months, now)
	if allMissing(period.Months, missing) {
		return analysisProblem(options, "考勤明细查询失败或不完整，未做判断", 1)
	}
	inRange := make([]api.HistoryDay, 0, len(days))
	for _, day := range days {
		if period.Contains(day.Date) {
			inRange = append(inRange, day)
		}
	}
	result := analysis.FindAnomalies(inRange, cfg.AccountKey(), period.Label, now)
	result.MissingMonths = missingWithin(period.Months, missing)
	result.DataComplete = len(result.MissingMonths) == 0
	if options.JSONOut {
		return printJSONResult(options, result)
	}
	fmt.Println(analysis.FormatAnomalies(result))
	return 0
}

// RunReport 生成时段考勤报表，可对比上一期；跨度只按有效配对计算。
func RunReport(cfg *config.Config, options Options) int {
	now := CensusMonthOf()
	period, err := analysisPeriod(options, now)
	if err == nil && options.Deduct < 0 {
		err = errors.New("--deduct 应为不小于 0 的分钟数")
	}
	if err != nil {
		return analysisProblem(options, err.Error(), 2)
	}
	period = period.Clip(now)
	months := slices.Clone(period.Months)
	var previous analysis.Period
	if options.Compare {
		previous = period.Previous(now)
		for _, month := range previous.Months {
			if !slices.Contains(months, month) {
				months = append(months, month)
			}
		}
	}
	token, code, ok := analysisToken(cfg, options)
	if !ok {
		return code
	}
	days, missing := analysisDays(clientFor(cfg, token), months, now)
	if allMissing(period.Months, missing) {
		return analysisProblem(options, "考勤明细查询失败或不完整，无法生成报表", 1)
	}
	stats := analysis.Summarize(days, period, options.Deduct, missingWithin(period.Months, missing), now)
	if options.Compare {
		previousMissing := missingWithin(previous.Months, missing)
		switch {
		case allMissing(previous.Months, missing):
			stats.Notes = append(stats.Notes, fmt.Sprintf("对比：上一期（%s）没有拿到完整明细，无法对比", previous.Label))
		default:
			comparison := analysis.Compare(stats, analysis.Summarize(days, previous, options.Deduct, previousMissing, now))
			stats.Compare = &comparison
		}
	}
	if options.JSONOut {
		return printJSONResult(options, stats)
	}
	fmt.Println(analysis.FormatStats(stats))
	return 0
}

// RunCalendar 打印一个月的考勤月历。
func RunCalendar(cfg *config.Config, options Options) int {
	now := CensusMonthOf()
	month, err := analysis.ParseMonth(options.Month, now)
	if err != nil {
		return analysisProblem(options, err.Error(), 2)
	}
	token, code, ok := analysisToken(cfg, options)
	if !ok {
		return code
	}
	days, missing := analysisDays(clientFor(cfg, token), []string{month}, now)
	if len(missing) > 0 {
		return analysisProblem(options, "考勤月历查询失败或不完整", 1)
	}
	calendar := analysis.BuildCalendar(days, month, now)
	if options.JSONOut {
		return printJSONResult(options, calendar)
	}
	fmt.Println(analysis.RenderCalendar(calendar, calendarColor(options)))
	return 0
}

// calendarColor 决定月历是否着色：标准输出是终端、没有 --no-color 也不是 JSON 输出。
func calendarColor(options Options) bool {
	return !options.NoColor && !options.JSONOut && isTerminalFile(os.Stdout)
}

// RunExport 导出逐场次考勤记录（CSV 或 JSON），只含考勤必需字段。
func RunExport(cfg *config.Config, options Options) int {
	if strings.EqualFold(strings.TrimSpace(options.Format), "json") {
		// --format json 的标准输出只装 JSON：过程日志一律走标准错误。
		log.SetOutput(os.Stderr)
		defer log.SetOutput(nil)
	}
	now := CensusMonthOf()
	format := strings.ToLower(strings.TrimSpace(options.Format))
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "json" {
		return analysisProblem(options, "--format 只支持 csv 或 json", 2)
	}
	period, err := analysisPeriod(options, now)
	if err != nil {
		return analysisProblem(options, err.Error(), 2)
	}
	period = period.Clip(now)
	token, code, ok := analysisToken(cfg, options)
	if !ok {
		return code
	}
	days, missing := analysisDays(clientFor(cfg, token), period.Months, now)
	if allMissing(period.Months, missing) {
		return analysisProblem(options, "考勤明细查询失败或不完整，没有可导出的数据", 1)
	}
	result := analysis.NewExport(period, missingWithin(period.Months, missing), now)
	result.Items = analysis.ExportRecords(days, period, now)
	if format == "json" {
		return printJSONResult(options, result)
	}
	if len(result.MissingMonths) > 0 {
		fmt.Fprintf(os.Stderr, "注意：%s 没有拿到完整明细，导出只含拿到的数据\n", strings.Join(result.MissingMonths, "、"))
	}
	if err := analysis.WriteCSV(os.Stdout, result.Items); err != nil {
		return analysisProblem(options, "写出 CSV 失败", 1)
	}
	return 0
}
