package config

import (
	"os"
	"strings"
	"testing"
)

func TestLoadBoolSettingsMatchesValidation(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"1", true}, {"0", false},
		{"true", true}, {"false", false},
		{"yes", true}, {"no", false},
		{"on", true}, {"off", false},
		{" YES ", true}, {" Off ", false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			var contents strings.Builder
			for _, key := range []string{"RANDOM_START_ENABLED", "QMC_LOCATION_JITTER"} {
				spec, ok := FindKey(key)
				if !ok || spec.ValidateValue(tc.value) != nil {
					t.Fatalf("%s 应接受 %q", key, tc.value)
				}
				contents.WriteString(key + "='" + tc.value + "'\n")
			}
			cfg, err := LoadFrom(writeTempEnv(t, contents.String()))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.RandomStart != tc.want || cfg.LocationJitter != tc.want {
				t.Fatalf("期望两个开关均为 %t，实际为 %t 和 %t", tc.want, cfg.RandomStart, cfg.LocationJitter)
			}
		})
	}
}

func TestInvalidBoolUsesDefaultAndWarnsWithoutValue(t *testing.T) {
	warnings, err := os.CreateTemp(t.TempDir(), "warnings")
	if err != nil {
		t.Fatal(err)
	}
	defer warnings.Close()
	original := os.Stderr
	os.Stderr = warnings
	defer func() { os.Stderr = original }()

	const bad = "示例无效值"
	cfg, err := LoadFrom(writeTempEnv(t, "RANDOM_START_ENABLED="+bad+"\nQMC_LOCATION_JITTER="+bad+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RandomStart != DefaultRandomStart || cfg.LocationJitter != DefaultLocationJitter {
		t.Fatal("非法开关应回退到各自的默认值")
	}
	// 两个内置默认值当前都为 true，单独覆盖默认关闭的情况。
	if envBool(map[string]string{"TEST": bad}, "TEST", false) {
		t.Fatal("非法值不应强制开启")
	}
	data, err := os.ReadFile(warnings.Name())
	if err != nil {
		t.Fatal(err)
	}
	output := string(data)
	if !strings.Contains(output, "RANDOM_START_ENABLED") || !strings.Contains(output, "QMC_LOCATION_JITTER") || strings.Contains(output, bad) {
		t.Fatal("告警应指出无效开关的键名并省略原值")
	}
}
