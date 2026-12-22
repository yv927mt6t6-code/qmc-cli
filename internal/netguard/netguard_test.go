package netguard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 外网请求要被挡下来，错误里要说清是哪个地址。
func TestDenyBlocksExternalHost(t *testing.T) {
	client := &http.Client{Transport: Deny(http.DefaultTransport)}

	request, err := http.NewRequest(http.MethodGet, "https://example.com/ios/logon", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Do(request)
	if err == nil {
		t.Fatal("外网请求该被挡下来")
	}
	if !strings.Contains(err.Error(), "example.com") {
		t.Errorf("错误里该写明被挡的地址：%v", err)
	}
}

// 回环地址放行，httptest 起的本地服务器还能用。
func TestDenyAllowsLoopback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := &http.Client{Transport: Deny(http.DefaultTransport)}
	response, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("回环地址该放行：%v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Errorf("该拿到 200，实际 %d", response.StatusCode)
	}
}
