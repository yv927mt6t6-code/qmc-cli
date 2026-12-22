//go:build darwin

package schedule

import (
	"qmc-attendance/internal/config"
	"testing"
)

// macOS 上的后端必须是 launchd。
func TestNewBackendPicksLaunchdOnDarwin(t *testing.T) {
	backend := newBackend(&config.Config{})
	if _, ok := backend.(*launchdBackend); !ok {
		t.Fatalf("macOS 上该用 launchd，实际 %T", backend)
	}
	if backend.Name() != "launchd" {
		t.Fatalf("后端名不对：%s", backend.Name())
	}
}
