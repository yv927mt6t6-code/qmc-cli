//go:build linux

package schedule

import (
	"qmc-attendance/internal/config"
)

// runSystemctl 执行 systemctl --user 命令，返回退出码和输出。
func runSystemctl(args ...string) (int, string) {
	return execCommand("systemctl", []string{"--user"}, args)
}

// newBackend Linux 上的后端：有 systemd 用 systemd timer，没有就退回 crontab。
func newBackend(cfg *config.Config) backend {
	if systemdAvailable() {
		return &systemdBackend{cfg: cfg, run: runSystemctl}
	}
	return &cronBackend{cfg: cfg, tab: systemCrontab{}}
}
