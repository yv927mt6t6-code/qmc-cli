package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"qmc-attendance/internal/flow"
	"qmc-attendance/internal/workday"
	"strings"
	"time"
)

// instructions 是给模型看的服务说明，随 initialize / server/discover 返回。
const instructions = `量子密信命令行工具的工具集。
签到走账号密码登录，凭据存在 .env（权限 600）里，token 过期时程序自己续期。
qmc_att_checkin 会真的提交考勤记录，执行前最好先问用户一句；
只想看会打在哪就把 dry_run 设成 true。
工具结果里不会回显密码与 token。`

// toolDefinition 是一个工具的声明。
type toolDefinition struct {
	Name        string
	Description string
	Properties  map[string]any
	Required    []string
	ReadOnly    bool
}

// contactsToolName 是通讯录工具名；只读模式靠它定位要摘掉 refresh 的那一条。
const contactsToolName = "qmc_contacts"

// readOnlyToolNames 是 --read-only 模式注册的工具，顺序就是 tools/list 的顺序。
var readOnlyToolNames = []string{"qmc_att_status", "qmc_att_list", "qmc_att_history", "qmc_contacts"}

// readOnlyDefinitions 按名字挑出只读工具，并摘掉会写本地状态的 refresh。
// 按名字挑而不是按下标，工具清单增删时不会挑错人。
func readOnlyDefinitions(definitions []toolDefinition) []toolDefinition {
	byName := make(map[string]toolDefinition, len(definitions))
	for _, item := range definitions {
		byName[item.Name] = item
	}
	selected := make([]toolDefinition, 0, len(readOnlyToolNames))
	for _, name := range readOnlyToolNames {
		item, ok := byName[name]
		if !ok {
			continue
		}
		if name == contactsToolName {
			delete(item.Properties, "refresh")
		}
		selected = append(selected, item)
	}
	return selected
}

