package config

import (
	"os"
	"path/filepath"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/taskid"
	"sort"
	"strconv"
	"strings"
)

type Config struct {
	values             map[string]string
	fileValues         map[string]string
	EnvFile            string
	ProjectDir         string
	LogDir             string
	TelegramToken      string
	TelegramChatID     string
	NotifyChannel      string
	FeishuWebhookURL   string
	FeishuSecret       string
	DingTalkWebhookURL string
	DingTalkSecret     string
	TianAPIKey         string
	MorningStart       string
	MorningEnd         string
	MorningDeadline    string
	MorningSlotEndHour int
	EveningStart       string
	EveningEnd         string
	ScheduleAt         string
	RandomStart        bool
	WindowLead         int
	LocationJitter     bool
	JitterRatio        float64
	PlaceName          string
	Token              string
	Phone              string
	Password           string
	OrgID              string
	OrgName            string
	OwnContactID       string
	AppID              string
	ClientID           string
	Referer            string
}

func Load() (*Config, error) {
	projectDir, envFile := resolvePaths()
	logDir := envOr("QMC_LOG_DIR", defaultLogDir())
	cfg, err := LoadFrom(envFile)
	if err != nil {
		return nil, err
	}
	cfg.ProjectDir = projectDir
	cfg.LogDir = logDir
	return cfg, nil
}

// resolvePaths 决定运行目录与 .env 的位置。
//
// 运行目录是程序所在目录 —— 定时任务从这里执行，缺了二进制就别装。
// .env 默认固定在 ~/.config/qmc/.env（Windows 是 C:\Users\<用户>\.config\qmc\.env），
// 不管在哪个目录敲 qmc 都是同一份文件。
//
// 两个环境变量能显式覆盖：
//
//	QMC_ENV_FILE    直接点名 .env 文件
//	QMC_PROJECT_DIR 指定运行目录，.env 默认跟着它走
func resolvePaths() (string, string) {
	projectDir := os.Getenv("QMC_PROJECT_DIR")
	projectDirSet := projectDir != ""
	if !projectDirSet {
		projectDir = resolveProjectDir()
	}
	if file := os.Getenv("QMC_ENV_FILE"); file != "" {
		return projectDir, file
	}
	if projectDirSet {
		return projectDir, filepath.Join(projectDir, ".env")
	}
	return projectDir, defaultEnvFile()
}

// LoadFrom 按 envFile 读取配置，测试与 CLI 都用这一个入口。
func LoadFrom(envFile string) (*Config, error) {
	logDir := defaultLogDir()
	fileValues, err := readEnvFile(envFile)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if fileValues == nil {
		fileValues = map[string]string{}
	}
	values := make(map[string]string, len(fileValues))
	for key, value := range fileValues {
		values[key] = value
	}
	for _, item := range os.Environ() {
		key, value, found := splitEnviron(item)
		if found {
			values[key] = value
		}
	}

	randomStart := envBool(values, "RANDOM_START_ENABLED", DefaultRandomStart)
	locationJitter := envBool(values, "QMC_LOCATION_JITTER", DefaultLocationJitter)
	// 通知渠道只认清单里的三个名字：写错了就在加载配置时直接报错，
	// 别等到签到那一刻才发现通知发不出去。
	notifyChannel, err := NormalizeNotifyChannel(values["NOTIFY_CHANNEL"])
	if err != nil {
		return nil, err
	}

	cfg := &Config{
		values:             values,
		fileValues:         fileValues,
		EnvFile:            envFile,
		ProjectDir:         filepath.Dir(envFile),
		LogDir:             logDir,
		TelegramToken:      values["TELEGRAM_BOT_TOKEN"],
		TelegramChatID:     values["TELEGRAM_CHAT_ID"],
		NotifyChannel:      notifyChannel,
		FeishuWebhookURL:   values["FEISHU_WEBHOOK_URL"],
		FeishuSecret:       values["FEISHU_SECRET"],
		DingTalkWebhookURL: values["DINGTALK_WEBHOOK_URL"],
		DingTalkSecret:     values["DINGTALK_SECRET"],
		TianAPIKey:         values["TIANAPI_KEY"],
		MorningStart:       envDefault(values, "MORNING_WINDOW_START", DefaultMorningStart),
		MorningEnd:         envDefault(values, "MORNING_WINDOW_END", DefaultMorningEnd),
		MorningDeadline:    envDefault(values, "MORNING_DEADLINE", DefaultMorningDeadline),
		MorningSlotEndHour: envInt(values, "MORNING_SLOT_END_HOUR", DefaultMorningSlotEndHour),
		EveningStart:       envDefault(values, "EVENING_WINDOW_START", DefaultEveningStart),
		EveningEnd:         envDefault(values, "EVENING_WINDOW_END", DefaultEveningEnd),
		ScheduleAt:         envDefault(values, "QMC_SCHEDULE_AT", ""),
		RandomStart:        randomStart,
		WindowLead:         envInt(values, "WINDOW_LEAD_SECONDS", DefaultWindowLead),
		LocationJitter:     locationJitter,
		PlaceName:          envDefault(values, "QMC_PLACE_NAME", ""),
		Token:              values["QMC_ATTENDANCE_TOKEN"],
		Phone:              values["QMC_PHONE"],
		Password:           values["QMC_PASSWORD"],
		OrgID:              values["QMC_ORG_ID"],
		OrgName:            values["QMC_ORG_NAME"],
		OwnContactID:       values["QMC_OWN_CONTACT_ID"],
		AppID:              envDefault(values, "QMC_APP_ID", api.AttendanceAppID),
		ClientID:           envDefault(values, "QMC_CLIENT_ID", api.AttendanceClientID),
		Referer:            values["QMC_ATTENDANCE_REFERER"],
	}
	cfg.JitterRatio = envFloat(values, "QMC_LOCATION_JITTER_RATIO", DefaultJitterRatio)
	return cfg, nil
}

