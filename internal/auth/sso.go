package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/textscan"
	"strconv"
	"strings"
)

// ssoError 表示单点登录链路上的错误，expired 表示票据已失效。
type ssoError struct {
	message string
	expired bool
	cause   error
}

func (e *ssoError) Error() string { return e.message }

// Unwrap 让 errors.Is 能认出「未登录」这类原因。
func (e *ssoError) Unwrap() error { return e.cause }

func newSSOError(message string, expired bool) error {
	return &ssoError{message: message, expired: expired}
}

// newNotLoggedInError 表示「一条凭据都没有」，调用方会提示用户去登录。
func newNotLoggedInError(message string) error {
	return &ssoError{message: message, cause: ErrNotLoggedIn}
}

// 服务端消息可能含票据，仅用于识别过期状态。
func authorizationFailure(stage string, code int, message string) error {
	expired := code == http.StatusUnauthorized || code == http.StatusForbidden ||
		strings.Contains(strings.ToLower(message), "token")
	return newSSOError(fmt.Sprintf("%s失败: code %d", stage, code), expired)
}

func isTicketExpired(err error) bool {
	target, ok := errors.AsType[*ssoError](err)
	return ok && target.expired
}

func decodeJWTPayload(token string) ([]byte, error) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return nil, fmt.Errorf("token 不是合法的 JWT")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil, fmt.Errorf("token payload 解码失败")
	}
	return decoded, nil
}

func JWTExpiry(token string) (int64, bool) {
	decoded, err := decodeJWTPayload(token)
	var payload map[string]any
	if err != nil || json.Unmarshal(decoded, &payload) != nil {
		return 0, false
	}
	switch value := payload["exp"].(type) {
	case float64:
		return int64(value), true
	case string:
		number, err := strconv.ParseInt(value, 10, 64)
		return number, err == nil
	default:
		return 0, false
	}
}

type sealLogin struct {
	ticket      string
	clientID    string
	state       string
	redirectURI string
	scope       string
	appID       string
	http        *api.HTTPClient
}

func newSealLogin(cfg *config.Config, ticket string) *sealLogin {
	return &sealLogin{
		ticket: ticket, clientID: cfg.ClientID, state: api.AttendanceState,
		redirectURI: api.AttendanceRedirectURI, scope: api.AttendanceScope, appID: cfg.AppID,
		http: api.NewNoRedirectHTTPClient(loginTimeout),
	}
}

