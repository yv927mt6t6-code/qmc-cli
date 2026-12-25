package schedule

import (
	"fmt"
	"path/filepath"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
)

// Inspection is a read-only snapshot of the installed schedule.
type Inspection struct {
	Backend   string
	Installed bool
	Loaded    bool
	// Stale 表示任务已经装上但跑不起来（指向的二进制没了）。
	Stale bool
	// Binary 是任务实际指向的二进制路径，空串表示没读到。
	Binary   string
	Triggers []clock.Clock
	Error    string
}

// launchdState 是 launchd 任务的体检结果。
type launchdState struct {
	Installed bool
	Stale     bool
	Binary    string
	Problem   string
}

// inspectLaunchd 读 launchd 任务的状态，并检查它指向的二进制还在不在。
// 任务装着但二进制没了（升级后版本目录被换掉）就是「已失效」，
// 网页面板要能一眼看出来。
func inspectLaunchd(path string) launchdState {
	state := launchdState{}
	if !fileExists(path) {
		return state
	}
	state.Installed = true
	state.Binary = launchdPlistBinary(path)
	if state.Binary != "" && !executableFile(state.Binary) {
		state.Stale = true
		state.Problem = fmt.Sprintf(
			"任务已失效：定时任务指向的二进制不存在（升级后路径可能已变化）：%s；请重新安装：qmc schedule install",
			state.Binary)
	}
	return state
}

// Inspect reports the current schedule without changing it.
// It reads the same configuration files used by schedule status,
// but avoids external command output so the web UI can render a stable view.
func Inspect(cfg *config.Config) Inspection {
	result := Inspection{Backend: BackendName()}
	switch result.Backend {
	case "launchd":
		path := launchdPlistPath(homeDir())
		state := inspectLaunchd(path)
		if state.Installed {
			result.Installed = true
			result.Loaded = true
			result.Stale = state.Stale
			result.Binary = state.Binary
			if state.Problem != "" {
				result.Error = state.Problem
			}
			result.Triggers = triggerTimes(cfg, readLaunchdTriggers(cfg.ProjectDir, path))
		}
	case "systemd timer":
		timer := filepath.Join(systemdUnitDir(), systemdUnitName+".timer")
		if fileExists(timer) {
			result.Installed = true
			result.Triggers = triggerTimes(cfg, readSystemdTriggers(timer))
			if code, _ := newBackend(cfg).(*systemdBackend).runner()("is-active", systemdUnitName+".timer"); code == 0 {
				result.Loaded = true
			}
		}
	case "crontab":
		if backend, ok := newBackend(cfg).(*cronBackend); ok {
			content, err := backend.store().List()
			if err != nil {
				result.Error = "读取 crontab 失败"
				return result
			}
			result.Installed = true
			result.Triggers = triggerTimes(cfg, parseCronTriggers(content))
		}
	case "任务计划程序":
		if backend, ok := newBackend(cfg).(*schtasksBackend); ok {
			code, _ := backend.runner()("/Query", "/TN", taskLabel)
			result.Installed = code == 0
			result.Loaded = result.Installed
			result.Triggers = triggerTimes(cfg, backend.readTriggers())
		}
	default:
		result.Error = "未知定时任务后端"
	}
	if result.Error == "" && result.Installed && len(result.Triggers) == 0 {
		result.Error = "未读到触发时刻"
	}
	return result
}

// InspectionTriggers formats trigger clocks for display or JSON.
func InspectionTriggers(inspection Inspection) []string {
	if len(inspection.Triggers) == 0 {
		return []string{}
	}
	values := make([]string, 0, len(inspection.Triggers))
	for _, item := range inspection.Triggers {
		values = append(values, fmt.Sprintf("%02d:%02d", item.Hour, item.Minute))
	}
	return values
}
