package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"strings"
	"testing"
	"time"
)

// 服务端说「账号或密码错误」时，错误里必须能认出这个原因，
// 上层才能提醒用户：密码多半被粘贴时串进了多余字符。
func TestPasswordLogonReportsWrongPassword(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 401,
			"msg":  "账号或密码错误，示例账号 sentinel",
			"data": map[string]any{},
		})
	}))
	defer server.Close()

	original := iamBase
	iamBase = server.URL
	defer func() { iamBase = original }()

	_, err := passwordLogon(t.Context(), api.NewHTTPClient(5*time.Second), "13800000000", "cipher", "app")
	if err == nil {
		t.Fatal("服务端说密码不对时应当报错")
	}
	if !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("应当能认出 ErrWrongPassword，实际 %v", err)
	}
	if strings.Contains(err.Error(), "sentinel") {
		t.Fatal("密码错误不应回显账号")
	}
}

func TestLoginFailuresHideServerMessages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 503, "msg": "示例凭据 sentinel"})
	}))
	defer server.Close()
	original := iamBase
	iamBase = server.URL
	defer func() { iamBase = original }()

	client := api.NewHTTPClient(5 * time.Second)
	_, challengeErr := fetchChallenge(t.Context(), client, "example", "app")
	_, loginErr := passwordLogon(t.Context(), client, "example", "cipher", "app")
	for _, err := range []error{challengeErr, loginErr} {
		if err == nil || !strings.Contains(err.Error(), "503") || strings.Contains(err.Error(), "sentinel") || errors.Is(err, ErrWrongPassword) {
			t.Fatalf("应保留失败码并隐藏服务端消息，实际 %v", err)
		}
	}
}

// 整条登录链（挑战码 → 加密 → logon）走完，根因也得留在错误里。
func TestLoginByPasswordKeepsWrongPasswordCause(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/ios/getChallengeRandomNumber") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"msg":  "ok",
				"data": "0123456789abcdef0123456789abcdef",
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 401,
			"msg":  "账号或密码错误，还可尝试3次",
			"data": map[string]any{},
		})
	}))
	defer server.Close()

	original := iamBase
	iamBase = server.URL
	defer func() { iamBase = original }()

	_, _, err := loginByPassword(t.Context(), &config.Config{}, "13800000000", "密码", "app", "client")
	if err == nil {
		t.Fatal("密码不对时应当报错")
	}
	if !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("应当能认出 ErrWrongPassword，实际 %v", err)
	}
	if !strings.Contains(err.Error(), "账号或密码错误") {
		t.Errorf("错误里该说明账号或密码错误：%v", err)
	}
}

// 服务端有几种说法，都算「账号或密码不对」。
func TestIsWrongPasswordMessage(t *testing.T) {
	for _, message := range []string{"账号或密码错误，还可尝试3次", "密码错误", "密码不正确", "用户名或密码错误"} {
		if !isWrongPasswordMessage(message) {
			t.Errorf("%q 该认出是密码不对", message)
		}
	}
	for _, message := range []string{"系统繁忙", "服务不可用", ""} {
		if isWrongPasswordMessage(message) {
			t.Errorf("%q 不该当成密码不对", message)
		}
	}
}