func (c *Config) Get(key string) string { return c.values[key] }

func (c *Config) Set(key, value string) {
	if c.values == nil {
		c.values = map[string]string{}
	}
	if c.fileValues == nil {
		c.fileValues = map[string]string{}
	}
	c.values[key] = value
	c.fileValues[key] = value
}

// FileValue 返回 .env 文件里某个键的值；文件里没有这个键就返回 false。
// 只看文件、不看进程环境变量：configs 展示的是「文件里到底写了什么」。
func (c *Config) FileValue(key string) (string, bool) {
	value, ok := c.fileValues[key]
	return value, ok
}

// FileKeys 返回 .env 文件里出现过的全部键名，按字母序排。
func (c *Config) FileKeys() []string {
	return sortedKeys(c.fileValues)
}

// saveEnv 把改动写回 .env：保留原有注释与键顺序，已存在的键就地替换，
// 新键追加到末尾。只写回 .env 里出现过的键，进程环境变量不会污染文件。
// RemoveKey 从内存配置和 .env 文件里删除一个键。
// 文件里本来就没有这个键时静默成功。
func (c *Config) RemoveKey(key string) error {
	if c.fileValues == nil {
		c.fileValues = map[string]string{}
	}
	delete(c.fileValues, key)
	if c.values != nil {
		delete(c.values, key)
	}
	return c.SaveEnv()
}

// SaveEnv 把改动写回 .env：保留原有注释与键顺序，已存在的键就地替换。
func (c *Config) SaveEnv() error {
	if err := os.MkdirAll(filepath.Dir(c.EnvFile), 0o700); err != nil {
		return err
	}
	original := ""
	if data, err := os.ReadFile(c.EnvFile); err == nil {
		original = string(data)
	}
	lines := []string{}
	if original != "" {
		lines = strings.Split(strings.TrimSuffix(original, "\n"), "\n")
	}
	written := map[string]bool{}
	kept := []string{}
	for _, line := range lines {
		key, ok := envKeyOfLine(line)
		if !ok {
			kept = append(kept, line)
			continue
		}
		value, exists := c.fileValues[key]
		if !exists {
			continue
		}
		kept = append(kept, key+"="+formatEnvValue(value))
		written[key] = true
	}
	lines = kept
	pending := []string{}
	for _, key := range sortedKeys(c.fileValues) {
		if written[key] {
			continue
		}
		pending = append(pending, key+"="+formatEnvValue(c.fileValues[key]))
	}
	content := strings.Join(append(lines, pending...), "\n")
	content = strings.TrimRight(content, "\n") + "\n"
	if err := os.WriteFile(c.EnvFile, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Chmod(c.EnvFile, 0o600)
}

// envKeyOfLine 判断这一行是不是 KEY=... 形式的赋值，返回键名。
func envKeyOfLine(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	index := strings.Index(trimmed, "=")
	if index <= 0 {
		return "", false
	}
	key := strings.TrimSpace(trimmed[:index])
	for _, char := range key {
		if char != '_' && char != '.' && !(char >= 'a' && char <= 'z') &&
			!(char >= 'A' && char <= 'Z') && !(char >= '0' && char <= '9') {
			return "", false
		}
	}
	return key, true
}

// formatEnvValue 按 dotenv 语法输出一个值：含空格或 # 时加引号，
// 单引号里是字面量，双引号里会做变量展开，所以要转义 $。
func formatEnvValue(value string) string {
	if value == "" {
		return ""
	}
	if !strings.ContainsAny(value, " \t\r\n\"'#") {
		return value
	}
	if !strings.Contains(value, "'") {
		return "'" + value + "'"
	}
	escaped := strings.ReplaceAll(value, "\\", "\\\\")
	escaped = strings.ReplaceAll(escaped, "\"", "\\\"")
	escaped = strings.ReplaceAll(escaped, "$", "\\$")
	return "\"" + escaped + "\""
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func defaultLogDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(currentDir(), "logs")
	}
	return filepath.Join(home, taskid.LogDirName)
}

func currentDir() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	return dir
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envDefault(values map[string]string, key, fallback string) string {
	if value := values[key]; value != "" {
		return value
	}
	return fallback
}

func envInt(values map[string]string, key string, fallback int) int {
	if value := values[key]; value != "" {
		if number, err := strconv.Atoi(value); err == nil {
			return number
		}
	}
	return fallback
}

func envBool(values map[string]string, key string, fallback bool) bool {
	value := values[key]
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return value != "0"
	}
	return parsed
}

func envFloat(values map[string]string, key string, fallback float64) float64 {
	if value := values[key]; value != "" {
		if number, err := strconv.ParseFloat(value, 64); err == nil {
			return number
		}
	}
	return fallback
}

func splitEnviron(item string) (string, string, bool) {
	parts := strings.SplitN(item, "=", 2)
	if len(parts) != 2 {
		return item, "", false
	}
	return parts[0], parts[1], true
}

// SaveValue 更新一个配置项并立刻落盘。
func SaveValue(cfg *Config, key, value string) error {
	return UpdateFile(cfg, map[string]string{key: value})
}

// UpdateFile 批量更新配置并立刻落盘。
func UpdateFile(cfg *Config, updates map[string]string) error {
	for _, key := range sortedKeys(updates) {
		cfg.Set(key, updates[key])
	}
	return cfg.SaveEnv()
}
