//go:build !darwin && !windows

package schedule

import (
	"errors"
	"os/exec"
	"strings"
)

// systemCrontab 用系统的 crontab 命令读写当前用户的 crontab。
type systemCrontab struct{}

// List 读出当前用户的 crontab。
// 一条任务都没有时 crontab -l 会以非 0 退出，这时当成空内容，不算错。
func (systemCrontab) List() (string, error) {
	output, err := exec.Command("crontab", "-l").Output()
	if err == nil {
		return string(output), nil
	}
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		return "", nil
	}
	return "", err
}

// Save 把内容写回当前用户的 crontab。
func (systemCrontab) Save(content string) error {
	command := exec.Command("crontab", "-")
	command.Stdin = strings.NewReader(content)
	return command.Run()
}
