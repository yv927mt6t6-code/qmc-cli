package api

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
)

func (client *AttendanceClient) MonthlyMissing(ctx context.Context, month string, now time.Time) ([]MissingSlot, error) {
	groups, err := client.CensusMonthEv(ctx, month)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, err
	}
	if err != nil {
		return nil, newAPIError("月报查询失败")
	}
	slots, complete := ParseMissingSlots(groups, month, now)
	if !complete {
		return nil, newAPIError("月报明细不完整或存在冲突")
	}
	return slots, nil
}

type ApprovalPeople struct {
	Operators  []string `json:"operators"`
	Candidates []string `json:"candidates"`
	Status     string   `json:"status"`
}

func displayNames(items []any) []string {
	var names []string
	for _, item := range items {
		person, _ := item.(map[string]any)
		name := strings.TrimSpace(reapplyString(person, "realName"))
		if name == "" {
			name = strings.TrimSpace(reapplyString(person, "realname"))
		}
		if name == "" || len([]rune(name)) > 30 || strings.IndexFunc(name, func(char rune) bool {
			return !unicode.IsLetter(char) && !strings.ContainsRune(" ·-.'", char)
		}) >= 0 {
			continue
		}
		names = append(names, name)
	}
	return names
}

func (summary ReapplyPreviewSummary) People(kind string) ApprovalPeople {
	people := ApprovalPeople{Status: "未核实", Operators: []string{}, Candidates: []string{}}
	if len(summary.RawNodes) == 0 {
		return people
	}
	unknown := false
	found := false
	for _, node := range summary.RawNodes {
		role := reapplyNodeKind(node)
		if role == "unknown" {
			unknown = true
		}
		if role != kind {
			continue
		}
		found = true
		operators, _ := node["operatorList"].([]any)
		props, _ := node["properties"].(map[string]any)
		candidates, _ := props["allApprovers"].([]any)
		people.Operators = append(people.Operators, displayNames(operators)...)
		people.Candidates = append(people.Candidates, displayNames(candidates)...)
	}
	switch {
	case len(people.Operators) > 0:
		people.Status = "服务端操作人"
	case len(people.Candidates) > 0:
		people.Status = "仅候选"
	case !found && !unknown:
		people.Status = "无节点"
	case found:
		people.Status = "无显示名"
	}
	return people
}

func MonthlyFields(model ReapplyFormModel, target ReapplyTarget, reason string) (ReapplyBuild, error) {
	if model.FormType != "PROC" || strings.TrimSpace(model.FormID) == "" || strings.TrimSpace(model.FormDefID) == "" {
		return ReapplyBuild{}, newAPIError("表单类型或标识未核实")
	}
	var dates, reasons int
	seen := make(map[string]bool)
	for _, node := range model.AssemblyList {
		if strings.TrimSpace(node.ID) == "" || seen[node.ID] || len(node.Slots) > 0 {
			return ReapplyBuild{}, newAPIError("表单组件标识或结构未核实")
		}
		seen[node.ID] = true
		switch {
		case node.Type == "date" && node.Props.Required && node.Props.Label == "补卡时间" && node.Props.Radio == "YYYY-MM-DD HH:mm":
			dates++
		case node.Type == "textarea" && node.Props.Required && node.Props.Label == "补卡理由" && node.Props.MaxLength > 0:
			reasons++
		case node.Props.Required:
			return ReapplyBuild{}, newAPIError("存在未支持的必填组件")
		default:
			return ReapplyBuild{}, newAPIError("表单含未核实组件")
		}
	}
	if dates != 1 || reasons != 1 || strings.TrimSpace(reason) == "" {
		return ReapplyBuild{}, newAPIError("补卡时间或理由字段不完整")
	}
	return BuildReapplyFields(model, target, reason)
}

type MonthlyApplication struct {
	target  ReapplyTarget
	payload ReapplySubmitPayload
}

func PrepareMonthlyApplication(slot MissingSlot, model ReapplyFormModel, build ReapplyBuild, preview ReapplyPreviewSummary) (MonthlyApplication, string) {
	var problems []string
	if slot.Application == ApplicationExists {
		return MonthlyApplication{}, "已有补卡申请"
	}
	if slot.Application != ApplicationAbsent {
		problems = append(problems, "已有申请状态未核实")
	}
	if slot.Blocked != "" || strings.TrimSpace(slot.NodeID) == "" {
		problems = append(problems, "缺卡节点未核实")
	}
	if build.ColumnsOmitted != 2 || len(build.Fields) != 2 || len(build.SkippedTypes) > 0 {
		problems = append(problems, "提交字段或 column 规则未核实")
	}
	if model.FormDefVersion() == "" || preview.FormID != model.FormDefID {
		problems = append(problems, "流程表单版本未核实")
	}
	if issue := processIssue(preview); issue != "" {
		problems = append(problems, issue)
	}
	if len(problems) > 0 {
		return MonthlyApplication{}, strings.Join(problems, "；")
	}
	return MonthlyApplication{target: slot.Target, payload: ReapplySubmitPayload{
		FormDefID: model.FormDefID,
		FormData:  build.Fields,
		ProcessData: ReapplyProcessData{
			ProcessCode: preview.ProcessCode,
			FormID:      preview.FormID,
			NodeDtos:    preview.RawNodes,
		},
	}}, ""
}

func processIssue(preview ReapplyPreviewSummary) string {
	if strings.TrimSpace(preview.ProcessCode) == "" || len(preview.RawNodes) == 0 || preview.ErrorCount != 0 {
		return "审批流程不完整或校验失败"
	}
	seen := make(map[string]bool)
	approval := false
	for _, node := range preview.RawNodes {
		id := strings.TrimSpace(reapplyString(node, "nodeId"))
		if id == "" || seen[id] {
			return "审批节点缺失或重复"
		}
		seen[id] = true
		switch reapplyNodeKind(node) {
		case "initiator":
			continue
		case "approval":
			approval = true
		case "cc":
		default:
			return "存在未知流程节点"
		}
		operators, _ := node["operatorList"].([]any)
		if len(operators) == 0 {
			return "审批或抄送只有候选人或尚未确定"
		}
		for _, operator := range operators {
			person, _ := operator.(map[string]any)
			if strings.TrimSpace(reapplyString(person, "userId")) == "" {
				return "流程操作人未核实"
			}
		}
		props, _ := node["properties"].(map[string]any)
		if props == nil || node["selectUsers"] != nil || !emptyList(props["allApprovers"]) || !emptyList(props["actionerRules"]) {
			return "审批或抄送选择规则未核实"
		}
	}
	if !approval {
		return "未核实审批节点"
	}
	return ""
}

func emptyList(value any) bool {
	items, ok := value.([]any)
	return ok && len(items) == 0
}

type MonthlyResult int

const (
	MonthlyUnconfirmed MonthlyResult = iota
	MonthlyAccepted
	MonthlyRejected
)
