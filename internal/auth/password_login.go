package auth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/geo"
	"strings"
)

// iamBase 是密码登录的接口前缀。
// 做成变量是为了测试能把它指到本机的假服务器上。
var iamBase = "https://imtwo.zdxlz.com/iam-authentication"

func passwordHeaders(phone, appID string) map[string]string {
	return map[string]string{
		"Content-Type":                "application/json; charset=utf-8",
		"X-Cas-AppId":                 appID,
		"X-Cas-LoginId":               phone,
		"X-Access-LoginId":            phone,
		"X-Origin":                    "ios",
		"deviceType":                  "1",
		"passwordServicePlatformType": "none",
	}
}

// fetchChallenge 取服务端下发的挑战码（16 字节 hex）。
func fetchChallenge(httpClient *api.HTTPClient, phone, appID string) (string, error) {
	endpoint := iamBase + "/ios/getChallengeRandomNumber?" + url.Values{"username": {phone}}.Encode()
	status, _, data, err := httpClient.DoJSON(http.MethodPost, endpoint, passwordHeaders(phone, appID), nil, "")
	if err != nil {
		return "", fmt.Errorf("取挑战失败: %w", err)
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("取挑战失败: HTTP %d", status)
	}
	var body struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data string `json:"data"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return "", fmt.Errorf("取挑战失败: 响应解析错误")
	}
	if body.Code != http.StatusOK {
		return "", fmt.Errorf("取挑战失败: %s", body.Msg)
	}
	if body.Data == "" {
		return "", fmt.Errorf("取挑战失败: 响应里没有 data")
	}
	return body.Data, nil
}

// passwordLogon 用加密后的密码登录，成功后返回带 ticket 的数据。
func passwordLogon(httpClient *api.HTTPClient, phone, passwordCipher, appID string) (map[string]any, error) {
	payload := map[string]any{
		"appId": appID, "passwordServicePlatformType": "none", "authType": "qct_password",
		"username": phone, "password": passwordCipher,
	}
	status, _, data, err := httpClient.DoJSON(http.MethodPost, iamBase+"/ios/logon", passwordHeaders(phone, appID), payload, "")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("接口返回 HTTP %d", status)
	}
	var body struct {
		Code int            `json:"code"`
		Msg  string         `json:"msg"`
		Data map[string]any `json:"data"`
	}
	if err := api.DecodeDecodedBody(data, &body); err != nil {
		return nil, err
	}
	if body.Code != http.StatusOK {
		message := body.Msg
		if message == "" {
			message = fmt.Sprintf("服务端拒绝了这次登录（code %d）", body.Code)
		}
		if isWrongPasswordMessage(body.Msg) {
			return nil, &ssoError{message: message, cause: ErrWrongPassword}
		}
		return nil, fmt.Errorf("%s", message)
	}
	ticket := ""
	if body.Data != nil {
		ticket = geo.StringValue(body.Data["ticket"])
	}
	if ticket == "" {
		return nil, fmt.Errorf("登录响应里没有 ticket")
	}
	return body.Data, nil
}

// isWrongPasswordMessage 判断服务端的提示是不是在说「账号或密码不对」。
// 服务端有几种说法，都当同一件事处理。
func isWrongPasswordMessage(message string) bool {
	for _, marker := range []string{"账号或密码", "密码错误", "密码不正确", "用户名或密码"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

// passwordLogin 走「挑战码 → SM4 加密密码 → logon」的完整密码登录。
func passwordLogin(httpClient *api.HTTPClient, phone, password, appID string) (map[string]any, error) {
	challenge, err := fetchChallenge(httpClient, phone, appID)
	if err != nil {
		return nil, err
	}
	cipher, err := buildPassword(phone, password, challenge)
	if err != nil {
		return nil, err
	}
	return passwordLogon(httpClient, phone, cipher, appID)
}
