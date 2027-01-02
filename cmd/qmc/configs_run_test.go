package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"qmc-attendance/internal/config"
)

func TestRunConfigsSetWritesAllValues(t *testing.T) {
	emptyEnv(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var code int
	out, diag := captureBoth(t, func() {
		code = run([]string{"configs",
			"--set", "QMC_PLACE_NAME", "示例园区=A",
			"--set", "WINDOW_LEAD_SECONDS=45",
			"--set=RANDOM_START_ENABLED=0",
		})
	})
	if code != 0 || diag != "" {
		t.Fatalf("配置更新失败，退出码 %d，输出 %q %q", code, out, diag)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"QMC_PLACE_NAME":       "示例园区=A",
		"WINDOW_LEAD_SECONDS":  "45",
		"RANDOM_START_ENABLED": "0",
	} {
		if got, ok := cfg.FileValue(key); !ok || got != want {
			t.Errorf("%s 重新加载后为 %q，应为 %q", key, got, want)
		}
	}
}

func TestRunConfigsSetRejectsInvalidBatch(t *testing.T) {
	emptyEnv(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := os.Getenv("QMC_ENV_FILE")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{"缺键和值", nil, "--set"},
		{"缺值", []string{"QMC_PLACE_NAME"}, "KEY=VALUE"},
		{"不能吞掉后续开关", []string{"QMC_PLACE_NAME", "--json"}, "KEY=VALUE"},
		{"多余值", []string{"QMC_PLACE_NAME", "示例园区", "第二个值"}, "多余的参数"},
		{"未知键", []string{"UNKNOWN_OPTION=1"}, "未知的配置项"},
		{"后项非法", []string{"QMC_PLACE_NAME", "示例园区", "--set", "WINDOW_LEAD_SECONDS", "-1"}, "值不合法"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var code int
			out, diag := captureBoth(t, func() { code = run(append([]string{"configs", "--set"}, test.args...)) })
			if code != 2 || !strings.Contains(out+diag, test.want) {
				t.Errorf("应返回 2 并提示 %q，实际 %d，输出 %q %q", test.want, code, out, diag)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(after, before) {
				t.Fatal("参数有误时不应改写配置文件")
			}
		})
	}
}
