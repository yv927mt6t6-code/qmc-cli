package auth

import (
	"context"
	"errors"
	"fmt"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"qmc-attendance/internal/geo"
	"qmc-attendance/internal/log"
	"strings"
	"time"
)

// ErrNotLoggedIn 表示一条可用凭据都没有，需要用户先登录。
// 调用方据此提示「未登录」，并告诉用户去跑 qmc login。
var ErrNotLoggedIn = errors.New("未登录")

// ErrWrongPassword 表示服务端判定「账号或密码不对」。
// 上层据此提醒用户：命令行里的密码多半被粘贴时串进了多余字符。
var ErrWrongPassword = errors.New("账号或密码错误")

// WarmupAheadHours 非工作日保活：token 距过期不足这么多小时就先换一枚。
const WarmupAheadHours = 12

// apiTimeout 考勤接口的默认超时；loginTimeout 登录链路的默认超时。
const (
	apiTimeout   = 15 * time.Second
	loginTimeout = 20 * time.Second
)

// CheckIdentity 对两个应用执行相同的本地身份检查。冲突时不自动换票。
func CheckIdentity(cfg *config.Config) error {
	if cfg.Token != "" {
		if _, _, err := checkToken(cfg.Token, cfg, api.OAuthClientID, 0); err != nil {
			return err
		}
	}
	if cfg.OAToken != "" {
		if _, _, err := checkOAToken(cfg.OAToken, cfg, 0); err != nil {
			return err
		}
	}
	return nil
}

// ExistingToken 用于只读入口，不触发续期、通讯录同步或配置写入。
func ExistingToken(cfg *config.Config, probe bool) (string, error) {
	if err := CheckIdentity(cfg); err != nil {
		return "", err
	}
	if ok, reason := TokenIsValid(cfg, cfg.Token, probe); !ok {
		return "", newNotLoggedInError(reason)
	}
	return cfg.Token, nil
}

func TokenIsValid(cfg *config.Config, token string, probe bool) (bool, string) {
	if token == "" {
		return false, "没有配置考勤 token"
	}
	snapshot := *cfg
	snapshot.Token = token
	if err := CheckIdentity(&snapshot); err != nil {
		return false, err.Error()
	}
	expiry, _ := JWTExpiry(token)
	now := time.Now().Unix()
	formatExpiry := func(seconds int64) string { return time.Unix(seconds, 0).Format("2006-01-02 15:04") }
	if expiry <= now {
		return false, fmt.Sprintf("token 已过期（%s）", formatExpiry(expiry))
	}
	if !probe {
		return true, fmt.Sprintf("token 未过期（%s 过期）", formatExpiry(expiry))
	}
	if err := probeToken(cfg, token); err != nil {
		return false, "接口探测失败"
	}
	return true, "token 有效（接口探测通过）"
}

// probeToken 实际打一次考勤接口，看这个 token 还认不认。
// 做成变量是为了让单元测试能换掉它：测试不该依赖网络。
var probeToken = func(cfg *config.Config, token string) error {
	client := api.NewAttendanceClient(cfg.Referer, token, apiTimeout)
	_, err := client.QueryClock(context.Background())
	return err
}

// HasToken 报告配置里有没有考勤 token。
func HasToken(cfg *config.Config) bool {
	return strings.TrimSpace(cfg.Token) != ""
}

// HasCredential 报告还有没有能拿去换 token 的登录凭据（账号密码）。
// 一条都没有时程序无法自行续期，只能请用户跑 qmc login。
func HasCredential(cfg *config.Config) bool {
	return strings.TrimSpace(cfg.Phone) != "" && strings.TrimSpace(cfg.Password) != ""
}

func exchangeForAttendanceToken(ctx context.Context, cfg *config.Config, code, state, ticket, phone, appID string) (string, error) {
	if phone == "" {
		return "", newSSOError("缺少手机号：请在 .env 里设置 QMC_PHONE", false)
	}
	client := api.NewAttendanceClient(cfg.Referer, "", loginTimeout)
	result, err := client.ExchangeCodeForToken(ctx, code, state, ticket, phone, appID)
	if err != nil {
		return "", err
	}
	success, _ := result["success"].(bool)
	if !success {
		return "", newSSOError("换取考勤 token 失败：接口未确认成功", false)
	}
	data, _ := result["data"].(map[string]any)
	token, _ := data["access_token"].(string)
	if token == "" {
		return "", newSSOError("换取考勤 token 的响应里没有 access_token", false)
	}
	return token, nil
}

// LoginForToken 用账号密码登录换考勤 token —— 唯一的登录路径。
// 缺账号或缺密码时按「未登录」处理，提示用户去跑 qmc login。
func LoginForToken(cfg *config.Config) (string, error) {
	return LoginForTokenContext(context.Background(), cfg)
}

func LoginForTokenContext(ctx context.Context, cfg *config.Config) (string, error) {
	_, token, _, err := loginAndSyncContacts(ctx, cfg, false)
	return token, err
}

