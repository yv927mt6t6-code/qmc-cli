package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"strings"
	"time"
)

var ErrOAIdentity = errors.New("OA 凭据不适用于当前应用或账号，请检查 QMC_OA_TOKEN")

// oaLoginWithPassword 是个变量，测试里换成假的：登录链要联网，单元测试不许联网。
var oaLoginWithPassword = loginByPasswordForOA

// EnsureOAToken 保证拿到可用的 OA token。
//
// OA 与考勤是两个子应用，两套凭据，这里刻意跟考勤分开：
//   - 凭据来源是 QMC_OA_TOKEN（用户自己放进 .env 的）或用账号密码现场换的；
//   - 换到的 token 只在内存里现取现用，**不写回 .env**；
//   - 不碰考勤 token，不改考勤登录态，也不触发通讯录同步。
func EnsureOAToken(ctx context.Context, cfg *config.Config) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if strings.TrimSpace(cfg.OAToken) != "" {
		token, expired, err := checkOAToken(cfg.OAToken, cfg, time.Now().Unix())
		if err != nil {
			return "", err
		}
		if !expired {
			return token, nil
		}
	}
	phone := strings.TrimSpace(cfg.Phone)
	password := strings.TrimSpace(cfg.Password)
	if phone == "" || password == "" {
		return "", newNotLoggedInError("没有可用的登录凭据（.env 里需要 QMC_PHONE 与 QMC_PASSWORD）")
	}
	fresh, err := oaLoginWithPassword(ctx, cfg, phone, password)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return "", ctx.Err()
		case errors.Is(err, ErrWrongPassword):
			return "", ErrWrongPassword
		}
		if failure, ok := errors.AsType[*api.OAError](err); ok {
			return "", failure
		}
		return "", newSSOError("OA 身份验证失败", false)
	}
	token, expired, err := checkOAToken(fresh, cfg, time.Now().Unix())
	if err != nil || expired {
		return "", ErrOAIdentity
	}
	return token, nil
}

func checkOAToken(raw string, cfg *config.Config, now int64) (string, bool, error) {
	token := strings.TrimSpace(raw)
	if len(token) >= 7 && strings.EqualFold(token[:7], "Bearer ") {
		token = strings.TrimSpace(token[7:])
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" || strings.ContainsAny(token, "\r\n\t ") {
		return "", false, ErrOAIdentity
	}
	payload, err := decodeJWTPayload(token)
	if err != nil || !json.Valid(payload) {
		return "", false, ErrOAIdentity
	}
	var claims struct {
		ClientID  string      `json:"client_id"`
		UserName  string      `json:"userName"`
		CompanyID any         `json:"companyId"`
		Expiry    json.Number `json:"exp"`
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	if decoder.Decode(&claims) != nil || claims.ClientID != api.OAClientID {
		return "", false, ErrOAIdentity
	}
	phone := strings.TrimSpace(cfg.Phone)
	if strings.TrimSpace(claims.UserName) == "" || phone != "" && claims.UserName != phone {
		return "", false, ErrOAIdentity
	}
	var company string
	switch value := claims.CompanyID.(type) {
	case nil:
	case string:
		company = value
	case json.Number:
		company = value.String()
		if strings.Trim(company, "0123456789") != "" {
			return "", false, ErrOAIdentity
		}
	default:
		return "", false, ErrOAIdentity
	}
	expiry, err := claims.Expiry.Int64()
	if err != nil || expiry <= 0 || company != "" && cfg.OrgID != "" && company != cfg.OrgID {
		return "", false, ErrOAIdentity
	}
	return token, expiry <= now, nil
}

// loginByPasswordForOA 用账号密码登录，再走 OA 子应用自己的 seal 链路换 OA token。
//
// 流程与考勤登录是同一套（密码登录 → seal 换码 → 授权 → 换票），
// 差的是授权参数：seal 的 client_id、redirect_uri，
// 以及 oauth 的 client_id 与 clientAppName。
// 拿考勤那套参数去换 OA token 会被网关拒。
func loginByPasswordForOA(ctx context.Context, cfg *config.Config, phone, password string) (string, error) {
	data, err := passwordLogin(ctx, api.NewNoRedirectHTTPClient(loginTimeout), phone, password, cfg.AppID)
	if err != nil {
		return "", &ssoError{message: "OA 密码登录失败", cause: err}
	}
	ticket, _ := data["ticket"].(string)
	if ticket == "" {
		return "", newSSOError("登录响应里没有 ticket", false)
	}
	code, state, err := oaAuthorizeCode(ctx, cfg, ticket)
	if err != nil {
		return "", err
	}
	client := api.NewOAClient(api.OAReferer, "", loginTimeout)
	result, err := client.ExchangeCodeForToken(ctx, code, state, ticket, phone, cfg.AppID, cfg.OrgID)
	if err != nil {
		return "", err
	}
	data, _ = result["data"].(map[string]any)
	token, _ := data["access_token"].(string)
	return token, nil
}

// oaAuthorizeCode 走 seal 链路拿 OA 子应用的授权码。
// 票据只在内存里现取现用，不落盘。
func oaAuthorizeCode(ctx context.Context, cfg *config.Config, ticket string) (string, string, error) {
	login := newSealLogin(cfg, ticket)
	login.clientID = api.OASealClientID
	login.redirectURI = api.OARedirectURI
	login.http = api.NewNoRedirectHTTPClient(loginTimeout)
	return login.obtainOAuthCode(ctx)
}

func (login *sealLogin) validOALocation(location, target string) bool {
	if login.redirectURI != api.OARedirectURI {
		return true
	}
	if target == api.SealBase+api.SealLoginPath && strings.HasPrefix(location, "/") {
		location = api.SealBase + location
	}
	parsed, err := url.Parse(location)
	if err != nil || parsed.User != nil || parsed.Fragment != "" || parsed.Scheme+"://"+parsed.Host+parsed.EscapedPath() != target {
		return false
	}
	params, err := url.ParseQuery(parsed.RawQuery)
	if err != nil || params.Has("state") && params.Get("state") != login.state {
		return false
	}
	for _, key := range []string{"code", "state", "client_id", "redirect_uri"} {
		if len(params[key]) > 1 {
			return false
		}
	}
	switch target {
	case api.OARedirectURI:
		return strings.TrimSpace(params.Get("code")) != ""
	case api.SealBase + api.SealLoginPath:
		return !params.Has("code")
	case api.SealBase + api.SealAuthorizePath:
		return params.Get("client_id") == login.clientID && params.Get("redirect_uri") == login.redirectURI
	}
	return false
}
