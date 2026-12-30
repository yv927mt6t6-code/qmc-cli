package schedule

import (
	"fmt"
	"os"
	"strings"
	"time"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/runstore"
)

// PauseUsage 是暂停与恢复的用法。
const PauseUsage = "用法：qmc schedule pause (--today | --tomorrow | --from YYYY-MM-DD [--to YYYY-MM-DD]) [--shift 上班|下班] [--reason 理由]\n" +
	"      qmc schedule resume (--today | --tomorrow | --from YYYY-MM-DD [--to YYYY-MM-DD]) [--shift 上班|下班]"

// pauseRuleRecord 是暂停规则的 JSON 形态。
type pauseRuleRecord struct {
	ID        int64  `json:"id"`
	From      string `json:"from"`
	To        string `json:"to"`
	Shift     string `json:"shift"`
	Reason    string `json:"reason"`
	CreatedAt string `json:"created_at"`
}

// rulesReport 是 qmc schedule rules 的 JSON 形态。
type rulesReport struct {
	AsOf    string            `json:"as_of"`
	Account string            `json:"account"`
	Rules   []pauseRuleRecord `json:"rules"`
}

// pauseScope 是校验后的日期范围与场次。
type pauseScope struct {
	From  string
	To    string
	Shift int
	Text  string
}

// resolvePauseRange 校验日期参数，返回起止日期（含首尾）与场次。
// 非法组合一律在这里拒绝，不等到写库。
func resolvePauseRange(options Options) (pauseScope, error) {
	scope := pauseScope{}
	if options.To != "" && options.From == "" {
		return scope, fmt.Errorf("--to 要和 --from 一起用")
	}
	today := automationNow()
	from, to := "", ""
	switch {
	case options.Today && !options.Tomorrow && options.From == "":
		from = today.Format(time.DateOnly)
		to = from
	case options.Tomorrow && !options.Today && options.From == "":
		from = today.AddDate(0, 0, 1).Format(time.DateOnly)
		to = from
	case !options.Today && !options.Tomorrow && options.From != "":
		from = options.From
		to = options.To
		if to == "" {
			to = from
		}
	default:
		return scope, fmt.Errorf("需要且只能指定一个范围：--today、--tomorrow 或 --from YYYY-MM-DD（可配 --to）")
	}
	for _, value := range []string{from, to} {
		if _, err := time.Parse(time.DateOnly, value); err != nil {
			return scope, fmt.Errorf("日期 %q 格式不对，应写成 YYYY-MM-DD（例如 2026-12-31）", value)
		}
	}
	if from > to {
		return scope, fmt.Errorf("开始日期 %s 不能晚于结束日期 %s", from, to)
	}
	if to < today.Format(time.DateOnly) {
		return scope, fmt.Errorf("结束日期 %s 已经过去，暂停一段过去的日期没有意义", to)
	}
	shift, err := runstore.ParseShift(options.Shift)
	if err != nil {
		return scope, err
	}
	if err := runstore.ValidatePauseReason(options.Reason); err != nil {
		return scope, err
	}
	scope = pauseScope{From: from, To: to, Shift: shift,
		Text: (runstore.PauseRule{From: from, To: to, Shift: shift}).RangeText()}
	return scope, nil
}

// runPause 处理 pause 与 resume：暂停不改系统定时任务，也不影响手动签到。
func runPause(cfg *config.Config, action string, options Options) int {
	scope, err := resolvePauseRange(options)
	if err != nil {
		// validateAutomation 已经拦过一次，这里只是兜底。
		fmt.Println(err.Error())
		fmt.Println(PauseUsage)
		return 2
	}
	if !cfg.HasAccount() {
		printAutomationProblem(options, "未登录：无法确认暂停规则归属，请先运行 qmc login")
		return 1
	}
	if strings.TrimSpace(cfg.Phone) == "" {
		fmt.Fprintln(os.Stderr, "仅有 token，规则只适用于当前 token，手动更换后需重新设置。")
	}
	store, code := openAutomationStore(cfg, options)
	if store == nil {
		return code
	}
	defer store.Close()
	account := cfg.AccountKey()
	today := automationNow().Format(time.DateOnly)
	if action == "resume" {
		removed, err := store.Resume(account, scope.From, scope.To, scope.Shift, today)
		if err != nil {
			fmt.Println("解除暂停规则失败:", err)
			return 1
		}
		if removed == 0 {
			fmt.Printf("%s 范围内没有生效中的暂停规则，无需恢复。\n", scope.Text)
			return 1
		}
		fmt.Printf("已解除 %d 条暂停规则（范围 %s），自动签到按定时任务照常执行。\n", removed, scope.Text)
		return 0
	}
	id, created, err := store.AddPause(account, runstore.PauseRule{
		From: scope.From, To: scope.To, Shift: scope.Shift, Reason: options.Reason,
		CreatedAt: automationNow(),
	}, today)
	if err != nil {
		fmt.Println("写入暂停规则失败:", err)
		return 1
	}
	if !created {
		fmt.Printf("已有相同的暂停规则 #%d（%s），没有重复添加。\n", id, scope.Text)
		return 0
	}
	fmt.Printf("已暂停自动签到：#%d %s", id, scope.Text)
	if reason := strings.TrimSpace(options.Reason); reason != "" {
		fmt.Printf("，理由：%s", reason)
	}
	fmt.Println()
	fmt.Println("生效方式：定时任务照旧唤醒程序，但到点后跳过，不发成功通知；手动签到（qmc att checkin）不受影响。")
	fmt.Printf("规则在 %s 到期后自动失效；要提前恢复：qmc schedule resume --from %s --to %s", scope.To, scope.From, scope.To)
	if scope.Shift != runstore.ShiftAll {
		fmt.Printf(" --shift %s", runstore.ShiftText(scope.Shift))
	}
	fmt.Println()
	return 0
}

// runRules 列出生效中的暂停规则；到期的规则不会出现（读取时自动清理）。
func runRules(cfg *config.Config, options Options) int {
	store, code := openAutomationStore(cfg, options)
	if store == nil {
		return code
	}
	defer store.Close()
	now := automationNow()
	rules, err := store.ListPauses(cfg.AccountKey(), now.Format(time.DateOnly))
	if err != nil {
		printAutomationProblem(options, "读取暂停规则失败: "+err.Error())
		return 1
	}
	report := rulesReport{AsOf: now.Format(time.RFC3339), Account: accountLabel(cfg), Rules: []pauseRuleRecord{}}
	for _, rule := range rules {
		report.Rules = append(report.Rules, pauseRuleRecord{
			ID: rule.ID, From: rule.From, To: rule.To, Shift: runstore.ShiftText(rule.Shift),
			Reason: rule.Reason, CreatedAt: formatStamp(rule.CreatedAt),
		})
	}
	if options.JSON {
		if err := automationJSON(report); err != nil {
			return 1
		}
		return 0
	}
	if len(rules) == 0 {
		fmt.Println("没有生效中的暂停规则。")
		return 0
	}
	fmt.Printf("生效中的暂停规则（%d 条，账号 %s）：\n", len(rules), report.Account)
	for _, rule := range rules {
		shift := "全天"
		if rule.Shift != runstore.ShiftAll {
			shift = runstore.ShiftText(rule.Shift)
		}
		fmt.Printf("  #%d  %s 至 %s（%s）", rule.ID, rule.From, rule.To, shift)
		if rule.Reason != "" {
			fmt.Printf("  理由：%s", rule.Reason)
		}
		fmt.Println()
	}
	return 0
}
