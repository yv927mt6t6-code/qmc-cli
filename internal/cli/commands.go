package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"qmc-attendance/internal/flow"
	"strings"
)

// loginForToken 是个变量，测试里可以换成假的登录，省得真去撞接口。
var loginForToken = auth.LoginForTokenAndTicket

// RunLogin 用账号密码登录，并打印账号资料。
// 密码的来源按优先级来：--pass → --pass-stdin → 终端里手输 → .env 里的 QMC_PASSWORD。
func RunLogin(cfg *config.Config, options Options) int {
	user, accountGiven := resolveAccount(cfg, options)

	password, source := resolvePassword(cfg, options, accountGiven)
	if user == "" || password == "" {
		if source == passwordFromPrompt && password == "" {
			fmt.Println("未登录：密码是空的。")
			fmt.Println("重新跑一次 qmc login --user <你的手机号>，在提示里输入密码。")
			return 1
		}
		fmt.Println("未登录：还缺登录凭据。")
		fmt.Println("请用 --user/--pass 指定，或在 .env 里填好 QMC_PHONE 与 QMC_PASSWORD。")
		fmt.Println("在终端里直接跑 qmc login，程序会提示输入密码（不回显），密码也不进 shell 历史。")
		return 1
	}
	if source == passwordFromArgument {
		warnSuspiciousPassword(password)
	}

	// 用刚填好的账号密码走登录链，换考勤 token。
	cfg.Phone = user
	cfg.Password = password
	_, token, err := loginForToken(cfg)
	if err != nil {
		// 联系人同步失败时登录本身已经成功：登录链把这类错误包成
		// contacts.LoginError 带回来。不能因为联系人没同步上就当没登录，
		// 凭据与 token 照常落盘，同步失败单独报一句。
		var syncErr contacts.LoginError
		if token != "" && errors.As(err, &syncErr) {
			if saveErr := persistLogin(cfg, user, password, token); saveErr != nil {
				fmt.Printf("保存登录凭据失败: %v\n", saveErr)
				return 1
			}
			profile, _ := fetchProfile(cfg, token)
			fillProfileFromConfig(cfg, &profile, user)
			fmt.Printf("用户 %s 已登录。\n", user)
			fmt.Printf("%v\n", syncErr)
			printProfile(profile)
			return 0
		}
		fmt.Printf("%v\n", err)
		printLoginHint(err)
		return 1
	}

	// 登录成功才写 .env：失败时别把错的密码留在文件里，
	// 不然定时任务会一直拿这个错密码去续期。
	if err := persistLogin(cfg, user, password, token); err != nil {
		fmt.Printf("保存登录凭据失败: %v\n", err)
		return 1
	}

	profile, _ := fetchProfile(cfg, token)
	fillProfileFromConfig(cfg, &profile, user)
	fmt.Printf("用户 %s 已登录。\n", user)
	fmt.Println("联系人已全量同步到 contacts.data。")
	printProfile(profile)
	return 0
}

// persistLogin 把登录成功的凭据与考勤 token 写进 .env。
// 登录失败时不走这里：错的密码留在文件里的话，定时任务会一直拿它去续期。
func persistLogin(cfg *config.Config, user, password, token string) error {
	if err := config.UpdateFile(cfg, map[string]string{
		"QMC_PHONE":    user,
		"QMC_PASSWORD": password,
	}); err != nil {
		return err
	}
	return config.SaveValue(cfg, "QMC_ATTENDANCE_TOKEN", token)
}

// fillProfileFromConfig 用 .env 里的组织信息补齐账号资料：
// 组织信息以 .env 里存的为准 —— 那是登录时从密信接口取回来的「当前组织」，
// 考勤接口 get/user 的 companyId 只是顺带给的同一个值，通常不带组织名。
func fillProfileFromConfig(cfg *config.Config, profile *api.UserProfile, user string) {
	if cfg.OrgID != "" {
		profile.OrgID = cfg.OrgID
	}
	if profile.Company == "" {
		profile.Company = cfg.OrgName
	}
	if profile.Name == "" {
		profile.Phone = user
	}
	if profile.Phone == "" {
		profile.Phone = user
	}
}

