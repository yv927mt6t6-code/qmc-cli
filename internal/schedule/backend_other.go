//go:build !darwin && !linux && !windows

package schedule

import (
	"qmc-attendance/internal/config"
)

// newBackend 其它 POSIX 平台没有 launchd 也没有 systemd，用 crontab。
func newBackend(cfg *config.Config) backend {
	return &cronBackend{cfg: cfg, tab: systemCrontab{}}
}
