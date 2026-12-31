package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"strings"
	"time"
)

// oaAPITimeout 是 OA 接口的默认超时。
const oaAPITimeout = 20 * time.Second

type OAReader interface {
	PendingCount(ctx context.Context) (int, error)
	ListTasks(ctx context.Context, kind api.OAListKind, page, size int, title string) ([]api.OATaskRecord, error)
	FormDetail(ctx context.Context, formInstID, formKey string) (*api.OADetail, error)
	ActionRecords(ctx context.Context, processInstanceID string) (*api.OAActionRecords, error)
}

var OpenOA = func(ctx context.Context, cfg *config.Config) (OAReader, error) {
	token, err := auth.EnsureOAToken(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return api.NewOAClient(api.OAReferer, token, oaAPITimeout), nil
}

// RunOA 只读查询 OA（办公）单据。
//
// 这一层只做「查」：不提交、不审批、不撤回、不标已读、不下载附件，
// 也不碰考勤的登录态、通讯录同步与签到流程。
// OA 凭据与考勤凭据分开：这里既不读考勤 token，也不写 .env。
func RunOA(cfg *config.Config, options Options, action string) int {
	switch action {
	case "count":
		return runOACount(cfg, options)
	case "list":
		return runOAList(cfg, options)
	case "detail":
		return runOADetail(cfg, options)
	case "flow":
		return runOAFlow(cfg, options)
	default:
		fmt.Fprintln(os.Stderr, "未知的 qmc oa 子命令")
		return 2
	}
}

// runOACount 查待我审批的数量。
func runOACount(cfg *config.Config, options Options) int {
	client, code, ok := oaClient(cfg)
	if !ok {
		return code
	}
	count, err := client.PendingCount(context.Background())
	if err != nil {
		reportOAFailure(cfg, err)
		return 1
	}
	if options.JSONOut {
		return printJSONResult(options, map[string]int{"pendingCount": count})
	}
	fmt.Printf("待我审批：%d 条\n", count)
	return 0
}

// runOAList 查某一类单据列表。
func runOAList(cfg *config.Config, options Options) int {
	kind, err := oaListKind(options.OAType)
	if err != nil {
		fmt.Fprintf(os.Stderr, "参数错误：%v\n", err)
		return 2
	}
	page, size, err := oaPaging(options.OAPage, options.OASize)
	if err != nil {
		fmt.Fprintf(os.Stderr, "参数错误：%v\n", err)
		return 2
	}
	if !api.ValidOATitle(options.OATitle) {
		fmt.Fprintf(os.Stderr, "参数错误：标题筛选需为单行，最多 %d 个字\n", api.OAMaxTitleLength)
		return 2
	}
	client, code, ok := oaClient(cfg)
	if !ok {
		return code
	}
	items, err := client.ListTasks(context.Background(), kind, page, size, strings.TrimSpace(options.OATitle))
	if err != nil {
		reportOAFailure(cfg, err)
		return 1
	}
	if options.JSONOut {
		if items == nil {
			items = []api.OATaskRecord{}
		}
		return printJSONResult(options, map[string]any{
			"kind":  string(kind),
			"label": kind.Label(),
			"page":  page,
			"size":  size,
			"count": len(items),
			"items": items,
		})
	}
	printOAList(kind, page, size, items)
	return 0
}

// runOADetail 查单据详情。
func runOADetail(cfg *config.Config, options Options) int {
	formInstID := options.OAFormInstID
	if !api.ValidOAIdentifier(formInstID) || options.OAFormKey != "" && !api.ValidOAIdentifier(options.OAFormKey) {
		fmt.Fprintln(os.Stderr, "参数错误：请检查 --form-inst-id（表单实例 id）与可选的 --form-key")
		return 2
	}
	client, code, ok := oaClient(cfg)
	if !ok {
		return code
	}
	detail, err := client.FormDetail(context.Background(), formInstID, options.OAFormKey)
	if err != nil || detail == nil {
		reportOAFailure(cfg, err)
		return 1
	}
	if options.JSONOut {
		return printJSONResult(options, detail)
	}
	printOADetail(detail)
	return 0
}

// runOAFlow 查审批流转记录。
func runOAFlow(cfg *config.Config, options Options) int {
	processInstanceID := options.OAProcessInstanceID
	if !api.ValidOAIdentifier(processInstanceID) {
		fmt.Fprintln(os.Stderr, "参数错误：请检查 --process-instance-id（列表里的流程实例 id）")
		return 2
	}
	client, code, ok := oaClient(cfg)
	if !ok {
		return code
	}
	records, err := client.ActionRecords(context.Background(), processInstanceID)
	if err != nil || records == nil {
		reportOAFailure(cfg, err)
		return 1
	}
	if options.JSONOut {
		if records.Nodes == nil {
			records.Nodes = []api.OANode{}
		}
		return printJSONResult(options, records)
	}
	printOAFlow(processInstanceID, records)
	return 0
}

// oaClient 拿 OA 客户端。没登录时打印提示并返回退出码。
func oaClient(cfg *config.Config) (OAReader, int, bool) {
	client, err := OpenOA(context.Background(), cfg)
	if err != nil {
		reportOAFailure(cfg, err)
		return nil, 1, false
	}
	return client, 0, true
}

// oaListKind 解析列表口径；没给就是待我审批。
func oaListKind(value string) (api.OAListKind, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return api.OAListPending, nil
	}
	kind, ok := api.ParseOAListKind(value)
	if !ok {
		return "", fmt.Errorf("列表口径只能是 pending / mine / approved / notice（或中文说法）")
	}
	return kind, nil
}

