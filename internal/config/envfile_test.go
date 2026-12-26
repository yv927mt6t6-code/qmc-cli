package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// .env 文件级的读写闭环：程序保存新 token 时会重写整个文件，
// 重写后的内容必须还能被自己读回来，值不能变、权限不能松。

// envFileTemplate 是测试用的 .env 内容，格式和真实文件一致。
const envFileTemplate = `# 注释
QMC_PHONE=13800000000
QMC_PLACE_NAME=示例园区
MORNING_WINDOW_START=08:05
QMC_TICKET=ST-123-ABC
`

// writeEnvFile 在临时目录里造一个 .env。
func writeEnvFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写 .env：%v", err)
	}
	return path
}

func TestEnvFileRoundTrip(t *testing.T) {
	path := writeEnvFile(t, envFileTemplate)
	cfg, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("读取：%v", err)
	}
	if cfg.Get("QMC_TICKET") != "ST-123-ABC" {
		t.Fatalf("QMC_TICKET = %q", cfg.Get("QMC_TICKET"))
	}

	// 覆盖 formatEnvValue 的各个分支：裸值、单引号、双引号。
	cfg.Set("QMC_TICKET", "带 空格 的值")
	cfg.Set("QMC_PHONE", "带'单引号")
	cfg.Set("QMC_PLACE_NAME", "带\"双引号\"和$变量")
	if err := cfg.SaveEnv(); err != nil {
		t.Fatalf("写回：%v", err)
	}

	again, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("重读：%v", err)
	}
	for _, key := range []string{"QMC_TICKET", "QMC_PHONE", "QMC_PLACE_NAME", "MORNING_WINDOW_START"} {
		want := cfg.Get(key)
		if got := again.Get(key); got != want {
			t.Errorf("%s 重读后 = %q，want %q", key, got, want)
		}
	}
}

func TestEnvFileKeepsPermissions(t *testing.T) {
	path := writeEnvFile(t, envFileTemplate)
	cfg, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("读取：%v", err)
	}
	cfg.Set("QMC_TICKET", "ST-999-XYZ")
	if err := cfg.SaveEnv(); err != nil {
		t.Fatalf("写回：%v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat：%v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("权限应该是 600，实际 %o", info.Mode().Perm())
	}
}

func TestEnvFileSaveIsIdempotent(t *testing.T) {
	path := writeEnvFile(t, envFileTemplate)
	cfg, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("读取：%v", err)
	}
	cfg.Set("QMC_TICKET", "ST-123-ABC")
	if err := cfg.SaveEnv(); err != nil {
		t.Fatalf("写回：%v", err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取文件：%v", err)
	}
	if err := cfg.SaveEnv(); err != nil {
		t.Fatalf("二次写回：%v", err)
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取文件：%v", err)
	}
	if string(first) != string(second) {
		t.Fatalf("二次写回不幂等：\n%s\n---\n%s", first, second)
	}
}

func TestEnvFileKeepsCommentsAndOrder(t *testing.T) {
	path := writeEnvFile(t, envFileTemplate)
	cfg, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("读取：%v", err)
	}
	cfg.Set("QMC_PLACE_NAME", "示例园区")
	if err := cfg.SaveEnv(); err != nil {
		t.Fatalf("写回：%v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取文件：%v", err)
	}
	text := string(content)
	if !strings.Contains(text, "# 注释") {
		t.Errorf("注释丢了：\n%s", text)
	}
	if strings.Index(text, "QMC_PHONE") > strings.Index(text, "QMC_PLACE_NAME") {
		t.Errorf("键顺序变了：\n%s", text)
	}
}

// 新键按字典序追加，避免 map 遍历导致每次保存顺序不稳定。
func TestEnvFileAppendsKeysSorted(t *testing.T) {
	path := writeEnvFile(t, envFileTemplate)
	cfg, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("读取：%v", err)
	}
	if err := UpdateFile(cfg, map[string]string{
		"Z_FIRST":  "first",
		"A_SECOND": "second",
	}); err != nil {
		t.Fatalf("写回：%v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取文件：%v", err)
	}
	text := string(data)
	first := strings.Index(text, "A_SECOND")
	second := strings.Index(text, "Z_FIRST")
	if first < 0 || second < 0 || first > second {
		t.Fatalf("新键该按字典序追加：\n%s", text)
	}
}

func TestSaveMultilineAndExport(test *testing.T) {
	path := writeEnvFile(test, "# demo\nexport QMC_PASSWORD='line one\nline two'\nQMC_PHONE: 13800000000\n")
	cfg, err := LoadFrom(path)
	if err != nil {
		test.Fatal(err)
	}
	if err := cfg.Apply(map[string]string{"QMC_PASSWORD": "new\nvalue"}, []string{"QMC_PHONE"}); err != nil {
		test.Fatal(err)
	}
	values, err := readEnvFile(path)
	if err != nil || values["QMC_PASSWORD"] != "new\nvalue" || len(values) != 1 {
		test.Fatal("多行配置更新或删除失败")
	}
}

func TestStaleConfigMerge(test *testing.T) {
	path := writeEnvFile(test, "KEEP=one\nREMOVE=two\n")
	first, err := LoadFrom(path)
	if err != nil {
		test.Fatal(err)
	}
	second, err := LoadFrom(path)
	if err != nil {
		test.Fatal(err)
	}
	first.Set("NEW", "staged")
	if err := second.Apply(map[string]string{"KEEP": "latest", "OTHER": "batch"}, []string{"REMOVE"}); err != nil {
		test.Fatal(err)
	}
	if err := first.SaveEnv(); err != nil {
		test.Fatal(err)
	}
	values, err := readEnvFile(path)
	if err != nil || len(values) != 3 || values["KEEP"] != "latest" || values["NEW"] != "staged" || values["OTHER"] != "batch" {
		test.Fatal("并发更新丢失或删除项复活")
	}
}
