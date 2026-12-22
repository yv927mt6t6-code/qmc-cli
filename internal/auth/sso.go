package auth

import (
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

func isTicketExpired(err error) bool {
	var target *ssoError
	if errors.As(err, &target) {
		return target.expired
	}
	return false
}

func decodeJWTPayload(token string) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return nil, fmt.Errorf("token 不是合法的 JWT")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil, fmt.Errorf("token payload 解码失败")
	}
	var payload map[string]any
	if err := json.Unmarshal(decoded, &payload); err != nil {
		return nil, fmt.Errorf("token payload 解码失败")
	}
	return payload, nil
}

func JWTExpiry(token string) (int64, bool) {
	payload, err := decodeJWTPayload(token)
	if err != nil {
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
		http: api.NewHTTPClient(loginTimeout),
	}
}

func (s *sealLogin) nativeAuthorize() (string, error) {
	scopes := strings.Fields(s.scope)
	payload := map[string]any{"clientId": s.clientID, "responseType": api.SealNativeResponseType, "scopes": scopes, "redirectUri": s.redirectURI}
	headers := map[string]string{"Content-Type": "application/json", "X-Cas-AppId": s.appID, "X-Cas-Ticket": s.ticket}
	status, _, data, err := s.http.DoJSON(http.MethodPost, api.SealBase+api.SealNativeAuthorizePath, headers, payload, "")
	if err != nil {
		return "", newSSOError(fmt.Sprintf("native authorize 失败: %v", err), false)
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
		return "", newSSOError(fmt.Sprintf("native authorize 响应不是 JSON: %s", api.PreviewText(string(data), 200)), false)
	}
	if body.Code != http.StatusOK {
		message := body.Msg
		if message == "" {
			message = "未知错误"
		}
		return "", newSSOError(fmt.Sprintf("native authorize 失败: %s（CAS ticket 可能已失效）", message), body.Code == 401 || body.Code == 403 || strings.Contains(strings.ToLower(message), "token"))
	}
	code, _ := body.Data["code"].(string)
	if code == "" {
		return "", newSSOError("native authorize 响应里没有 code", false)
	}
	return code, nil
}

func (s *sealLogin) openAuthorize() (string, error) {
	values := url.Values{"response_type": {"code"}, "client_id": {s.clientID}, "scope": {s.scope}, "redirect_uri": {s.redirectURI}, "state": {s.state}}
	endpoint := api.SealBase + api.SealAuthorizePath + "?" + values.Encode()
	status, header, _, err := s.http.DoNoRedirect("GET", endpoint, nil, nil, "")
	if err != nil {
		return "", newSSOError(fmt.Sprintf("打开授权页失败: %v", err), false)
	}
	location := header.Get("Location")
	if _, ok := textscan.QueryValue(location, "code"); ok {
		return location, nil
	}
	if !api.IsRedirect(status) {
		return "", newSSOError(fmt.Sprintf("打开授权页失败: HTTP %d", status), false)
	}
	return "", nil
}

func (s *sealLogin) loadLoginPage() (string, string, error) {
	status, _, data, err := s.http.DoJSON(http.MethodGet, api.SealBase+api.SealLoginPath, nil, nil, "")
	if err != nil {
		return "", "", newSSOError(fmt.Sprintf("打开登录页失败: %v", err), false)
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

func (s *sealLogin) exchangeCode(appCSRF string) (string, error) {
	payload := map[string]any{"version": api.ExchangeCodeVersion, "appCsrfToken": appCSRF, "token": s.ticket}
	headers := map[string]string{"Content-Type": "application/json;charset=utf-8", "X-Cas-AppId": s.appID, "X-Cas-Ticket": s.ticket}
	status, _, data, err := s.http.DoJSON(http.MethodPost, api.SealBase+api.SealExchangeCodePath, headers, payload, "")
	if err != nil {
		return "", newSSOError(fmt.Sprintf("换票失败: %v", err), false)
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
		return "", newSSOError(fmt.Sprintf("换票响应不是 JSON: %s", api.PreviewText(string(data), 200)), false)
	}
	if body.Code != http.StatusOK {
		message := body.Msg
		if message == "" {
			message = "未知错误"
		}
		return "", newSSOError(fmt.Sprintf("换票失败: %s", message), body.Code == 401 || body.Code == 403 || strings.Contains(strings.ToLower(message), "token"))
	}
	code, _ := body.Data["exchangeCode"].(string)
	if code == "" {
		return "", newSSOError("换票响应里没有 exchangeCode", false)
	}
	return code, nil
}

func (s *sealLogin) submitLogin(exchangeCode, formCSRF string) (string, error) {
	form := url.Values{"exchangeCode": {exchangeCode}, "_csrf": {formCSRF}}
	headers := map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Referer": api.SealBase + api.SealLoginPath}
	status, header, _, err := s.http.DoNoRedirect("POST", api.SealBase+api.SealLoginPath, headers, nil, form.Encode())
	if err != nil {
		return "", newSSOError(fmt.Sprintf("免密登录提交失败: %v", err), false)
	}
	if !api.IsRedirect(status) {
		return "", newSSOError(fmt.Sprintf("免密登录提交失败: HTTP %d", status), false)
	}
	location := header.Get("Location")
	if location == "" {
		return "", newSSOError("免密登录没有返回跳转地址", false)
	}
	status, header, _, err = s.http.DoNoRedirect("GET", location, nil, nil, "")
	if err != nil {
		return "", newSSOError(fmt.Sprintf("换取授权码失败: %v", err), false)
	}
	if !api.IsRedirect(status) {
		return "", newSSOError(fmt.Sprintf("换取授权码失败: HTTP %d", status), false)
	}
	target := header.Get("Location")
	code, ok := textscan.QueryValue(target, "code")
	if !ok {
		return "", newSSOError(fmt.Sprintf("授权响应里没有 code: %.160s", target), false)
	}
	return url.QueryUnescape(code)
}

func (s *sealLogin) obtainOAuthCode() (string, string, error) {
	code, err := s.nativeAuthorize()
	if err == nil {
		return code, s.state, nil
	}
	if isTicketExpired(err) {
		return "", "", err
	}
	direct, err := s.openAuthorize()
	if err != nil {
		return "", "", err
	}
	if direct != "" {
		code, ok := textscan.QueryValue(direct, "code")
		if !ok {
			return "", "", newSSOError("授权响应里没有 code", false)
		}
		state := s.state
		if value, ok := textscan.QueryValue(direct, "state"); ok {
			if decoded, err := url.QueryUnescape(value); err == nil {
				state = decoded
			}
		}
		decoded, err := url.QueryUnescape(code)
		if err != nil {
			return "", "", newSSOError(fmt.Sprintf("授权码解码失败: %v", err), false)
		}
		return decoded, state, nil
	}
	appCSRF, formCSRF, err := s.loadLoginPage()
	if err != nil {
		return "", "", err
	}
	exchangeCode, err := s.exchangeCode(appCSRF)
	if err != nil {
		return "", "", err
	}
	code, err = s.submitLogin(exchangeCode, formCSRF)
	if err != nil {
		return "", "", err
	}
	return code, s.state, nil
}
