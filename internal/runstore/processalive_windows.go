//go:build windows

package runstore

import "golang.org/x/sys/windows"

// processAlive 报告进程号是否还对应一个活着的进程。
// Windows 上看退出码是否仍为 STILL_ACTIVE。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if err := windows.GetExitCodeProcess(handle, &code); err != nil {
		return false
	}
	return code == 259
}
