package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type SubmitRejected struct{ Message string }

func (rejection *SubmitRejected) Error() string { return rejection.Message }

// AttendanceClient 是考勤接口的客户端。
type AttendanceClient struct {
	token   string
	http    *HTTPClient
	referer string
	// base 是 API 根地址；空时用 OAAPIBase，测试里指到本地服务。
	base string
}

func NewAttendanceClient(referer, token string, timeout time.Duration) *AttendanceClient {
	normalized := token
	if token != "" && !strings.HasPrefix(strings.ToLower(token), "bearer ") {
		normalized = "Bearer " + token
	}
	return &AttendanceClient{token: normalized, http: NewHTTPClient(timeout), referer: referer}
}

// newAESKey 生成会话密钥；包级变量便于测试注入固定密钥，
// 生产路径与 generateAESKey 完全一致。
var newAESKey = generateAESKey

// encryptedRequest 组装一次「AES 加密 + X-Sign 签名」的请求，
// 返回会话密钥、请求体和请求头。
// payload 用 any：考勤接口传 map[string]any，补卡表单那边传结构体，
// 结构体的字段顺序就是提交给服务端的 JSON 顺序。
func (c *AttendanceClient) encryptedRequest(payload any, referer string) (string, string, map[string]string, error) {
	aesKey, err := newAESKey()
	if err != nil {
		return "", "", nil, fmt.Errorf("生成会话密钥失败: %w", err)
	}
	bodyData, err := encryptBody(payload, aesKey)
	if err != nil {
		return "", "", nil, fmt.Errorf("加密请求体失败: %w", err)
	}
	rawBody, err := CompactJSON(map[string]string{"bodyData": bodyData})
	if err != nil {
		return "", "", nil, fmt.Errorf("序列化请求体失败: %w", err)
	}
	timestamp := time.Now().UnixMilli()
	sign, err := computeSign(timestamp, bodyData)
	if err != nil {
		return "", "", nil, fmt.Errorf("计算签名失败: %w", err)
	}
	encryptedKey, err := rsaEncrypt(aesKey)
	if err != nil {
		return "", "", nil, fmt.Errorf("加密会话密钥失败: %w", err)
	}
	headers := map[string]string{
		"X-Encrypt-AES-Key": encryptedKey,
		"X-Sign":            sign,
		"X-TIMESTAMP":       strconv.FormatInt(timestamp, 10),
		"Content-Type":      "application/json;charset=utf-8",
		"Accept":            "application/json, text/plain, */*",
		"tenant-id":         "0",
		"Origin":            "https://imzyy.zdxlz.com",
		"Referer":           referer,
		"User-Agent":        UserAgent,
	}
	if c.token != "" {
		headers["Authorization"] = c.token
	}
	return aesKey, rawBody, headers, nil
}

// post 调一个考勤接口，失败时返回业务错误。
func (c *AttendanceClient) post(ctx context.Context, path string, payload map[string]any) (map[string]any, error) {
	referer := c.referer
	if referer == "" {
		referer = webReferer("", "")
	}
	aesKey, rawBody, headers, err := c.encryptedRequest(payload, referer)
	if err != nil {
		return nil, err
	}
	base := c.base
	if base == "" {
		base = OAAPIBase
	}
	endpoint := base + path
	send := c.http.DoJSON
	if path == CensusMonthEvPath || path == ClockSubmitPath {
		send = c.http.DoNoRedirect
	}
	status, _, data, err := send(ctx, http.MethodPost, endpoint, headers, nil, rawBody)
	if err != nil {
		return nil, fmt.Errorf("考勤请求失败: %w", err)
	}
	if status != http.StatusOK {
		return nil, newAPIError(fmt.Sprintf("HTTP %d", status))
	}
	result, err := decryptBody(strings.Trim(strings.TrimSpace(string(data)), `"`), aesKey)
	if err != nil {
		return nil, newAPIError("响应解析失败")
	}
	success, confirmed := result["success"].(bool)
	if !success {
		message, _ := result["message"].(string)
		if message == "" {
			message = "接口返回失败"
		}
		if path == ClockSubmitPath && confirmed {
			return nil, &SubmitRejected{Message: message}
		}
		return nil, newAPIError(message)
	}
	return result, nil
}

// QueryClock 查今日签到状态。
// 请求体里的 lng/lat 服务端只用来反查地址，查考勤组与记录并不校验它们，
// 所以这里固定传 0：坐标由考勤点名称从 groupPlaceList 里取，不用用户填。
func (c *AttendanceClient) QueryClock(ctx context.Context) (map[string]any, error) {
	return c.post(ctx, ClockQueryPath, map[string]any{"lng": 0, "lat": 0})
}

func (c *AttendanceClient) SubmitClock(ctx context.Context, lng, lat float64, clockWay, clockURL, clockAddressURL string) (map[string]any, error) {
	return c.post(ctx, ClockSubmitPath, map[string]any{
		"lat": lat, "lng": lng, "clockWay": clockWay, "clockUrl": clockURL, "clockAddressUrl": clockAddressURL,
	})
}

func (c *AttendanceClient) getMatchNode(ctx context.Context, lng, lat float64) (map[string]any, error) {
	return c.post(ctx, MatchNodePath, map[string]any{"lng": lng, "lat": lat})
}

// GetUser 取考勤子应用的个人资料（姓名、部门等）。
func (c *AttendanceClient) GetUser(ctx context.Context) (map[string]any, error) {
	return c.post(ctx, GetUserPath, map[string]any{})
}

// ExchangeCodeForToken 用授权码 + CAS 票据换考勤 token。
//
// 请求体里不带 orgId：实测服务端不校验这个字段（传错值、甚至传乱码，
// 都只会拿到同一枚 token），组织 id 由 get/user 的 companyId 自动带回。
func (c *AttendanceClient) ExchangeCodeForToken(ctx context.Context, code, state, ticket, phone, appID string) (map[string]any, error) {
	payload := oauthTokenPayload(code, state, ticket, phone, appID)
	aesKey, rawBody, headers, err := c.encryptedRequest(payload, webReferer(code, state))
	if err != nil {
		return nil, err
	}
	endpoint := OAAPIBase + OAuthTokenPath
	status, _, data, err := c.http.DoJSON(ctx, http.MethodPost, endpoint, headers, nil, rawBody)
	if err != nil {
		return nil, fmt.Errorf("考勤请求失败: %w", err)
	}
	if status != http.StatusOK {
		return nil, newAPIError(fmt.Sprintf("HTTP %d", status))
	}
	return decryptBody(strings.Trim(strings.TrimSpace(string(data)), `"`), aesKey)
}

// oauthTokenPayload 组装换考勤 token 的请求体。
// 刻意不带 orgId：这个字段服务端不校验，带不带、传什么都拿到同一枚 token。
func oauthTokenPayload(code, state, ticket, phone, appID string) map[string]any {
	return map[string]any{
		"origin": OAuthOrigin, "grant_type": OAuthGrantType, "client_secret": OAuthClientSecret,
		"client_id": OAuthClientID, "token": ticket + "," + phone + "," + appID,
		"code": code, "state": state, "clientAppName": OAuthClientAppName,
	}
}
