//go:build linux

package schedule

import (
	"qmc-attendance/internal/config"
)

// newBackend Linux 上的后端：有 systemd 用 systemd timer，没有就退回 crontab。
func newBackend(cfg *config.Config) backend {
	if systemdAvailable() {
		return &systemdBackend{cfg: cfg, run: runSystemctl}
	}
	return &cronBackend{cfg: cfg, tab: systemCrontab{}}
}