// resolveAccount 按优先级找账号：--user/--phone → .env 里的 QMC_PHONE → 提示输入。
// named 表示账号是不是用户明确点名给的（命令行或当场输入）：
// 这时要重新敲密码，别拿 .env 里存的那份 —— 可能是另一个账号的，
// 也可能早就过期了。
func resolveAccount(cfg *config.Config, options Options) (string, bool) {
	if user := firstNonEmpty(options.User, options.Phone); user != "" {
		return user, true
	}
	// 没点名就先看 .env 里存的账号。
	if user := strings.TrimSpace(cfg.Phone); user != "" {
		return user, false
	}
	// .env 里也没有才问人。
	if value, ok := promptLine("手机号："); ok {
		if user := strings.TrimSpace(value); user != "" {
			return user, true
		}
	}
	return "", false
}

// passwordSource 标出密码是从哪来的，好给用户对得上的提示。
type passwordSource int

const (
	passwordFromArgument passwordSource = iota
	passwordFromStdin
	passwordFromPrompt
	passwordFromEnv
)

// resolvePassword 按优先级找密码：--pass → --pass-stdin → 终端里手输 → .env。
// accountGiven 表示用户点名了账号：这时他是在重新登录，
// 密码就让他自己敲，别拿 .env 里存的那份（可能早就过期或写错了）。
func resolvePassword(cfg *config.Config, options Options, accountGiven bool) (string, passwordSource) {
	if options.Pass != "" {
		return options.Pass, passwordFromArgument
	}
	if options.PassStdin {
		return readPasswordFromStdin(), passwordFromStdin
	}
	if accountGiven || strings.TrimSpace(cfg.Password) == "" {
		if value, ok := promptPassword("密码（输入不回显）："); ok {
			return value, passwordFromPrompt
		}
	}
	return cfg.Password, passwordFromEnv
}

// warnSuspiciousPassword 在密码里有空格时提醒一句：
// 命令行里最容易出的岔子，就是粘贴时把别的命令混进了密码。
func warnSuspiciousPassword(password string) {
	if !strings.ContainsAny(password, " \t") {
		return
	}
	fmt.Println("注意：--pass 的值里有空格。")
	fmt.Println("      命令行粘贴时最容易混进多余字符，密码多半不是这样。")
	fmt.Println("      更稳的写法：qmc login --user <手机号>（会提示输入密码，不回显）")
}

// printLoginHint 在「账号或密码不对」时补一句排查方向。
func printLoginHint(err error) {
	if !errors.Is(err, auth.ErrWrongPassword) {
		return
	}
	fmt.Println("密码不对的话，多半是命令行里的密码被粘贴时串进了多余字符。")
	fmt.Println("换个写法：qmc login --user <手机号>，程序会提示输入密码（不回显），也不进 shell 历史。")
	fmt.Println("别连续重试，服务端提示的剩余次数用完可能会锁账号。")
}

// printProfile 打印账号资料。
func printProfile(profile api.UserProfile) {
	fmt.Printf("姓名： %s\n", api.OrUnknown(profile.Name))
	fmt.Printf("部门： %s\n", api.OrUnknown(firstNonEmpty(profile.Depart, profile.Group)))
	if profile.Company != "" {
		fmt.Printf("单位： %s\n", profile.Company)
	}
	if profile.OrgID != "" {
		fmt.Printf("组织 id： %s\n", profile.OrgID)
	}
}