// LoginForTokenAndTicket 用账号密码登录，换考勤 token 的同时把 CAS 票据也带回来。
// 票据要留给密信那套加密接口（组织 id 从那里取），只在内存里现取现用。
func LoginForTokenAndTicket(cfg *config.Config) (string, string, error) {
	return LoginForTokenAndTicketContext(context.Background(), cfg)
}

// LoginForTokenAndTicketContext 带上下文：网页登录用它拿同一登录链里的
// 考勤 token 与 CAS 票据，票据现取现用，留给密信接口（认本人要靠它）。
func LoginForTokenAndTicketContext(ctx context.Context, cfg *config.Config) (string, string, error) {
	ticket, token, _, err := loginAndSyncContacts(ctx, cfg, false)
	return ticket, token, err
}

// SyncContacts 重新登录一次换 CAS 票据，然后把联系人数据整表重建一遍。
// 票据只在登录时下发、.env 里没有，所以刷新必须走一遍登录链；
// 登录链本身就会顺手同步一次联系人，这里把那次的计数带出去，
// 不再重复拉一遍接口。同步失败时返回错误，调用方必须报错退出，
// 不能拿旧数据冒充新数据。
func SyncContacts(cfg *config.Config) (contacts.SyncResult, error) {
	return SyncContactsContext(context.Background(), cfg, false)
}

// SyncContactsContext 带上下文的一版刷新：CLI、MCP 与网页都走它。
// selfOverwrite 为真时，登录链识别出的本人 id 才允许覆盖 .env 里的不同旧值。
func SyncContactsContext(ctx context.Context, cfg *config.Config, selfOverwrite bool) (contacts.SyncResult, error) {
	_, token, result, err := loginAndSyncContacts(ctx, cfg, selfOverwrite)
	if token != "" {
		// 顺手把刚换到的考勤 token 写回 .env，免得刷新完还留着旧 token。
		// 写不进去不影响联系人数据，只记一行详细日志。
		if saveErr := cfg.SaveLogin(token, false); saveErr != nil {
			log.Verbose(fmt.Sprintf("保存考勤 token 失败：%v", saveErr))
		}
	}
	return result, err
}

func loginCredentials(ctx context.Context, cfg *config.Config) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	phone := strings.TrimSpace(cfg.Phone)
	password := strings.TrimSpace(cfg.Password)
	if phone == "" || password == "" {
		return "", "", newNotLoggedInError("没有可用的登录凭据（.env 里需要 QMC_PHONE 与 QMC_PASSWORD）")
	}
	return loginWithPassword(ctx, cfg, phone, password)
}

func LoginForContactDetails(ctx context.Context, cfg *config.Config) (string, error) {
	ticket, _, err := loginCredentials(ctx, cfg)
	return ticket, err
}

// loginAndSyncContacts 是「登录 + 顺手同步联系人」这条链的唯一实现：
// 登录换票据与考勤 token，用票据取组织信息，再用票据全量重建联系人。
// 联系人同步失败不影响登录，错误里带着「登录已成功」。同步也成功时用
// 同一张票据认本人，按 selfOverwrite 维护 QMC_OWN_CONTACT_ID。
func loginAndSyncContacts(ctx context.Context, cfg *config.Config, selfOverwrite bool) (string, string, contacts.SyncResult, error) {
	ticket, token, err := loginCredentials(ctx, cfg)
	if err != nil {
		return "", "", contacts.SyncResult{}, err
	}
	if ctx.Err() != nil {
		return "", "", contacts.SyncResult{}, ctx.Err()
	}
	if org, err := fetchOrg(ctx, cfg, ticket); err == nil {
		if org.OrgID != cfg.OrgID {
			cfg.OAToken, cfg.OwnContactID = "", ""
		}
		cfg.OrgID, cfg.OrgName = org.OrgID, org.OrgName
	} else {
		log.Verbose("取组织信息失败，继续使用当前账号资料")
	}
	// 联系人同步失败不影响登录，但必须在调用方看到明确的状态错误。
	if ctx.Err() != nil {
		return "", "", contacts.SyncResult{}, ctx.Err()
	}
	if _, expired, err := checkToken(token, cfg, api.OAuthClientID, time.Now().Unix()); err != nil || expired {
		return "", "", contacts.SyncResult{}, ErrOAIdentity
	}
	if CheckIdentity(cfg) != nil {
		cfg.OAToken, cfg.OwnContactID = "", ""
	}
	result, syncErr := contactsSync(ctx, cfg, ticket)
	if syncErr != nil && ctx.Err() != nil {
		return "", "", contacts.SyncResult{}, ctx.Err()
	}
	if syncErr != nil {
		return ticket, token, result, fmt.Errorf("%w（登录已成功）", syncErr)
	}
	// 登录成功且通讯录完整同步成功后才认本人：写回失败不推翻登录结果，
	// 识别失败保持沉默，宁可让用户手工配置，也不猜一个 id 覆盖配置。
	if _, selfErr := LoginSelfWriter(ctx, cfg, ticket, selfOverwrite); selfErr != nil && !errors.Is(selfErr, ErrSelfUnknown) {
		log.Verbose("本人识别失败")
	}
	return ticket, token, result, nil
}

