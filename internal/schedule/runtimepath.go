package schedule

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// runtimePaths 描述定时任务该执行哪个二进制、从哪个目录跑。
type runtimePaths struct {
	// Binary 是定时任务要执行的二进制路径。
	Binary string
	// WorkDir 是定时任务的工作目录。
	WorkDir string
}

// resolveRuntimePaths 决定定时任务指向的二进制与工作目录。
//
// 默认是运行目录里的 qmc。但运行目录落在 Homebrew 的版本目录里时
// （/opt/homebrew/Cellar/<formula>/<version>/...），brew upgrade 会换掉
// 那个目录，旧目录没了定时任务就静默失效。
// 这时 plist 的二进制路径直接固定写成前缀下的稳定链接
// （/opt/homebrew/bin/qmc）：不再展开符号链接，升级后依然指向新版。
// 工作目录跟着换成稳定链接所在的 bin 目录。
// 稳定链接不存在、或者根本不是 Homebrew 布局，就退回原行为，不报错。
func resolveRuntimePaths(projectDir string) runtimePaths {
	paths := runtimePaths{Binary: runtimeBinary(projectDir), WorkDir: projectDir}
	prefix := homebrewPrefix(projectDir)
	if prefix == "" {
		return paths
	}
	stable := filepath.Join(prefix, "bin", runtimeBinaryName())
	if !executableFile(stable) {
		return paths
	}
	paths.Binary = stable
	paths.WorkDir = filepath.Dir(stable)
	return paths
}

// homebrewPrefix 认出 Homebrew 的版本目录布局，返回稳定前缀：
//
//	/opt/homebrew/Cellar/qmc/1.5.1/bin → /opt/homebrew
//
// 不是这个布局就返回空串。判断只看路径形状，不碰磁盘。
func homebrewPrefix(projectDir string) string {
	cleaned := filepath.Clean(projectDir)
	index := strings.Index(cleaned, "/Cellar/")
	if index <= 0 {
		return ""
	}
	rest := strings.Split(cleaned[index+len("/Cellar/"):], string(filepath.Separator))
	// 后面至少还要有 formula 与版本号两段才算版本目录。
	if len(rest) < 2 || rest[0] == "" || rest[1] == "" {
		return ""
	}
	return cleaned[:index]
}

// isCellarVersionPath 报告路径是否落在 Homebrew 的版本目录里。
func isCellarVersionPath(path string) bool {
	return homebrewPrefix(path) != ""
}

// executableFile 判断路径是不是可执行文件；符号链接按它指向的目标算。
func executableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm()&0o111 != 0
}
