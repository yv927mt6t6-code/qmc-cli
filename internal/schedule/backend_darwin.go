//go:build darwin

package schedule

import (
	"qmc-attendance/internal/config"
)

// newBackend macOS 上的后端就是 launchd。
func newBackend(cfg *config.Config) backend {
	return &launchdBackend{cfg: cfg, run: runLaunchctl}
}
