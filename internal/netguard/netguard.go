// Package netguard 给单元测试装一道「禁止外网」的挡板。
//
// 单元测试不该碰到真实服务器：既慢又不稳，还可能真的打上卡。
// 在包的 TestMain 里把 http.DefaultTransport 换成 Deny()，
// 任何指向外网的请求会立刻失败，而不是偷偷打到生产接口上。
package netguard

import (
	"fmt"
	"net"
	"net/http"
)

// Deny 返回一个挡板：放行回环地址（httptest 起的本地服务器），
// 其余请求一律拒绝，错误里写明是哪个地址被挡下来的。
// fallback 是真正的传输器，一般传原来的 http.DefaultTransport。
func Deny(fallback http.RoundTripper) http.RoundTripper {
	if fallback == nil {
		fallback = http.DefaultTransport
	}
	return &denyTransport{fallback: fallback}
}

type denyTransport struct {
	fallback http.RoundTripper
}

func (t *denyTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if isLoopback(request.URL.Hostname()) {
		return t.fallback.RoundTrip(request)
	}
	return nil, fmt.Errorf("netguard: 单元测试禁止访问外部网络（%s %s）", request.Method, request.URL.Redacted())
}

// isLoopback 判断主机是不是本机：本地 httptest 服务器不受影响。
func isLoopback(host string) bool {
	if host == "" || host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
