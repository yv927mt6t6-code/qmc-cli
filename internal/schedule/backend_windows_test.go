//go:build windows

package schedule

import (
	"qmc-attendance/internal/config"
	"testing"
)

// Windows 上的后端必须是任务计划程序。
func TestNewBackendPicksSchtasksOnWindows(t *testing.T) {
	backend := newBackend(&config.Config{})
	if _, ok := backend.(*schtasksBackend); !ok {
		t.Fatalf("Windows 上该用任务计划程序，实际 %T", backend)
	}
	if backend.Name() != "任务计划程序" {
		t.Fatalf("后端名不对：%s", backend.Name())
	}
}
