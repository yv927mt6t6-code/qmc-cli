//go:build darwin

package cli

import (
	"os"
	"syscall"
	"unsafe"
)

// isTerminalFile 报告这个文件是不是终端。
// 用 ioctl 试一下能不能读到 termios：能读到的才是真终端，
// /dev/null 这种字符设备读不到。
func isTerminalFile(file *os.File) bool {
	var termios syscall.Termios
	return ioctlTermios(file.Fd(), syscall.TIOCGETA, &termios) == nil
}

// disableEcho 关掉终端回显，返回恢复回显的函数。
// Go 标准库没有直接改 termios 的接口，这里用 ioctl 调系统调用。
func disableEcho(file *os.File) (func(), error) {
	fd := file.Fd()
	var current syscall.Termios
	if err := ioctlTermios(fd, syscall.TIOCGETA, &current); err != nil {
		return nil, err
	}
	original := current
	current.Lflag &^= syscall.ECHO
	if err := ioctlTermios(fd, syscall.TIOCSETA, &current); err != nil {
		return nil, err
	}
	return func() {
		_ = ioctlTermios(fd, syscall.TIOCSETA, &original)
	}, nil
}

// ioctlTermios 用 ioctl 读写终端属性。
func ioctlTermios(fd uintptr, request uintptr, termios *syscall.Termios) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, request, uintptr(unsafe.Pointer(termios)))
	if errno != 0 {
		return errno
	}
	return nil
}
