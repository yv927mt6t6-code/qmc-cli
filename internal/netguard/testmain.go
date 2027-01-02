package netguard

import (
	"net/http"
	"os"
)

// RunIsolated 供会拿签到锁的包在 TestMain 调用。除了禁外网，每个测试进程
// 还独占一个临时目录，避免不同包使用相同的虚构账号时争用同一把文件锁。
func RunIsolated(run func() int) int {
	http.DefaultTransport = Deny(http.DefaultTransport)
	dir, err := os.MkdirTemp("", "qmc-test-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	// os.TempDir 在 Unix 上读 TMPDIR，在 Windows 上先读 TMP、再读 TEMP。
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		if err := os.Setenv(key, dir); err != nil {
			panic(err)
		}
	}
	return run()
}
