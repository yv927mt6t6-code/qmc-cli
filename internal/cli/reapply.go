package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/flow"
	"strings"
	"time"
)

// errReapplyNotLoggedIn 表示读取表单定义时没有可用的登录态。
var errReapplyNotLoggedIn = errors.New("没有可用的登录态")

// errReapplyFetchFailed 表示只读拉取表单定义失败；调用方据此返回运行期错误码。
var errReapplyFetchFailed = errors.New("读取表单定义失败")

// reapplyFormFetcher 是读取表单定义的唯一入口：恰好一次只读 getForm。
// 做成变量是为了让单元测试换掉它：测试不许联网。
var reapplyFormFetcher = func(cfg *config.Config, token string) (api.ReapplyFormModel, error) {
	client := api.NewAttendanceClient(cfg.Referer, token, flow.APITimeout)
	return client.FetchReapplyFormModel(context.Background(), api.ReapplyReadReferer())
}

// reapplyPreviewFetcher 是发一次 preview 的唯一入口。
// preview 是提交前的校验与审批流程预览，不产生补卡申请记录。
var reapplyPreviewFetcher = func(cfg *config.Config, token string, formDefID string,
	fields []api.ReapplyField, referer string) (api.ReapplyPreviewSummary, error) {
	client := api.NewAttendanceClient(cfg.Referer, token, flow.APITimeout)
	return client.FetchReapplyPreview(context.Background(), formDefID, fields, referer)
}

func RunReapply(cfg *config.Config, options Options) int {
	if len(options.Date) == len("2006-01") {
		return runMonthlyReapply(cfg, options)
	}
	if options.Submit {
		reportReapplyProblem(options, "--submit 仅限 YYYY-MM 月度模式，未提交")
		return 2
	}
	target, err := reapplyTarget(options)
	if err != nil {
		reportReapplyProblem(options, err.Error())
		return 2
	}
	bukaTime, err := api.ReapplyBukaTime(target, time.Local)
	if err != nil {
		reportReapplyProblem(options, err.Error())
		return 2
	}
	model, source, readRequests, err := loadReapplyForm(cfg, options)
	if err != nil {
		if errors.Is(err, errReapplyNotLoggedIn) {
			reportReapplyLogin(cfg, options, "读取补卡表单定义需要可用的登录态（--fetch-form 不会自动登录或续期）。")
			return 1
		}
		if errors.Is(err, errReapplyFetchFailed) {
			reportReapplyProblem(options, err.Error())
			return 1
		}
		reportReapplyProblem(options, err.Error())
		return 2
	}
	build, err := api.BuildReapplyFields(model, target, options.Reason)
	if err != nil {
		reportReapplyProblem(options, err.Error())
		return 2
	}
	process := reapplyProcessStateOf(options)
	// 只有显式给了 --preview 才真的发那一次请求。
	var preview api.ReapplyPreviewSummary
	if options.Preview {
		token, err := reapplyReadToken(cfg)
		if err != nil {
			reportReapplyLogin(cfg, options, "预览补卡申请需要可用的登录态（--preview 不会自动登录或续期）。")
			return 1
		}
		preview, err = reapplyPreviewFetcher(cfg, token, model.FormDefID, build.Fields, api.ReapplyReadReferer())
		if err != nil {
			reportReapplyProblem(options, fmt.Sprintf("预览补卡申请失败：%v", err))
			return 1
		}
		process = reapplyProcessStateOfPreview(preview)
	}
	previewPayload := api.ReapplyPreviewPayload{FormDefID: model.FormDefID, Value: build.Fields}
	submit := api.ReapplySubmitPayload{
		FormDefID: model.FormDefID,
		FormData:  build.Fields,
		ProcessData: api.ReapplyProcessData{
			ProcessCode: process.ProcessCode,
			FormID:      preview.FormID,
			NodeDtos:    process.NodeDtos,
		},
	}
	// 只有 --confirm 才真的把请求体组装（加密 + 签名）出来；
	// --dry-run 永远是预览，谁也别想让它发出请求。
	assemble := options.Confirm && !options.DryRun
	if assemble {
		client := api.NewAttendanceClient("", "", flow.APITimeout)
		referer := api.ReapplyPageURL(bukaTime)
		previewRequest, err := client.PrepareReapplyRequest(api.ReapplyPreviewPath, previewPayload, referer)
		if err != nil {
			reportReapplyProblem(options, err.Error())
			return 1
		}
		submitRequest, err := client.PrepareReapplyRequest(api.ReapplySubmitPath, submit, referer)
		if err != nil {
			reportReapplyProblem(options, err.Error())
			return 1
		}
		requests := []api.ReapplyRequestSummary{previewRequest.Summary(), submitRequest.Summary()}
		note := "未发送任何补卡申请（sent=false）。"
		if options.FetchForm {
			note += "已只读获取表单。"
		}
		if options.Preview {
			note += "已调用 preview，不是提交。"
		} else {
			note += "审批人与抄送人未核实。"
		}
		if options.JSONOut {
			printJSON(map[string]any{"sent": false, "note": note, "requests": requests})
		} else {
			fmt.Println("加密后的请求体（已组装，未发送）")
			for _, request := range requests {
				fmt.Printf("  %s %s\n", request.Method, request.Path)
				fmt.Printf("    密文长度：%d 字符\n", request.BodyDataLength)
				fmt.Printf("    bodyData：%s\n", request.BodyData)
			}
			fmt.Println(note)
		}
		return 0
	}
	report := reapplyReport(target, len(model.AssemblyList), build, source, readRequests, process, preview)
	if options.JSONOut {
		printJSON(report)
		return 0
	}
	printReapplyReport(report)
	return 0
}

