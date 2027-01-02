package flow

import (
	"flag"
	"net/http"
	"os"
	"qmc-attendance/internal/netguard"
	"testing"
)

// 只有父测试显式传入专属回执路径时才是子进程，外层环境变量不能切换角色。
var checkinChildMarker = flag.String("qmc-checkin-marker", "", "签到锁子进程的成功回执路径")

const (
	checkinRoleEnv = "QMC_TEST_CHECKIN_ROLE"
	sharedLocks    = "shared"
	isolatedLocks  = "isolated"
)

func TestMain(m *testing.M) {
	flag.Parse()
	// 只有验证真实跨进程互斥的子进程要继承父进程的锁目录。
	if *checkinChildMarker != "" && os.Getenv(checkinRoleEnv) == sharedLocks {
		http.DefaultTransport = netguard.Deny(http.DefaultTransport)
		os.Exit(m.Run())
	}
	os.Exit(netguard.RunIsolated(m.Run))
}
