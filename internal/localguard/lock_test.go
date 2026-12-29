//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly || windows

package localguard

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestAcquireAcrossProcesses(t *testing.T) {
	if path := os.Getenv("QMC_TEST_GUARD_PATH"); path != "" {
		if os.Getenv("QMC_TEST_GUARD_BUSY") == "yes" {
			for _, wait := range []time.Duration{0, 25 * time.Millisecond} {
				file, err := Acquire(path, wait)
				if file != nil || !errors.Is(err, ErrBusy) {
					t.Fatalf("竞争时应返回 ErrBusy，实际 %v", err)
				}
			}
			return
		}
		file, err := Acquire(path, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "example.lock")
	file, err := Acquire(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if file != nil {
			file.Close()
		}
	})
	probe := func(target, busy string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAcquireAcrossProcesses$")
		cmd.Env = append(os.Environ(), "QMC_TEST_GUARD_PATH="+target, "QMC_TEST_GUARD_BUSY="+busy)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("子进程检查失败 %v，输出 %s", err, output)
		}
	}
	if other, err := Acquire(path, 0); other != nil || !errors.Is(err, ErrBusy) {
		t.Fatal("同进程的另一文件描述符也必须互斥")
	}
	probe(path, "yes")
	probe(filepath.Join(dir, "independent.lock"), "no")
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	file = nil
	probe(path, "no")
}

func TestAcquireInvalidPath(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{dir, filepath.Join(dir, "block", "example.lock")} {
		if path != dir {
			if err := os.WriteFile(filepath.Dir(path), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if file, err := Acquire(path, 0); file != nil || err == nil || errors.Is(err, ErrBusy) {
			t.Fatalf("应区分文件系统错误和锁冲突，实际 %v", err)
		}
	}
}
