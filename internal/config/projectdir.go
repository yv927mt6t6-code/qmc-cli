package config

import (
	"os"
	"path/filepath"
)

// resolveProjectDir 决定去哪个目录找 .env：
//
// 1. 当前目录里有 .env 就用当前目录 —— 在项目里改代码时最常见；
// 2. 否则用程序自己所在目录 —— 把 qmc 链进 PATH 后，在任何目录下
// 敲 qmc 都能读到运行目录里的凭据；
// 3. 都没有就用当前目录，报错时路径才对得上。
//
// QMC_PROJECT_DIR 仍然优先于以上三条。
func resolveProjectDir() string {
	return resolveProjectDirIn(currentDir(), executableDir())
}

// resolveProjectDirIn 是 resolveProjectDir 的可测版本。
func resolveProjectDirIn(cwd, exeDir string) string {
	if hasEnvFile(cwd) {
		return cwd
	}
	if exeDir != "" && hasEnvFile(exeDir) {
		return exeDir
	}
	return cwd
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

// hasEnvFile 判断目录下有没有 .env。
func hasEnvFile(dir string) bool {
	if dir == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(dir, ".env"))
	return err == nil && !info.IsDir()
}
