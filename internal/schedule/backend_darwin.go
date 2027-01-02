//go:build darwin

package schedule

import (
	"qmc-attendance/internal/config"
)

// runLaunchctl 执行 launchctl 命令，返回退出码和输出。
func runLaunchctl(args ...string) (int, string) {
	return execCommand("launchctl", nil, args)
}

// newBackend macOS 上的后端就是 launchd。
func newBackend(cfg *config.Config) backend {
	return &launchdBackend{cfg: cfg, run: runLaunchctl}
}