func (s *sealLogin) nativeAuthorize(ctx context.Context) (string, error) {
	scopes := strings.Fields(s.scope)
	payload := map[string]any{"clientId": s.clientID, "responseType": api.SealNativeResponseType, "scopes": scopes, "redirectUri": s.redirectURI}
	headers := map[string]string{"Content-Type": "application/json", "X-Cas-AppId": s.appID, "X-Cas-Ticket": s.ticket}
	status, _, data, err := s.http.DoJSON(ctx, http.MethodPost, api.SealBase+api.SealNativeAuthorizePath, headers, payload, "")
	if err != nil {
		return "", fmt.Errorf("native authorize 失败: %w", err)
	}
	if status >= 300 && status < 400 {
		return "", ErrOAIdentity
	}
	if status != http.StatusOK {
		return "", newSSOError(fmt.Sprintf("native authorize 失败: HTTP %d", status), status == 401 || status == 403)
	}
	var body struct {
		Code int            `json:"code"`
		Msg  string         `json:"msg"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return "", newSSOError("native authorize 响应不是 JSON", false)
	}
	if body.Code != http.StatusOK {
		return "", authorizationFailure("native authorize", body.Code, body.Msg)
	}
	code, _ := body.Data["code"].(string)
	if code == "" {
		return "", newSSOError("native authorize 响应里没有 code", false)
	}
	return code, nil
}

func (s *sealLogin) openAuthorize(ctx context.Context) (string, error) {
	values := url.Values{"response_type": {"code"}, "client_id": {s.clientID}, "scope": {s.scope}, "redirect_uri": {s.redirectURI}, "state": {s.state}}
	endpoint := api.SealBase + api.SealAuthorizePath + "?" + values.Encode()
	status, header, _, err := s.http.DoNoRedirect(ctx, "GET", endpoint, nil, nil, "")
	if err != nil {
		return "", fmt.Errorf("打开授权页失败: %w", err)
	}
	if !api.IsRedirect(status) {
		return "", newSSOError("授权地址无效", false)
	}
	target, params, err := s.location(header)
	if err != nil {
		return "", err
	}
	if target == api.SealBase+api.SealLoginPath && !params.Has("code") {
		return "", nil
	}
	return s.callback(target, params)
}

// location 仅解析一次。回调消费同一份已解码的参数，禁止从原始 URL 再扫描。
func (s *sealLogin) location(header http.Header) (string, url.Values, error) {
	if len(header.Values("Location")) != 1 {
		return "", nil, ErrOAIdentity
	}
	raw := header.Get("Location")
	if strings.HasPrefix(raw, "/") {
		raw = api.SealBase + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || strings.Contains(raw, "#") {
		return "", nil, ErrOAIdentity
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil || params.Has("state") && params.Get("state") != s.state {
		return "", nil, ErrOAIdentity
	}
	for _, key := range []string{"code", "state", "client_id", "redirect_uri"} {
		if len(params[key]) > 1 {
			return "", nil, ErrOAIdentity
		}
	}
	return u.Scheme + "://" + u.Host + u.EscapedPath(), params, nil
}
func (s *sealLogin) callback(target string, params url.Values) (string, error) {
	code := params.Get("code")
	if target != s.redirectURI || strings.TrimSpace(code) == "" || len(params["state"]) != 1 || params.Get("state") != s.state || params.Has("error") {
		return "", ErrOAIdentity
	}
	return code, nil
}

func (s *sealLogin) loadLoginPage(ctx context.Context) (string, string, error) {
	status, _, data, err := s.http.DoJSON(ctx, http.MethodGet, api.SealBase+api.SealLoginPath, nil, nil, "")
	if err != nil {
		return "", "", fmt.Errorf("打开登录页失败: %w", err)
	}
	if status != http.StatusOK {
		return "", "", newSSOError(fmt.Sprintf("打开登录页失败: HTTP %d", status), false)
	}
	csrf, ok := textscan.AttrAfterID(string(data), "appCsrfToken", "value")
	if !ok {
		return "", "", newSSOError("登录页没有下发 appCsrfToken，服务端可能未开启免密登录", false)
	}
	formCSRF, _ := textscan.AttrAfterName(string(data), "_csrf", "value")
	return csrf, formCSRF, nil
}

func (s *sealLogin) exchangeCode(ctx context.Context, appCSRF string) (string, error) {
	payload := map[string]any{"version": api.ExchangeCodeVersion, "appCsrfToken": appCSRF, "token": s.ticket}
	headers := map[string]string{"Content-Type": "application/json;charset=utf-8", "X-Cas-AppId": s.appID, "X-Cas-Ticket": s.ticket}
	status, _, data, err := s.http.DoJSON(ctx, http.MethodPost, api.SealBase+api.SealExchangeCodePath, headers, payload, "")
	if err != nil {
		return "", fmt.Errorf("换票失败: %w", err)
	}
	if status != http.StatusOK {
		return "", newSSOError(fmt.Sprintf("换票失败: HTTP %d", status), false)
	}
	var body struct {
		Code int            `json:"code"`
		Msg  string         `json:"msg"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return "", newSSOError("换票响应不是 JSON", false)
	}
	if body.Code != http.StatusOK {
		return "", authorizationFailure("换票", body.Code, body.Msg)
	}
	code, _ := body.Data["exchangeCode"].(string)
	if code == "" {
		return "", newSSOError("换票响应里没有 exchangeCode", false)
	}
	return code, nil
}

func (s *sealLogin) submitLogin(ctx context.Context, exchangeCode, formCSRF string) (string, error) {
	form := url.Values{"exchangeCode": {exchangeCode}, "_csrf": {formCSRF}}
	headers := map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Referer": api.SealBase + api.SealLoginPath}
	status, header, _, err := s.http.DoNoRedirect(ctx, "POST", api.SealBase+api.SealLoginPath, headers, nil, form.Encode())
	if err != nil {
		return "", fmt.Errorf("免密登录提交失败: %w", err)
	}
	if !api.IsRedirect(status) {
		return "", newSSOError(fmt.Sprintf("免密登录提交失败: HTTP %d", status), false)
	}
	target, params, err := s.location(header)
	if err != nil || target != api.SealBase+api.SealAuthorizePath || params.Get("client_id") != s.clientID || params.Get("redirect_uri") != s.redirectURI || params.Has("code") {
		return "", ErrOAIdentity
	}
	status, header, _, err = s.http.DoNoRedirect(ctx, "GET", target+"?"+params.Encode(), nil, nil, "")
	if err != nil {
		return "", fmt.Errorf("换取授权码失败: %w", err)
	}
	if !api.IsRedirect(status) {
		return "", newSSOError(fmt.Sprintf("换取授权码失败: HTTP %d", status), false)
	}
	target, params, err = s.location(header)
	if err != nil {
		return "", err
	}
	return s.callback(target, params)
}

func (s *sealLogin) obtainOAuthCode(ctx context.Context) (string, string, error) {
	code, err := s.nativeAuthorize(ctx)
	if err == nil {
		return code, s.state, nil
	}
	if ctx.Err() != nil || isTicketExpired(err) || errors.Is(err, ErrOAIdentity) {
		return "", "", err
	}
	direct, err := s.openAuthorize(ctx)
	if err != nil {
		return "", "", err
	}
	if direct != "" {
		return direct, s.state, nil
	}
	appCSRF, formCSRF, err := s.loadLoginPage(ctx)
	if err != nil {
		return "", "", err
	}
	exchangeCode, err := s.exchangeCode(ctx, appCSRF)
	if err != nil {
		return "", "", err
	}
	code, err = s.submitLogin(ctx, exchangeCode, formCSRF)
	if err != nil {
		return "", "", err
	}
	return code, s.state, nil
}
