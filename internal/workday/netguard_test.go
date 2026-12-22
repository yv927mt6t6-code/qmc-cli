package workday

import (
	"net/http"
	"os"
	"qmc-attendance/internal/netguard"
	"testing"
)

// TestMain 禁掉外网：单元测试不许访问真实服务器，
// 指向外网的请求会立刻失败，而不是偷偷打到生产接口上。
// 本地 httptest 服务器（回环地址）不受影响。
func TestMain(m *testing.M) {
	http.DefaultTransport = netguard.Deny(http.DefaultTransport)
	os.Exit(m.Run())
}
