package config

import (
	"os"
	"path/filepath"
)

// resolveProjectDir 决定定时任务的运行目录：程序自己所在目录。
//
// 符号链接会先解析成真实路径，链到 PATH 的 qmc 会指回它真正的部署目录，
// 定时任务执行的就是那份二进制。取不到程序路径就用当前目录。
func resolveProjectDir() string {
	if dir := executableDir(); dir != "" {
		return dir
	}
	return currentDir()
}

// defaultEnvFile 返回 .env 的固定位置：用户主目录下的 .config/qmc/.env。
//
//	macOS / Linux    ~/.config/qmc/.env
//	Windows          C:\Users\<用户>\.config\qmc\.env
//
// 固定位置的好处是不管在哪个目录敲 qmc，读的凭据、写的 token、
// 定时任务执行时找的 .env 都是同一份文件。换个终端、换台机器，
// 登录状态不会莫名其妙丢。取不到用户目录就退回当前目录。
func defaultEnvFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(currentDir(), ".env")
	}
	return filepath.Join(home, ".config", "qmc", ".env")
}

// executableDir 返回程序所在目录。符号链接会先解析成真实路径，
// 这样链到 PATH 的 qmc 能指回它真正的运行目录。
func executableDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Dir(exe)
}