// reapplyProcessState 说明审批流程信息的状态。
type reapplyProcessState struct {
	// Source 是流程信息的来源："none"（没有）或 "cli"（命令行给的）。
	Source string
	// ProcessCode 是流程编码；来自命令行或 preview。
	ProcessCode string
	// NodeDtos 是审批与抄送节点；只用于本地组装，不进输出。
	NodeDtos []map[string]any
}

// reapplyProcessStateOf 按命令行给的流程信息判断状态。
// 命令行给的也只是「听说」，没核实过。
func reapplyProcessStateOf(options Options) reapplyProcessState {
	state := reapplyProcessState{Source: "none", NodeDtos: nodeDtosOf(options.NodeDtos)}
	if strings.TrimSpace(options.ProcessCode) != "" || strings.TrimSpace(options.NodeDtos) != "" {
		state.Source = "cli"
		state.ProcessCode = strings.TrimSpace(options.ProcessCode)
	}
	return state
}

// reapplyProcessStateOfPreview 用 preview 取到的流程信息。
//
// 节点与人有关，但输出只给角色名与人数，明细一律不展示。
func reapplyProcessStateOfPreview(preview api.ReapplyPreviewSummary) reapplyProcessState {
	state := reapplyProcessState{Source: "preview", ProcessCode: preview.ProcessCode}
	if len(preview.RawNodes) > 0 {
		state.NodeDtos = preview.RawNodes
	}
	return state
}

// loadReapplyForm 按来源拿表单定义：本地文件或只读拉一次。
//
// 返回值里的 readRequests 是这次为了拿表单定义发出的网络请求数：
// 离线模式恒为 0，--fetch-form 恒为 1。
func loadReapplyForm(cfg *config.Config, options Options) (api.ReapplyFormModel, string, int, error) {
	local := strings.TrimSpace(options.FormModel)
	if options.FetchForm && local != "" {
		return api.ReapplyFormModel{}, "", 0, fmt.Errorf("--fetch-form 与 --form-model 只能选一个")
	}
	if !options.FetchForm {
		model, err := loadReapplyFormModel(local)
		return model, "local", 0, err
	}
	token, err := reapplyReadToken(cfg)
	if err != nil {
		return api.ReapplyFormModel{}, "", 0, err
	}
	model, err := reapplyFormFetcher(cfg, token)
	if err != nil {
		return api.ReapplyFormModel{}, "", 0, fmt.Errorf("%w：%v", errReapplyFetchFailed, err)
	}
	return model, "fetched", 1, nil
}

// reapplyReadToken 只在本地判断现有登录态能不能用：看有没有 token、是不是还没过期。
//
// 不探测接口、不自动登录、不续期、不重试：读取表单定义只用现成的 token。
func reapplyReadToken(cfg *config.Config) (string, error) {
	if !auth.HasToken(cfg) {
		return "", errReapplyNotLoggedIn
	}
	if valid, _ := auth.TokenIsValid(cfg, cfg.Token, false); !valid {
		return "", errReapplyNotLoggedIn
	}
	return cfg.Token, nil
}

