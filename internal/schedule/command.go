//go:build darwin || linux || windows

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
