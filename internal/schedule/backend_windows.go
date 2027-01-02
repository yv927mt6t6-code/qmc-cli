//go:build windows

package schedule

import (
	"qmc-attendance/internal/config"
)

// runSchtasks 执行 schtasks 命令，返回退出码和输出。
func runSchtasks(args ...string) (int, string) {
	return execCommand("schtasks", nil, args)
}

// newBackend Windows 上的后端是任务计划程序。
func newBackend(cfg *config.Config) backend {
	return &schtasksBackend{cfg: cfg, run: runSchtasks}
}
