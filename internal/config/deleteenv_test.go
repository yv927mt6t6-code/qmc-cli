package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoveKeyDeletesLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	initial := "QMC_PHONE=13800000000\nQMC_PASSWORD=secret\nQMC_ORG_ID=1982\n"
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.RemoveKey("QMC_PASSWORD"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "QMC_PASSWORD=") {
		t.Fatalf("清除后的键还在文件里：%s", data)
	}
	if _, exists := cfg.FileValue("QMC_PASSWORD"); exists {
		t.Fatal("内存里还保留了已清除的键")
	}
	if _, exists := cfg.FileValue("QMC_PHONE"); !exists {
		t.Fatal("不该误删其它键")
	}
}
