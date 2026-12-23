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
	Triggers  []clock.Clock
	Error     string
}

// Inspect reports the current schedule without changing it.
// It reads the same configuration files used by schedule status,
// but avoids external command output so the web UI can render a stable view.
func Inspect(cfg *config.Config) Inspection {
	result := Inspection{Backend: BackendName()}
	switch result.Backend {
	case "launchd":
		path := launchdPlistPath(homeDir())
		if fileExists(path) {
			result.Installed = true
			result.Loaded = true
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
	if result.Installed && len(result.Triggers) == 0 {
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