// toolDefinitions 列出工具；只读模式只返回不会写本地状态的工具。
func toolDefinitions(readOnly bool) []map[string]any {
	definitions := []toolDefinition{
		{
			Name:        "qmc_login",
			Description: "用手机号和密码登录，拿到考勤 token 并写进 .env。密码会出现在对话记录里，介意的话让用户自己在终端跑 qmc login --pass-stdin。",
			Properties: map[string]any{
				"phone": map[string]any{
					"type":        "string",
					"description": "登录用的手机号，省略时用 .env 里的 QMC_PHONE",
				},
				"password": map[string]any{
					"type":        "string",
					"description": "登录密码，省略时用 .env 里的 QMC_PASSWORD",
				},
			},
			ReadOnly: false,
		},
		{
			Name:        "qmc_att_status",
			Description: "看今天的签到记录、当前该打哪个场次，以及凭据是否可用。只读，不会签到。",
			Properties:  map[string]any{},
			ReadOnly:    true,
		},
		{
			Name:        "qmc_att_checkin",
			Description: "在考勤点签到。会真的提交考勤记录，除非把 dry_run 设成 true。",
			Properties: map[string]any{
				"place": map[string]any{
					"type":        "string",
					"description": "考勤点名称，省略时用 .env 里的 QMC_PLACE_NAME；名字可以只写一部分",
				},
				"dry_run": map[string]any{
					"type":        "boolean",
					"description": "只演练不提交，默认 false",
				},
			},
			ReadOnly: false,
		},
		{
			Name:        "qmc_att_list",
			Description: "列出可签到的考勤点，含名称、中心经纬度与允许半径。只读。",
			Properties:  map[string]any{},
			ReadOnly:    true,
		},
		{
			Name:        "qmc_att_history",
			Description: "按日查最近考勤历史，返回日期、实际上下班时间、考勤状态和工作时长。只读，不发提交或补卡请求。",
			Properties: map[string]any{
				"days": map[string]any{
					"type":        "integer",
					"description": "回看天数，含今天；默认 7，只接受 1-31",
				},
			},
			ReadOnly: true,
		},
		{
			Name:        "qmc_configs",
			Description: "不带参数时查看 .env 里的配置项与当前值（密码、token 这类敏感项会打码）；同时给出 key 与 value 时改为修改 .env 里的一个配置项，只认清单里的名字，值会先按类型校验；空字符串不会删键，只有 key 加 clear=true 才显式清除。",
			Properties: map[string]any{
				"key": map[string]any{
					"type":        "string",
					"description": "配置项名字，例如 QMC_PLACE_NAME。省略时只看配置项，不修改",
				},
				"value": map[string]any{
					"type":        "string",
					"description": "要写入的值。与 key 一起给出才会修改配置项",
				},
				"clear": map[string]any{
					"type":        "boolean",
					"description": "显式删除 key；与 value 互斥，默认 false",
				},
			},
			ReadOnly: false,
		},
		{
			Name:        "qmc_contacts",
			Description: "查询本地联系人。不带参数给部门树；给 department 看某个部门的人；给 search 按姓名、手机号或用户 id 搜人；给 lookup_phone 按完整手机号精确反查联系人（与 search、department 互斥，结果里的 found 说明有没有命中）。手机号默认打码，show_phone 为 true 才给完整的。",
			Properties: map[string]any{
				"department": map[string]any{
					"type":        "string",
					"description": "部门名或部门 id，给了解决这个部门的人；模糊匹配到多个部门时只返回候选列表",
				},
				"search": map[string]any{
					"type":        "string",
					"description": "按姓名、手机号或用户 id 搜人的关键字",
				},
				"lookup_phone": map[string]any{
					"type":        "string",
					"description": "精确匹配完整手机号，与 search、department 互斥；命中与否都会给 found 标记",
				},
				"recursive": map[string]any{
					"type":        "boolean",
					"description": "配合 department：把子部门的人也算进来，默认 false",
				},
				"refresh": map[string]any{
					"type":        "boolean",
					"description": "先重新登录并整表重建联系人数据，再查询；会真的发请求，默认 false",
				},
				"show_phone": map[string]any{
					"type":        "boolean",
					"description": "返回完整手机号；默认打码成 138****0000",
				},
			},
			ReadOnly: readOnly,
		},
	}
	if readOnly {
		definitions = readOnlyDefinitions(definitions)
	} else {
		for index := range definitions {
			if definitions[index].Name == contactsToolName {
				definitions[index].Description += "refresh 为真时重新登录并刷新；配置本人联系人 id 时，show_phone 为真会按需查询并保存缺失号码。"
			}
		}
	}
	result := make([]map[string]any, 0, len(definitions))
	for _, item := range definitions {
		schema := map[string]any{
			"type":       "object",
			"properties": item.Properties,
		}
		if len(item.Required) > 0 {
			schema["required"] = item.Required
		}
		result = append(result, map[string]any{
			"name":        item.Name,
			"description": item.Description,
			"inputSchema": schema,
			"annotations": map[string]any{"readOnlyHint": item.ReadOnly},
		})
	}
	return result
}

// retiredTools 记着已经改过名的旧工具名：
// 老客户端还按旧名调用时，告诉他该换哪个名字。
// 每条都指向**最新**的名字：历史改名一环扣一环，
// 别让用户从 qmc_status 跳到另一个已经作废的名字。
var retiredTools = map[string]string{
	"qmc_locations":      "qmc_att_list",
	"qmc_status":         "qmc_att_status",
	"qmc_checkin_status": "qmc_att_status",
	"qmc_checkin":        "qmc_att_checkin",
	"qmc_checkin_list":   "qmc_att_list",
	"qmc_configs_get":    "qmc_configs",
	"qmc_configs_set":    "qmc_configs",
}