// reapplyReport 汇总要展示的内容。
//
// 这里只放非敏感摘要：目标（命令行给的）、组件与字段个数、接口路径、密文与长度。
// 表单内容、申请事由、字段值、bukaTime、密钥、认证与可复用请求头一律不放。
func reapplyReport(target api.ReapplyTarget, components int, build api.ReapplyBuild,
	source string, readRequests int,
	process reapplyProcessState, preview api.ReapplyPreviewSummary) map[string]any {
	skipped := build.SkippedTypes
	if skipped == nil {
		skipped = []string{}
	}
	nodes := preview.Nodes
	if nodes == nil {
		nodes = []api.ReapplyPreviewNode{}
	}
	report := map[string]any{
		"target": map[string]any{
			"date":  target.Date,
			"shift": target.Shift.Label(),
			"time":  target.Time,
		},
		"formComponents": components,
		"fieldsBuilt":    len(build.Fields),
		"skippedTypes":   skipped,
		"columnsOmitted": build.ColumnsOmitted,
		// 表单填好不等于审批流程就绪：这两件事分开记。
		"formFilled":        true,
		"approvalReady":     preview.ApprovalReady(),
		"approversVerified": preview.HasKind("approval"),
		"ccVerified":        preview.HasKind("cc"),
		"processInfoSource": process.Source,
		"submitReady":       false,
		// 流程编码只报存在与长度，不报值：它算记录标识。
		"processCodePresent": process.ProcessCode != "",
		"processCodeLength":  len(process.ProcessCode),
		"previewRun":         process.Source == "preview",
		"previewErrorCount":  preview.ErrorCount,
		"processNodes":       nodes,
		"formSource":         source,
		"formReadRequests":   readRequests,
		"endpoints":          []string{api.ReapplyPreviewPath, api.ReapplySubmitPath},
		"sent":               false,
		"note":               reapplyNote(process),
	}
	return report
}

// reapplyNote 说明这次做了什么、没做什么。
func reapplyNote(process reapplyProcessState) string {
	switch process.Source {
	case "preview":
		return "sent=false：没有发送任何补卡申请；读取表单定义只是只读查询，与提交无关。" +
			"表单已填好，preview 取到了流程信息（只有角色名与人数），人员明细未展示；" +
			"预览成功不代表已提交或审批通过"
	case "cli":
		return "sent=false：没有发送任何补卡申请；读取表单定义只是只读查询，与提交无关。" +
			"表单已填好，流程信息来自命令行输入（未核实），提交体不完整，不能直接提交"
	default:
		return "sent=false：没有发送任何补卡申请；读取表单定义只是只读查询，与提交无关。" +
			"表单已填好，但审批人与抄送人未核实（按观察来自 formData/preview，本阶段没有调用它），" +
			"提交体不完整，不能直接提交"
	}
}

// reapplyTarget 解析目标：哪一天、哪个场次、补卡时间。
func reapplyTarget(options Options) (api.ReapplyTarget, error) {
	date := strings.TrimSpace(options.Date)
	if date == "" {
		return api.ReapplyTarget{}, fmt.Errorf("缺少 --date：补哪一天的卡（YYYY-MM-DD）")
	}
	shift, err := api.ParseReapplyShift(options.Shift)
	if err != nil {
		return api.ReapplyTarget{}, err
	}
	clock := strings.TrimSpace(options.ShiftTime)
	if clock == "" {
		clock = config.DefaultOnDutyTime
		if shift == api.ReapplyOffDuty {
			clock = config.DefaultOffDutyTime
		}
	}
	return api.ReapplyTarget{Date: date, Shift: shift, Time: clock}, nil
}

// loadReapplyFormModel 读本地导出的表单定义。
func loadReapplyFormModel(path string) (api.ReapplyFormModel, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return api.ReapplyFormModel{}, fmt.Errorf(
			"缺少表单定义：用 --form-model 指一份本地导出的定义，或用 --fetch-form 只读拉一次")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		// 报错不带文件路径：路径里可能有人的名字。
		if os.IsNotExist(err) {
			return api.ReapplyFormModel{}, fmt.Errorf("--form-model 指的表单定义文件不存在")
		}
		return api.ReapplyFormModel{}, fmt.Errorf("--form-model 指的表单定义文件读不了")
	}
	return api.ParseReapplyFormModel(data)
}

