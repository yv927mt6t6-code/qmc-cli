//go:build windows

package schedule

import (
	"qmc-attendance/internal/config"
)

// newBackend Windows 上的后端是任务计划程序。
func newBackend(cfg *config.Config) backend {
	return &schtasksBackend{cfg: cfg, run: runSchtasks}
}