// callTool 执行一个工具，返回给模型的文本，以及是不是错误。
func (s *Server) callTool(name string, arguments map[string]any) (string, bool) {
	s.mu.Lock()
	if err := s.cfg.Refresh(); err != nil {
		s.mu.Unlock()
		return "重新读取配置失败，请检查配置文件", true
	}
	s.mu.Unlock()
	if s.readOnly {
		if name == "qmc_contacts" {
			refresh, _ := arguments["refresh"].(bool)
			if refresh {
				return "只读模式不支持刷新联系人（refresh），请不带 refresh 重试。", true
			}
			return s.toolContacts(arguments)
		}
		switch name {
		case "qmc_login", "qmc_att_checkin", "qmc_configs":
			return fmt.Sprintf("只读模式下不支持工具 %s，服务以 --read-only 启动。", name), true
		case "qmc_att_status", "qmc_att_list", "qmc_att_history":
		default:
			if fresh, ok := retiredTools[name]; ok {
				return fmt.Sprintf("没有这个工具：%s，已改名为 %s，请改用 %s。", name, fresh, fresh), true
			}
			return fmt.Sprintf("没有这个工具：%s", name), true
		}
	}
	switch name {
	case "qmc_login":
		return s.toolLogin(arguments)
	case "qmc_att_status":
		return s.toolStatus()
	case "qmc_att_checkin":
		for key, value := range arguments {
			switch key {
			case "dry_run":
				if _, ok := value.(bool); !ok {
					return "dry_run 必须为布尔值", true
				}
			case "place":
				if _, ok := value.(string); !ok {
					return "place 必须为字符串", true
				}
			default:
				return "签到参数仅支持 place 与 dry_run", true
			}
		}
		return s.toolCheckin(arguments)
	case "qmc_att_list":
		return s.toolList()
	case "qmc_att_history":
		return s.toolHistory(arguments)
	case "qmc_configs":
		return s.toolConfigs(arguments)
	case "qmc_contacts":
		return s.toolContacts(arguments)
	default:
		if fresh, ok := retiredTools[name]; ok {
			return fmt.Sprintf("没有这个工具：%s，已改名为 %s，请改用 %s。", name, fresh, fresh), true
		}
		return fmt.Sprintf("没有这个工具：%s", name), true
	}
}

// toolLogin 用账号密码登录，把凭据写进 .env。
// 结果里不回显密码与 token。
func (s *Server) toolLogin(arguments map[string]any) (string, bool) {
	phone := strings.TrimSpace(argString(arguments, "phone"))
	if phone == "" {
		phone = s.cfg.Phone
	}
	password := argString(arguments, "password")
	if password == "" && phone == s.cfg.Phone {
		password = s.cfg.Password
	}
	if phone == "" || password == "" {
		return "还缺登录凭据：请给出手机号与密码，或让用户在 .env 里填好 QMC_PHONE 与 QMC_PASSWORD。", true
	}
	candidate := s.cfg.ForLogin(phone, password)
	token, err := s.loginForToken(&candidate)
	if token == "" || (err != nil && !auth.ContactSyncFailed(token, err)) {
		message := "登录失败，请检查账号、密码和服务状态"
		if errors.Is(err, auth.ErrWrongPassword) {
			message = "登录失败，请核对密码"
		}
		return message, true
	}
	if saveErr := candidate.SaveLogin(token, true); saveErr != nil {
		return "已登录，但保存凭据失败", true
	}
	*s.cfg = candidate
	if err != nil {
		return "已登录，但联系人同步失败。凭据与考勤 token 已保存。", false
	}
	return "已登录，账号密码与考勤 token 已保存。", false
}

// todayState 取可用 token 并查回今日状态。考勤工具共用。
// 失败时返回的错误已经带好措辞，调用方直接回给模型。
func (s *Server) todayState() (string, map[string]any, error) {
	token := s.cfg.Token
	if s.readOnly {
		if _, err := auth.ExistingToken(s.cfg, false); err != nil {
			return "", nil, errors.New("只读模式需要现有考勤 token，请先运行 qmc login")
		}
		return tokenState(token, s.stateFor)
	}
	token, err := auth.EnsureToken(s.cfg, true)
	if err != nil {
		return "", nil, fmt.Errorf("拿不到可用的考勤 token: %v", err)
	}
	return tokenState(token, s.stateFor)
}

func tokenState(token string, query func(string) (map[string]any, error)) (string, map[string]any, error) {
	state, err := query(token)
	if err != nil {
		return "", nil, fmt.Errorf("查今日状态失败: %v", err)
	}
	return token, state, nil
}

// toolStatus 报告今日记录、当前场次与凭据状态。
func (s *Server) toolStatus() (string, bool) {
	_, state, err := s.todayState()
	if err != nil {
		return err.Error(), true
	}
	enriched := flow.EnrichStatus(s.cfg, state, flow.LocalOwnDepartment(s.cfg))
	profile := enriched.Profile
	lines := []string{fmt.Sprintf("用户：%s（单位：%s，部门：%s<%s>）",
		profile.DisplayName(), api.OrDash(profile.Company),
		api.OrDash(profile.Depart), api.OrDash(profile.DepartID))}
	if dayType := workday.DayType(s.cfg); dayType != "" {
		lines = append(lines, fmt.Sprintf("今天：%s", dayType))
	}
	records := api.ParseCheckinRecords(state)
	if len(records) == 0 {
		lines = append(lines, "今天还没有签到记录")
	}
	for _, record := range records {
		status := "未签到"
		if record.Clocked {
			status = record.State
		}
		line := fmt.Sprintf("  %s %s %s", record.Shift, api.OrDash(record.ClockTime), status)
		if record.Address != "" {
			line += " · " + record.Address
		}
		lines = append(lines, line)
	}
	lines = append(lines, enriched.Summary.Text)
	if slot, reason, shouldRun := flow.DecideSlot(s.cfg, state, time.Now()); shouldRun {
		lines = append(lines, fmt.Sprintf("当前该打：%s（%s）", slotName(slot), reason))
	} else {
		lines = append(lines, fmt.Sprintf("现在不该签到：%s", reason))
	}
	return strings.Join(lines, "\n"), false
}