// oaPaging 校验分页参数。
// 页码与每页条数都要显式给（命令行上默认值是 1 与 30），
// 给 0 视为写错，直接报错，不当成「省略」。
func oaPaging(page, size int) (int, int, error) {
	if page < 1 || page > api.OAMaxPage {
		return 0, 0, fmt.Errorf("页码应在 1-%d 之间", api.OAMaxPage)
	}
	if size < 1 || size > api.OAMaxPageSize {
		return 0, 0, fmt.Errorf("每页条数应在 1-%d 之间", api.OAMaxPageSize)
	}
	return page, size, nil
}

// reportOAFailure 打印 OA 查询失败的原因。
// 一条凭据都没有时按「未登录」处理，告诉用户去 qmc login。
func reportOAFailure(cfg *config.Config, err error) {
	switch {
	case errors.Is(err, auth.ErrNotLoggedIn):
		printNotLoggedInTo(os.Stderr, cfg, "缺少可用的 OA 凭据或当前账号的登录信息。")
	case errors.Is(err, auth.ErrWrongPassword):
		fmt.Fprintln(os.Stderr, "账号或密码错误。别连续重试，可能会锁账号。")
	case errors.Is(err, auth.ErrOAIdentity):
		fmt.Fprintln(os.Stderr, auth.ErrOAIdentity)
	case errors.Is(err, api.ErrOAResponse):
		fmt.Fprintln(os.Stderr, api.ErrOAResponse)
	default:
		if failure, ok := errors.AsType[*api.OAError](err); ok {
			fmt.Fprintln(os.Stderr, failure)
			return
		}
		fmt.Fprintln(os.Stderr, "OA 查询失败，请检查网络、登录状态及查询权限")
	}
}

// printOAList 打印列表。
func printOAList(kind api.OAListKind, page, size int, items []api.OATaskRecord) {
	fmt.Printf("%s（%s）· 第 %d 页 · 每页 %d 条 · 本页 %d 条\n", kind.Label(), string(kind), page, size, len(items))
	if len(items) == 0 {
		fmt.Println("（本页为空）")
		return
	}
	for index, item := range items {
		fmt.Printf("%d. %s\n", index+1, orEmpty(item.Title, "（无标题）"))
		fmt.Printf("   发起时间：%s · 发起人：%s · 状态：%s\n",
			orEmpty(item.LaunchTime, "（未知）"),
			orEmpty(item.InitiatorRealName, "（未知）"),
			oaStatusText(item))
		if item.FormInstID != "" || item.ProcessInstanceID != "" {
			fmt.Printf("   表单实例：%s · 流程实例：%s\n", orEmpty(item.FormInstID, "（无）"), orEmpty(item.ProcessInstanceID, "（无）"))
		}
		if item.FormModelCode != "" {
			fmt.Printf("   表单编码（formModelCode）：%s\n", item.FormModelCode)
		}
		if item.TaskID != "" {
			fmt.Printf("   任务 id：%s\n", item.TaskID)
		}
		for _, field := range item.Summary {
			fmt.Printf("   %s：%s\n", field.Key, field.Value)
		}
	}
}