// nodeDtosOf 读预览返回的审批流节点（可选）。
func nodeDtosOf(path string) []map[string]any {
	path = strings.TrimSpace(path)
	if path == "" {
		return []map[string]any{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return []map[string]any{}
	}
	var nodes []map[string]any
	if err := json.Unmarshal(data, &nodes); err != nil {
		return []map[string]any{}
	}
	return nodes
}

// printReapplyReport 打印报告：只展示非敏感摘要与密文。
//
// 不展示也不打印：表单内容、字段值、申请事由、bukaTime 之类的 URL 参数、
// 会话密钥、认证信息与可复用请求头。
func printReapplyReport(report map[string]any) {
	target, _ := report["target"].(map[string]any)
	fmt.Println("补卡申请（只组装，不发送）")
	if target != nil {
		fmt.Printf("  目标日期：%v\n", target["date"])
		fmt.Printf("  场次：%v\n", target["shift"])
		fmt.Printf("  补卡时间：%v\n", target["time"])
	}
	fmt.Printf("  表单组件：%v 个\n", report["formComponents"])
	fmt.Printf("  生成字段：%v 个\n", report["fieldsBuilt"])
	fmt.Println("  表单：已填好")
	switch report["processInfoSource"] {
	case "preview":
		fmt.Println("  审批与抄送：preview 取到了节点（只有角色名与人数，明细不展示）")
	case "cli":
		fmt.Println("  审批与抄送：流程信息来自命令行输入（未核实）")
	default:
		fmt.Println("  审批与抄送：未核实 —— 审批人和抄送人尚未取到")
	}
	if report["previewRun"] == true {
		fmt.Println("  提交体：本地组装，未发送；预览不代表审批通过")
	} else {
		fmt.Println("  提交体：不完整，不能直接提交（缺审批与抄送信息）")
	}
	if nodes, ok := report["processNodes"].([]api.ReapplyPreviewNode); ok && len(nodes) > 0 {
		fmt.Println("  流程节点：")
		for _, node := range nodes {
			fmt.Printf("    %s（%s，%s）：操作人 %d 人，候选人 %d 人，规则里点名的审批人 %d 人，待选 %d 人\n",
				node.Role, node.Type, node.Kind,
				node.OperatorCount, node.ApproverCount, node.RuleApprovalCount, node.SelectUserCount)
		}
	}
	if count, ok := report["previewErrorCount"].(int); ok && count > 0 {
		fmt.Printf("  校验错误：%d 条（原文可能带人名，这里不展示）\n", count)
	}
	if skipped, ok := report["skippedTypes"].([]string); ok && len(skipped) > 0 {
		fmt.Printf("  跳过的可选组件：%s（没有可靠资料，不猜，也不自动填人）\n", strings.Join(skipped, "、"))
	}
	if omitted, ok := report["columnsOmitted"].(int); ok && omitted > 0 {
		fmt.Printf("  %d 个字段没有列名，已省略 column 键\n", omitted)
	}
	switch report["formSource"] {
	case "fetched":
		fmt.Println("  表单来源：--fetch-form（用现有登录态只读读取）")
		fmt.Printf("  读取表单：%v 次只读 getForm 请求（只读，与提交无关）\n", report["formReadRequests"])
	default:
		fmt.Println("  表单来源：本地 --form-model（离线）")
		fmt.Println("  读取表单：0 次网络请求")
	}
	fmt.Println()
	fmt.Println("组装目标（不会发送补卡申请）：")
	if endpoints, ok := report["endpoints"].([]string); ok {
		for _, path := range endpoints {
			fmt.Printf("  POST %s\n", path)
		}
	}
	fmt.Println()
	fmt.Println("未发送任何补卡申请（sent=false）。")
	fmt.Println("预览不显示表单内容与申请事由。加 --confirm 只打印密文和未提交提示。")
}

// reportReapplyProblem 统一处理补卡命令的失败。
func reportReapplyProblem(options Options, message string) {
	if options.JSONOut {
		fmt.Fprintln(os.Stderr, message)
		return
	}
	fmt.Println(message)
}

// reportReapplyLogin 提示先登录：读取表单定义只用现成的登录态，不会自动登录或续期。
func reportReapplyLogin(cfg *config.Config, options Options, detail string) {
	if options.JSONOut {
		fmt.Fprintln(os.Stderr, "未登录：需要可用的登录态，先跑 qmc login")
		return
	}
	printNotLoggedIn(cfg, detail)
}