// toolCheckin 打一次卡。
func (s *Server) toolCheckin(arguments map[string]any) (string, bool) {
	release, err := flow.BeginCheckin(s.cfg, argBool(arguments, "dry_run"))
	if err != nil {
		return err.Error(), true
	}
	defer release()
	token, state, err := s.todayState()
	if err != nil {
		return err.Error(), true
	}
	result, err := flow.Checkin(context.Background(), s.cfg, token, state, flow.CheckinOptions{
		PlaceName: strings.TrimSpace(argString(arguments, "place")),
		DryRun:    argBool(arguments, "dry_run"),
	})
	if err != nil {
		return fmt.Sprintf("签到失败: %v", err), true
	}
	lines := []string{}
	if result.DryRun {
		lines = append(lines, fmt.Sprintf("演练：%s 将会在 %s 签到（未提交）。", result.UserName, result.PlaceName))
	} else if !result.HasRecord {
		lines = append(lines, "签到已受理，待复核。请先查询今日记录，勿重复提交")
	} else {
		lines = append(lines, fmt.Sprintf("%s 在 %s 签到成功。", result.UserName, result.PlaceName))
	}
	lines = append(lines, fmt.Sprintf("  %s", result.Detail))
	lines = append(lines, fmt.Sprintf("  提交坐标：%.6f, %.6f（偏移 %.1fm）", result.Lng, result.Lat, result.OffsetM))
	if result.HasRecord {
		lines = append(lines, fmt.Sprintf("  签到时间：%s", result.Record.ClockTime))
		lines = append(lines, fmt.Sprintf("  状态：%s", result.Record.State))
		if result.Record.Address != "" {
			lines = append(lines, fmt.Sprintf("  签到地点：%s", result.Record.Address))
		}
	}
	return strings.Join(lines, "\n"), false
}