// oaStatusText 组装单据状态的中文说法。
func oaStatusText(item api.OATaskRecord) string {
	desc := strings.TrimSpace(item.ApproveResultDesc)
	result := strings.TrimSpace(item.ApproveResult)
	switch {
	case desc != "" && result != "":
		return fmt.Sprintf("%s（%s）", desc, result)
	case desc != "":
		return desc
	case result != "":
		return result
	default:
		return "（未知）"
	}
}

// printOADetail 打印单据详情。
func printOADetail(detail *api.OADetail) {
	if detail == nil {
		fmt.Println("（接口没有返回详情）")
		return
	}
	fmt.Println("单据详情")
	fmt.Printf("  标题：%s\n", orEmpty(detail.Title, "（无标题）"))
	fmt.Printf("  表单实例：%s\n", orEmpty(detail.FormInstID, "（无）"))
	fmt.Printf("  发起时间：%s\n", orEmpty(detail.InitiationTime, "（未知）"))
	fmt.Printf("  审批状态：%s\n", oaDetailStatus(detail))
	if len(detail.Fields) == 0 {
		fmt.Println("  表单字段：（没有可展示的字段）")
		return
	}
	fmt.Println("  表单字段：")
	for _, field := range detail.Fields {
		label := field.Label
		if label == "" {
			label = field.Key
		}
		fmt.Printf("    %s：%s\n", label, field.Value)
	}
}

// oaDetailStatus 组装详情的状态说法。
func oaDetailStatus(detail *api.OADetail) string {
	desc := strings.TrimSpace(detail.ApproveResultDesc)
	result := strings.TrimSpace(detail.ApproveResult)
	switch {
	case desc != "" && result != "":
		return fmt.Sprintf("%s（%s）", desc, result)
	case desc != "":
		return desc
	case result != "":
		return result
	default:
		return "（未知）"
	}
}

// printOAFlow 打印审批流转记录。
func printOAFlow(processInstanceID string, records *api.OAActionRecords) {
	if records == nil {
		fmt.Println("（接口没有返回流转记录）")
		return
	}
	fmt.Printf("审批流转（流程实例 %s）\n", orEmpty(processInstanceID, "（无）"))
	if records.ProcessCode != "" || records.ProcessResult != "" {
		fmt.Printf("  流程：%s · 结果：%s · 已通过节点：%s\n",
			orEmpty(records.ProcessCode, "（未知）"),
			orEmpty(records.ProcessResult, "（未知）"),
			orEmpty(records.ApprovedNodeNum, "（未知）"))
	}
	if len(records.Nodes) == 0 {
		fmt.Println("  （没有流转节点）")
		return
	}
	for index, node := range records.Nodes {
		fmt.Printf("  %d. %s · %s · %s\n", index+1,
			orEmpty(node.NodeName, "（未命名节点）"),
			orEmpty(node.StatusDesc, orEmpty(node.Status, "（状态未知）")),
			orEmpty(node.ApprovalTime, "（时间未知）"))
		if len(node.Operators) > 0 {
			fmt.Printf("     处理人：%s\n", strings.Join(node.Operators, "、"))
		}
		if node.Opinion != "" {
			fmt.Printf("     意见：%s\n", node.Opinion)
		}
		if node.Remark != "" {
			fmt.Printf("     备注：%s\n", node.Remark)
		}
	}
}

// orEmpty 给空串一个占位说法。
func orEmpty(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