// loginWithPassword 是个变量，测试里换成假的：登录链要联网，单元测试不许联网。
var loginWithPassword = func(ctx context.Context, cfg *config.Config, phone, password string) (string, string, error) {
	return loginByPassword(ctx, cfg, phone, password, cfg.AppID, cfg.ClientID)
}

// loginWithTicket 用 CAS 票据走 seal 登录链，再换考勤 token。
// 票据由密码登录现取现用，不落盘。
func loginWithTicket(ctx context.Context, cfg *config.Config, ticket, phone, clientID, appID string) (string, error) {
	login := newSealLogin(cfg, ticket)
	login.clientID = clientID
	login.appID = appID
	code, state, err := login.obtainOAuthCode(ctx)
	if err != nil {
		return "", err
	}
	return exchangeForAttendanceToken(ctx, cfg, code, state, ticket, phone, appID)
}

// loginByPassword 用账号密码登录，拿到票据后再换考勤 token。
func loginByPassword(ctx context.Context, cfg *config.Config, phone, password, appID, clientID string) (string, string, error) {
	data, err := passwordLogin(ctx, api.NewNoRedirectHTTPClient(loginTimeout), phone, password, appID)
	if err != nil {
		// 用 cause 把底下的原因带出去：上层要能认出「账号或密码不对」。
		return "", "", &ssoError{message: fmt.Sprintf("密码登录失败: %v", err), cause: err}
	}
	newTicket := geo.StringValue(data["ticket"])
	if newTicket == "" {
		return "", "", newSSOError("登录响应里没有 ticket", false)
	}
	token, err := loginWithTicket(ctx, cfg, newTicket, phone, clientID, appID)
	if err != nil {
		return "", "", err
	}
	return newTicket, token, nil
}

func ContactSyncFailed(token string, err error) bool {
	_, failed := errors.AsType[contacts.LoginError](err)
	return token != "" && failed
}

// EnsureToken 保证拿到可用的考勤 token：能用就用，不能就先续期。
func EnsureToken(cfg *config.Config, probe bool) (string, error) {
	if err := CheckIdentity(cfg); err != nil {
		return "", err
	}
	token := cfg.Token
	valid, reason := TokenIsValid(cfg, token, probe)
	log.Verbose(fmt.Sprintf("token 检查：%s", reason))
	if valid {
		return token, nil
	}
	return renewToken(cfg)
}

func renewToken(cfg *config.Config) (string, error) {
	log.Info("用账号密码重新登录换新的 token")
	newToken, err := LoginForToken(cfg)
	if ContactSyncFailed(newToken, err) {
		log.Info("登录成功，但联系人同步失败")
	} else if err != nil {
		return "", err
	}
	if err := cfg.SaveLogin(newToken, false); err != nil {
		return newToken, err
	}
	if expiry, ok := JWTExpiry(newToken); ok {
		log.Info(fmt.Sprintf("已获取新的考勤 token，有效期至 %s，已写入 .env", time.Unix(expiry, 0).Format("2006-01-02 15:04")))
	}
	return newToken, nil
}

// WarmupToken 非工作日保活：token 临近过期时先换一枚新的。
func WarmupToken(cfg *config.Config, aheadHours float64) (string, string) {
	if err := CheckIdentity(cfg); err != nil {
		return "", err.Error()
	}
	token := cfg.Token
	expiry, ok := JWTExpiry(token)
	if ok && float64(expiry)-float64(time.Now().Unix()) > aheadHours*3600 {
		return token, ""
	}
	log.Info("🔧 非工作日保活：token 临近过期，先换一枚新的")
	newToken, err := renewToken(cfg)
	if err != nil {
		return token, fmt.Sprintf("保活失败：%v", err)
	}
	finalExpiry, _ := JWTExpiry(newToken)
	if finalExpiry != 0 && finalExpiry <= time.Now().Unix() {
		log.Info(fmt.Sprintf("🚨 保活失败：换到的 token 仍然是过期的（exp=%s），说明服务端仍在复用同一枚缓存 token，没有重新签发！下一个工作日签到会拿不到可用凭据，需要人工介入。", time.Unix(finalExpiry, 0).Format("2006-01-02 15:04")))
		return newToken, "🚨 保活后 token 仍是过期的，服务端没有重新签发"
	}
	expiryText := ""
	if finalExpiry != 0 {
		expiryText = time.Unix(finalExpiry, 0).Format("2006-01-02 15:04")
	}
	if newToken != "" && newToken != token {
		return newToken, fmt.Sprintf("保活完成，新 token 有效期至 %s", expiryText)
	}
	return newToken, fmt.Sprintf("保活：服务端返回同一枚缓存 token（有效期至 %s，还没到期）", expiryText)
}
