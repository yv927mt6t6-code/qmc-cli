//go:build !linux && !darwin

package cli

import (
	"errors"
	"os"
)

// isTerminalFile 在没有 termios 的平台上只能看是不是字符设备。
func isTerminalFile(file *os.File) bool {
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// disableEcho 在没有 termios 的平台上关不掉回显，直接告诉调用方。
// 调用方会退回到「回显着读」的写法，Windows 上就是这样。
func disableEcho(file *os.File) (func(), error) {
	return nil, errors.New("该平台不支持关闭回显")
}
