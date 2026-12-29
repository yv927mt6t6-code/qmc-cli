//go:build linux

package schedule

import (
	"os"
	"os/exec"
	"path/filepath"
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

func TestVerifySystemdUnits(t *testing.T) {
	if os.Getenv("QMC_VERIFY_SYSTEMD") != "1" {
		t.Skip("CI 在 Linux 中显式启用 systemd-analyze 校验")
	}
	project := fakeRuntimeDir(t)
	service := filepath.Join(project, systemdUnitName+".service")
	timer := filepath.Join(project, systemdUnitName+".timer")
	if err := os.WriteFile(service, []byte(buildSystemdService(project, project)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(timer, []byte(buildSystemdTimer(triggerTimes(testConfig(project), nil))), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "systemd-analyze", "verify", service, timer).CombinedOutput(); err != nil {
		t.Fatalf("systemd-analyze verify 失败 %v\n%s", err, out)
	}
}