// toolList 列出考勤点。
func (s *Server) toolList() (string, bool) {
	_, state, err := s.todayState()
	if err != nil {
		return err.Error(), true
	}
	parsed := api.ParseAttendanceState(state)
	if len(parsed.Locations) == 0 {
		return "接口没有返回考勤点列表", true
	}
	lines := []string{fmt.Sprintf("用户 %s 可签到的考勤点（共 %d 个）：", parsed.Profile.DisplayName(), len(parsed.Locations))}
	for index, item := range parsed.Locations {
		line := fmt.Sprintf("%d. %s（%.6f, %.6f，允许半径 %dm）", index+1, item.Name, item.Lng, item.Lat, item.Range)
		if item.Name == s.cfg.PlaceName {
			line += " ← 当前默认"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), false
}

// toolConfigsList 列出配置项与当前值，敏感项打码。
func (s *Server) toolConfigsList() (string, bool) {
	lines := []string{fmt.Sprintf("配置文件：%s", s.cfg.EnvFile)}
	group := ""
	for _, spec := range config.AllowedKeys {
		if spec.Group != group {
			group = spec.Group
			lines = append(lines, "", group+"：")
		}
		value, _ := s.cfg.FileValue(spec.Key)
		line := fmt.Sprintf("  %s = %s", spec.Key, spec.Mask(value))
		if defaultText := spec.DefaultText(); defaultText != "" && value == "" {
			line += fmt.Sprintf("（默认 %s）", defaultText)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), false
}

// toolConfigs 处理配置项：不给 key 与 value 时列出配置项，
// 给了 key 与 value 时改一项。两样只给一样会报错。
func (s *Server) toolConfigs(arguments map[string]any) (string, bool) {
	key, hasKey := stringArg(arguments, "key")
	value, hasValue := stringArg(arguments, "value")
	clear := argBool(arguments, "clear")
	if clear && hasValue {
		return "clear 与 value 不能一起给：clear 是显式清除，value 是修改。", true
	}
	if !hasKey && !hasValue {
		if clear {
			return "clear 必须配合 key 使用。", true
		}
		return s.toolConfigsList()
	}
	if clear {
		if !hasKey {
			return "clear 必须配合 key 使用。", true
		}
	} else if hasKey != hasValue || value == "" {
		return "key 与 value 要么都给，要么都不给；value 不能为空，空值不会隐式删键。", true
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "key 不能为空。要改哪一项就写它的名字，例如 QMC_PLACE_NAME。", true
	}
	spec, ok := config.FindKey(key)
	if !ok {
		return fmt.Sprintf("未知的配置项：%s。可用的配置项见 qmc_configs（不带参数时列出）。", key), true
	}
	if clear {
		value = ""
	} else if err := spec.ValidateValue(value); err != nil {
		return fmt.Sprintf("%s 的值不合法：%v", spec.Key, err), true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if spec.Key == "QMC_PHONE" {
		return "QMC_PHONE 会切换账号身份，请用 qmc_login 并让用户确认，而不是直接改配置。", true
	}
	var saveErr error
	if clear {
		saveErr = s.cfg.RemoveKey(spec.Key)
	} else {
		saveErr = config.SaveValue(s.cfg, spec.Key, value)
	}
	if saveErr != nil {
		return fmt.Sprintf("写入 .env 失败: %v", saveErr), true
	}
	if clear {
		return fmt.Sprintf("已清除 %s，已写进 %s。", spec.Key, s.cfg.EnvFile), false
	}
	return fmt.Sprintf("已更新 %s，已写进 %s。", spec.Key, s.cfg.EnvFile), false
}

// argString 取一个字符串参数。
func argString(arguments map[string]any, key string) string {
	value, _ := stringArg(arguments, key)
	return value
}

// stringArg 取一个字符串参数，顺带报告这个参数有没有给。
// 值不是字符串（比如 null）当作没给。
func stringArg(arguments map[string]any, key string) (string, bool) {
	if arguments == nil {
		return "", false
	}
	value, ok := arguments[key].(string)
	return value, ok
}

// argBool 取一个布尔参数。
func argBool(arguments map[string]any, key string) bool {
	if arguments == nil {
		return false
	}
	value, _ := arguments[key].(bool)
	return value
}

// slotName 把场次代码翻成中文名。
func slotName(slot int) string {
	if slot == api.ShiftOffDuty {
		return "下班卡"
	}
	return "上班卡"
}

// contactSync 是 qmc_contacts 的 refresh 用到的同步函数。
// 是变量：测试里换成假的，单元测试不许联网。
var contactSync = func(cfg *config.Config) (contacts.SyncResult, error) {
	return auth.SyncContactsContext(context.Background(), cfg, false)
}

// toolContacts 查联系人数据：树、部门的人、关键字搜人。
// 结果统一是 JSON，手机号默认打码。
func (s *Server) toolContacts(arguments map[string]any) (string, bool) {
	department, _ := stringArg(arguments, "department")
	search, _ := stringArg(arguments, "search")
	lookupPhone, _ := stringArg(arguments, "lookup_phone")
	sync, prepare := contactSync, s.prepareDetails
	if s.readOnly {
		sync, prepare = nil, nil
	}
	result, err := contacts.QueryMCP(s.cfg, contacts.QueryParams{
		PrepareDetails: prepare,
		Department:     strings.TrimSpace(department),
		Search:         strings.TrimSpace(search),
		LookupPhone:    strings.TrimSpace(lookupPhone),
		Recursive:      argBool(arguments, "recursive"),
		Refresh:        argBool(arguments, "refresh"),
		ShowPhone:      argBool(arguments, "show_phone"),
	}, sync)
	if err != nil {
		// 查询本身没失败（比如匹配到多个部门）时也把结果带上：
		// 错误文本说明下一步，模型还能拿到候选列表。
		if result != nil {
			encoded, encodeErr := json.Marshal(result)
			if encodeErr != nil {
				return fmt.Sprintf("整理联系人结果失败: %v；%v", encodeErr, err), true
			}
			return fmt.Sprintf("%v\n%s", err, string(encoded)), true
		}
		return err.Error(), true
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return fmt.Sprintf("整理联系人结果失败: %v", err), true
	}
	return string(encoded), false
}
