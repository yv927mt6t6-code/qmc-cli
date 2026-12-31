package config

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// 清单里不能有重名的键，否则 --set 到底改哪个说不清。
func TestAllowedKeysAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, spec := range AllowedKeys {
		if seen[spec.Key] {
			t.Errorf("清单里 %s 重复了", spec.Key)
		}
		seen[spec.Key] = true
	}
}

// 程序会读的每一个配置项都要登记在清单里，
// 否则 qmc configs 展示不出来、--set 也不让改。
func TestEveryReadKeyIsRegistered(t *testing.T) {
	read := []string{
		"QMC_PHONE", "QMC_PASSWORD", "QMC_ATTENDANCE_TOKEN", "QMC_ATTENDANCE_REFERER",
		"QMC_ORG_ID",
		"QMC_ORG_NAME",
		"QMC_PLACE_NAME", "QMC_LOCATION_JITTER", "QMC_LOCATION_JITTER_RATIO",
		"TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID", "NOTIFY_CHANNEL",
		"FEISHU_WEBHOOK_URL", "FEISHU_SECRET",
		"DINGTALK_WEBHOOK_URL", "DINGTALK_SECRET", "TIANAPI_KEY",
		"MORNING_WINDOW_START", "MORNING_WINDOW_END", "MORNING_DEADLINE", "MORNING_SLOT_END_HOUR",
		"EVENING_WINDOW_START", "EVENING_WINDOW_END",
		"QMC_SCHEDULE_AT",
		"RANDOM_START_ENABLED", "WINDOW_LEAD_SECONDS",
		"QMC_APP_ID", "QMC_CLIENT_ID",
	}
	for _, key := range read {
		if _, ok := FindKey(key); !ok {
			t.Errorf("%s 是程序会读的，但没登记在清单里", key)
		}
	}
}

// 找配置项时不区分大小写，返回的是清单里的规范名字。
func TestFindKeyIgnoresCase(t *testing.T) {
	spec, ok := FindKey("qmc_place_name")
	if !ok || spec.Key != "QMC_PLACE_NAME" {
		t.Errorf("该找到 QMC_PLACE_NAME，实际 %v / %v", spec.Key, ok)
	}
	if _, ok := FindKey("QMC_NOT_A_KEY"); ok {
		t.Error("不存在的配置项不该被找到")
	}
}

// 组织 id 是登录后由服务端下发的，程序里不该有内置默认值。
func TestOrgIDHasNoBuiltinDefault(t *testing.T) {
	spec, ok := FindKey("QMC_ORG_ID")
	if !ok {
		t.Fatal("清单里少了 QMC_ORG_ID")
	}
	if spec.Default != nil {
		t.Errorf("QMC_ORG_ID 不该有内置默认值，实际 %v", spec.Default)
	}
	if spec.DefaultText() != "" {
		t.Errorf("QMC_ORG_ID 的默认值展示该是空串，实际 %q", spec.DefaultText())
	}
}

// 值的类型要校验对，不然 .env 里写错了要等到签到时才发现。
func TestValidateValue(t *testing.T) {
	cases := []struct {
		key   string
		value string
		valid bool
	}{
		{"QMC_LOCATION_JITTER", "0", true},
		{"QMC_LOCATION_JITTER", "true", true},
		{"QMC_LOCATION_JITTER", "关掉", false},
		{"QMC_LOCATION_JITTER_RATIO", "0.5", true},
		{"QMC_LOCATION_JITTER_RATIO", "一半", false},
		{"WINDOW_LEAD_SECONDS", "600", true},
		{"WINDOW_LEAD_SECONDS", "六百", false},
		{"MORNING_WINDOW_END", "08:20", true},
		{"MORNING_WINDOW_END", "08:20:30", true},
		{"MORNING_WINDOW_END", "25:99", false},
		{"QMC_SCHEDULE_AT", "08:15,19:20", true},
		{"QMC_SCHEDULE_AT", "08:15", false},
		{"QMC_SCHEDULE_AT", "08:15,25:00", false},
		{"QMC_SCHEDULE_AT", "08:15,,19:20", false},
		{"QMC_PLACE_NAME", "示例园区", true},
		{"NOTIFY_CHANNEL", "telegram", true},
		{"NOTIFY_CHANNEL", "FEISHU", true},
		{"NOTIFY_CHANNEL", "DingTalk", true},
		{"NOTIFY_CHANNEL", "飞书", false},
	}
	for _, item := range cases {
		spec, ok := FindKey(item.key)
		if !ok {
			t.Fatalf("清单里少了 %s", item.key)
		}
		err := spec.ValidateValue(item.value)
		if item.valid && err != nil {
			t.Errorf("%s=%s 该合法：%v", item.key, item.value, err)
		}
		if !item.valid && err == nil {
			t.Errorf("%s=%s 该被拒掉", item.key, item.value)
		}
	}
}