// RunCheckin 在指定考勤点签到。
func RunCheckin(cfg *config.Config, options Options) int {
	token, state, err := fetchState(cfg, options)
	if err != nil {
		printFetchFailure(cfg, err)
		return 1
	}
	result, err := flow.Checkin(cfg, token, state, flow.CheckinOptions{PlaceName: options.At, DryRun: options.DryRun})
	if err != nil {
		printCheckinFailure(err)
		return 1
	}
	if result.DryRun {
		fmt.Printf("用户 %s 将在 %s 签到（--dry-run，未提交）。\n", result.UserName, result.PlaceName)
		fmt.Printf("  提交坐标：%.6f, %.6f（偏移 %.1fm）\n", result.Lng, result.Lat, result.OffsetM)
		return 0
	}
	fmt.Printf("用户 %s 在%s签到成功。\n", result.UserName, result.PlaceName)
	printCheckinDetail(result.Record, result.Lng, result.Lat, result.OffsetM)
	return 0
}

// printCheckinFailure 把签到失败的原因分成三类说清楚。
func printCheckinFailure(err error) {
	switch {
	case errors.Is(err, flow.ErrNoLocations):
		fmt.Println("接口没有返回考勤点列表，无法签到")
	case errors.Is(err, flow.ErrNoPlace):
		fmt.Println("找不到考勤点：用 --at 指定，或在 .env 里设置 QMC_PLACE_NAME；`qmc list` 能看列表")
	case errors.Is(err, flow.ErrNoSlot):
		fmt.Printf("现在不该签到：%v\n", err)
	default:
		fmt.Printf("%v\n", err)
	}
}

// printCheckinDetail 打印签到详情。
func printCheckinDetail(record api.CheckinRecord, lng, lat, offset float64) {
	if record.ClockTime == "" {
		fmt.Println("  （没有签到记录）")
		return
	}
	fmt.Printf("  签到时间：%s\n", record.ClockTime)
	if record.NormalTime != "" {
		fmt.Printf("  场次：%s（正常时间 %s）\n", record.Shift, record.NormalTime)
	}
	fmt.Printf("  状态：%s\n", record.State)
	if record.Offset != "" && record.Offset != "与正常时间一致" {
		fmt.Printf("  偏差：%s\n", record.Offset)
	}
	if record.OutWork {
		fmt.Println("  外勤：是")
	}
	if record.Way != "" {
		fmt.Printf("  签到方式：%s\n", record.Way)
	}
	if record.Address != "" {
		fmt.Printf("  签到地点：%s\n", record.Address)
	}
	fmt.Printf("  提交坐标：%.6f, %.6f（偏移 %.1fm）\n", lng, lat, offset)
	if record.RecordID != "" {
		fmt.Printf("  记录 ID：%s\n", record.RecordID)
	}
}

// fetchState 拿到今天的签到状态（含 userInfo）。
func fetchState(cfg *config.Config, options Options) (string, map[string]any, error) {
	token, err := auth.EnsureToken(cfg, !options.NoProbe)
	if err != nil {
		return "", nil, err
	}
	state, err := flow.QueryState(clientFor(cfg, token))
	if err != nil {
		return "", nil, err
	}
	return token, state, nil
}

// fetchProfile 取账号资料。是个变量，测试里可以换成假的，省得真去撞接口。
var fetchProfile = func(cfg *config.Config, token string) (api.UserProfile, error) {
	result, err := clientFor(cfg, token).GetUser()
	if err != nil {
		return api.UserProfile{}, err
	}
	state, _ := result["result"].(map[string]any)
	if state == nil {
		state = map[string]any{}
	}
	return api.ParseProfile(api.UserInfoOf(state)), nil
}

// clientFor 按配置造一个考勤接口客户端。
func clientFor(cfg *config.Config, token string) *api.AttendanceClient {
	return api.NewAttendanceClient(cfg.Referer, token, flow.APITimeout)
}

// readPasswordFromStdin 从标准输入读一行密码。
func readPasswordFromStdin() string {
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		return ""
	}
	return strings.TrimRight(line, "\r\n")
}

// firstNonEmpty 返回第一个非空字符串。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
