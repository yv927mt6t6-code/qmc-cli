//go:build linux

package schedule

import (
	"qmc-attendance/internal/config"
	"testing"
)

// Linux 上有 systemd 就用 systemd timer，没有就退回 crontab。
func TestNewBackendPicksSystemdOrCronOnLinux(t *testing.T) {
	backend := newBackend(&config.Config{})
	if systemdAvailable() {
		if _, ok := backend.(*systemdBackend); !ok {
			t.Fatalf("有 systemd 时该用 systemd timer，实际 %T", backend)
		}
		return
	}
	if _, ok := backend.(*cronBackend); !ok {
		t.Fatalf("没有 systemd 时该退回 crontab，实际 %T", backend)
	}
}
