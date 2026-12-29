package schedule

import (
	"fmt"
	"os"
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
	Binary string
	// Running 表示任务此刻有进程在跑。
	Running bool
	// PID 是正在运行的进程号；没在跑或读不到时是 0。
	PID int
	// BinaryChanged 表示安装时记录的指纹与当前二进制不一致。
	// 没有指纹的旧任务不使用这个字段。
	BinaryChanged bool
	// HasFingerprint 表示当前安装有可比对的二进制指纹。
	HasFingerprint bool
	Triggers       []clock.Clock
	Error          string
}

// launchdState 是 launchd 任务的体检结果。
type launchdState struct {
	Installed bool
	Loaded    bool
	Stale     bool
	Binary    string
	Problem   string
	// PID 是正在运行的进程号，0 表示没在跑。
	PID int
}

// inspectLaunchd 读 launchd 任务的状态，并检查它指向的二进制还在不在。
// 任务装着但二进制没了（升级后版本目录被换掉）就是「已失效」，
// 网页面板要能一眼看出来。
// list 用来查任务是否正在运行；传 nil 就跳过这一步。
func inspectLaunchd(path string, list commandRunner) launchdState {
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
	if list != nil {
		if code, output := list("list", taskLabel); code == 0 {
			state.Loaded = true
			state.PID = parseLaunchdPID(output)
		}
	}
	return state
}

// Inspect reports the current schedule without changing it.
// It reads the same configuration files used by schedule status,
// and only runs read-only queries (launchctl list / systemctl is-active),
// so the web UI can render a stable view.
func Inspect(cfg *config.Config) Inspection {
	return inspectBackend(cfg, newBackend(cfg))
}

// 同一次体检只选一次后端，所有平台都通过注入的读取接口查询任务。
func inspectBackend(cfg *config.Config, selected backend) Inspection {
	result := Inspection{Backend: selected.Name()}
	switch b := selected.(type) {
	case *launchdBackend:
		path := launchdPlistPath(homeDir())
		state := inspectLaunchd(path, b.runner())
		if state.Installed {
			result.Installed = true
			result.Loaded = state.Loaded
			result.Stale = state.Stale
			result.Binary = state.Binary
			result.Running = state.PID > 0
			result.PID = state.PID
			if state.Problem != "" {
				result.Error = state.Problem
			}
			// 体检只展示生效配置，不能用下次安装的时刻或运行目录副本替代。
			if data, err := os.ReadFile(path); err == nil {
				result.Triggers = parseLaunchdTriggers(data)
			}
			if binary := state.Binary; binary != "" && executableFile(binary) {
				if hasRecord, matches := checkBinaryFingerprint(path, binary); hasRecord {
					result.HasFingerprint = true
					result.BinaryChanged = !matches
					if !matches {
						result.Error = "任务指向的二进制已变化，请重新安装：qmc schedule install"
					}
				}
			}
		}
	case *systemdBackend:
		timer := filepath.Join(systemdUnitDir(), systemdUnitName+".timer")
		if fileExists(timer) {
			result.Installed = true
			result.Triggers = readSystemdTriggers(timer)
			if code, _ := b.runner()("is-active", systemdUnitName+".timer"); code == 0 {
				result.Loaded = true
			}
			service := filepath.Join(systemdUnitDir(), systemdUnitName+".service")
			target := fingerprintTarget(cfg.ProjectDir)
			if fileExists(service) && executableFile(target) {
				if hasRecord, matches := checkBinaryFingerprint(service, target); hasRecord {
					result.HasFingerprint = true
					result.BinaryChanged = !matches
					if !matches {
						result.Error = "任务指向的二进制已变化，请重新安装：qmc schedule install"
					}
				}
			}
		}
	case *cronBackend:
		content, err := b.store().List()
		if err != nil {
			result.Error = "读取 crontab 失败"
			return result
		}
		_, _, result.Installed = cronBlockBounds(content)
		if !result.Installed {
			return result
		}
		result.Loaded = true
		result.Triggers = parseCronTriggers(content)
		if record := parseCronFingerprint(content); record != "" {
			target := fingerprintTarget(cfg.ProjectDir)
			result.HasFingerprint = true
			current, err := BinaryFingerprint(target)
			result.BinaryChanged = err != nil || current != record
			if result.BinaryChanged {
				result.Error = "任务指向的二进制已变化，请重新安装：qmc schedule install"
			}
		}
	case *schtasksBackend:
		code, _ := b.runner()("/Query", "/TN", taskLabel)
		result.Installed = code == 0
		result.Loaded = result.Installed
		if !result.Installed {
			return result
		}
		result.Triggers = b.readTriggers()
		target := fingerprintTarget(cfg.ProjectDir)
		if executableFile(target) {
			if hasRecord, matches := checkBinaryFingerprint(tempFingerprintPath(), target); hasRecord {
				result.HasFingerprint = true
				result.BinaryChanged = !matches
				if !matches {
					result.Error = "任务指向的二进制已变化，请重新安装：qmc schedule install"
				}
			}
		}
	default:
		result.Error = "未知定时任务后端"
	}
	if result.Error == "" && result.Installed {
		switch {
		case !result.Loaded:
			result.Error = "定时任务未加载"
		case len(result.Triggers) == 0:
			result.Error = "未读到触发时刻"
		}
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
