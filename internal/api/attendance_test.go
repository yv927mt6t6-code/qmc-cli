package api

import "testing"

func TestOAuthTokenPayloadHasNoOrgID(t *testing.T) {
	payload := oauthTokenPayload("code", "state", "ticket", "13000000000", "app")
	if _, ok := payload["orgId"]; ok {
		t.Fatal("换 token 的请求体不应带 orgId")
	}
	if _, ok := payload["orgID"]; ok {
		t.Fatal("换 token 的请求体不应带 orgID")
	}
	if payload["code"] != "code" || payload["state"] != "state" {
		t.Fatalf("请求体缺少必要字段: %v", payload)
	}
}
