package schedule

import (
	"errors"
	"os/exec"
	"strings"
)

// execCommand 执行一条外部命令，返回退出码与输出。
// 三个平台后端只有命令名和固定参数不一样，逻辑是同一份。
func execCommand(name string, prefix []string, args []string) (int, string) {
	full := append(append([]string{}, prefix...), args...)
	output, err := exec.Command(name, full...).CombinedOutput()
	if err == nil {
		return 0, strings.TrimSpace(string(output))
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitErr.ExitCode(), strings.TrimSpace(string(output))
	}
	return 1, strings.TrimSpace(string(output))
}

// runLaunchctl 执行 launchctl 命令，返回退出码和输出。
func runLaunchctl(args ...string) (int, string) {
	return execCommand("launchctl", nil, args)
}

// runSystemctl 执行 systemctl --user 命令，返回退出码和输出。
func runSystemctl(args ...string) (int, string) {
	return execCommand("systemctl", []string{"--user"}, args)
}

// runSchtasks 执行 schtasks 命令，返回退出码和输出。
func runSchtasks(args ...string) (int, string) {
	return execCommand("schtasks", nil, args)
}
