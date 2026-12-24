package taskid

import (
	"strings"
	"testing"
)

// 短名由标识派生；日志目录名是 CLI 自己的名字。
func TestNamesAreDerivedFromLabel(t *testing.T) {
	if Label != "com.qmc.cli" {
		t.Errorf("标识变了：%q", Label)
	}
	if !strings.HasPrefix(Label, "com.") {
		t.Errorf("标识该是反向域名形式：%q", Label)
	}
	derived := strings.NewReplacer(".", "-").Replace(strings.TrimPrefix(Label, "com."))
	if Short != derived {
		t.Errorf("短名 %q 该由标识 %q 派生出 %q", Short, Label, derived)
	}
	if LogDirName != ".com.qmc.cli" {
		t.Errorf("日志目录名 %q 该是 %q", LogDirName, ".com.qmc.cli")
	}
}

// 标识的中间一段是工具自己的名字，不该是个人或公司名。
func TestLabelHasNoPersonalPrefix(t *testing.T) {
	parts := strings.Split(Label, ".")
	if len(parts) != 3 {
		t.Fatalf("标识该是 com.<工具名>.<动作> 三段：%q", Label)
	}
	if parts[1] != "qmc" {
		t.Errorf("标识中间一段该是工具名 qmc，实际 %q", parts[1])
	}
	if parts[2] != "cli" {
		t.Errorf("标识最后一段该是 cli，实际 %q", parts[2])
	}
	for _, part := range parts {
		if part != strings.ToLower(part) {
			t.Errorf("标识段该全小写：%q", part)
		}
	}
}
