//go:build !windows

package runstore

import "syscall"

// processAlive 报告进程号是否还对应一个活着的进程（0 号信号只做探测，不影响目标进程）。
func processAlive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) == nil
}
