package schedule

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBinaryFingerprintRoundTrip(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "qmc")
	if err := os.WriteFile(binary, []byte("fake binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "task")
	if err := SaveBinaryFingerprint(target, binary); err != nil {
		t.Fatal(err)
	}
	first, firstErr := BinaryFingerprint(binary)
	second, secondErr := BinaryFingerprint(binary)
	if firstErr != nil || secondErr != nil {
		t.Fatalf("指纹读取失败：%v/%v", firstErr, secondErr)
	}
	if first != second || first == "" {
		t.Fatalf("指纹不稳定：%q/%q", first, second)
	}
	if InstalledBinaryFingerprint(target) != first {
		t.Fatalf("指纹读回不匹配：%q/%q", InstalledBinaryFingerprint(target), first)
	}
	if err := os.WriteFile(binary, []byte("updated binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, matches := checkBinaryFingerprint(target, binary); matches {
		t.Fatal("二进制变化后指纹该不匹配")
	}
	if err := RemoveBinaryFingerprint(target); err != nil {
		t.Fatal(err)
	}
	if InstalledBinaryFingerprint(target) != "" {
		t.Fatal("卸载后不该留下指纹")
	}
}

func TestInstalledBinaryFingerprintIgnoresInvalidRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "task")
	if err := os.WriteFile(path+".sha256", []byte("not-a-fingerprint"), 0o600); err != nil {
		t.Fatal(err)
	}
	if InstalledBinaryFingerprint(path) != "" {
		t.Fatal("非法指纹应视为未记录")
	}
}

func TestCheckCommandReportsProblems(t *testing.T) {
	project := fakeRuntimeDir(t)
	fakeHome(t)
	cfg := testConfig(project)
	output := captureOutput(t, func() {
		if code := RunCheck(cfg); code != 1 {
			t.Errorf("未安装应返回 1，实际 %d", code)
		}
	})
	if !strings.Contains(output, "未安装") {
		t.Errorf("check 输出该说明未安装：%q", output)
	}
}