// 枚举项忽略大小写校验，加载时规整成小写；写错渠道名要报错，不能当成没写。
func TestNotifyChannelValidationAndLoad(t *testing.T) {
	spec, ok := FindKey("NOTIFY_CHANNEL")
	if !ok {
		t.Fatal("清单里少了 NOTIFY_CHANNEL")
	}
	if spec.Secret {
		t.Error("NOTIFY_CHANNEL 不是敏感项，不该打码")
	}
	for _, value := range []string{"Telegram", "Feishu", "DingTalk"} {
		if err := spec.ValidateValue(value); err != nil {
			t.Errorf("%s 该合法：%v", value, err)
		}
	}
	if err := spec.ValidateValue("飞书"); err == nil {
		t.Error("不存在的渠道名该被拒掉")
	}

	envFile := filepath.Join(t.TempDir(), ".env")
	cfg, err := LoadFrom(envFile)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.NotifyChannel != DefaultNotifyChannel {
		t.Errorf("没写渠道时该用默认值 %q，实际 %q", DefaultNotifyChannel, cfg.NotifyChannel)
	}

	cfg.Set("NOTIFY_CHANNEL", "Feishu")
	cfg, err = LoadFrom(writeTempEnv(t, "NOTIFY_CHANNEL=Feishu"))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.NotifyChannel != "feishu" {
		t.Errorf("渠道名该规整成小写，实际 %q", cfg.NotifyChannel)
	}
}

// writeTempEnv 把一行 KEY=VALUE 写进临时 .env，返回文件路径。
func writeTempEnv(t *testing.T, content string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// 默认值只有一处：清单里登记的默认值，跟程序实际用的完全一致。
func TestRegistryDefaultsMatchConfigDefaults(t *testing.T) {
	for _, key := range []string{
		"MORNING_WINDOW_START", "MORNING_WINDOW_END", "MORNING_DEADLINE",
		"EVENING_WINDOW_START", "EVENING_WINDOW_END", "MORNING_SLOT_END_HOUR",
		"WINDOW_LEAD_SECONDS", "RANDOM_START_ENABLED", "QMC_LOCATION_JITTER",
		"QMC_LOCATION_JITTER_RATIO",
	} {
		t.Setenv(key, "")
	}
	cfg, err := LoadFrom(filepath.Join(t.TempDir(), ".env"))
	if err != nil {
		t.Fatalf("loadConfigFrom: %v", err)
	}
	cases := []struct {
		key   string
		value string
	}{
		{"MORNING_WINDOW_START", cfg.MorningStart},
		{"MORNING_WINDOW_END", cfg.MorningEnd},
		{"MORNING_DEADLINE", cfg.MorningDeadline},
		{"EVENING_WINDOW_START", cfg.EveningStart},
		{"EVENING_WINDOW_END", cfg.EveningEnd},
		{"MORNING_SLOT_END_HOUR", strconv.Itoa(cfg.MorningSlotEndHour)},
		{"WINDOW_LEAD_SECONDS", strconv.Itoa(cfg.WindowLead)},
		{"RANDOM_START_ENABLED", boolText(cfg.RandomStart)},
		{"QMC_LOCATION_JITTER", boolText(cfg.LocationJitter)},
		{"QMC_LOCATION_JITTER_RATIO", strconv.FormatFloat(cfg.JitterRatio, 'g', -1, 64)},
	}
	for _, item := range cases {
		spec, ok := FindKey(item.key)
		if !ok {
			t.Fatalf("清单里少了 %s", item.key)
		}
		if spec.DefaultText() != item.value {
			t.Errorf("%s 登记的默认值是 %q，程序用的是 %q", item.key, spec.DefaultText(), item.value)
		}
	}
}

// 布尔默认值展示成 1/0，跟 .env 里写的一样。
func TestDefaultText(t *testing.T) {
	cases := []struct {
		value any
		want  string
	}{
		{nil, ""},
		{true, "1"},
		{false, "0"},
		{"08:05", "08:05"},
		{600, "600"},
		{0.75, "0.75"},
	}
	for _, item := range cases {
		spec := KeySpec{Default: item.value}
		if got := spec.DefaultText(); got != item.want {
			t.Errorf("默认值 %v 该显示成 %q，实际 %q", item.value, item.want, got)
		}
	}
}

// boolText 把布尔值转成 1/0，跟 DefaultText 的展示口径一致。
func boolText(value bool) string {
	if value {
		return "1"
	}
	return "0"
}
