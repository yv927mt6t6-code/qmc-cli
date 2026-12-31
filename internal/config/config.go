package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/localguard"
	"qmc-attendance/internal/taskid"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	pending            map[string]string
	base               map[string]string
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
	// OAToken 是 OA（办公）子应用的 token，与考勤 token 分开存。
	// 程序不会自动写它：OA 凭据默认不落盘，需要复用时由用户自己填。
	OAToken      string
	Phone        string
	Password     string
	OrgID        string
	OrgName      string
	OwnContactID string
	AppID        string
	ClientID     string
	Referer      string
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
	return fromValues(envFile, logDir, effectiveValues(fileValues), fileValues)
}

func fromValues(envFile, logDir string, values, fileValues map[string]string) (*Config, error) {
	// 旧文件保留原值以便修复。运行参数按写入时相同的规则回退。
	for _, spec := range AllowedKeys {
		switch spec.Kind {
		case KindTime, KindTimeList, KindInt, KindFloat:
			if value := values[spec.Key]; value != "" && spec.ValidateValue(value) != nil {
				delete(values, spec.Key)
			}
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
		base:               maps.Clone(fileValues),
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
		OAToken:            values["QMC_OA_TOKEN"],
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

// Clone 复制配置及其内部映射，供长驻服务在独立副本上更新配置。
func (c *Config) Clone() *Config {
	next := *c
	next.pending = maps.Clone(c.pending)
	next.base = maps.Clone(c.base)
	next.values = maps.Clone(c.values)
	next.fileValues = maps.Clone(c.fileValues)
	return &next
}

func (c *Config) Set(key, value string) {
	if c.values == nil {
		c.values = map[string]string{}
	}
	if c.fileValues == nil {
		c.fileValues = map[string]string{}
	}
	if c.pending == nil {
		c.pending = map[string]string{}
	}
	c.pending[key] = value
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

func (c *Config) RemoveKey(key string) error {
	return c.Apply(nil, []string{key})
}

// SaveEnv 把改动写回 .env：保留原有注释与键顺序，已存在的键就地替换。
func (c *Config) SaveEnv() error { return c.Apply(nil, nil) }

func (c *Config) writeEnv(original string) error {
	var builder strings.Builder
	written := map[string]bool{}
	remaining := strings.ReplaceAll(original, "\r\n", "\n")
	for remaining != "" {
		statement := skipToStatement(remaining)
		builder.WriteString(remaining[:len(remaining)-len(statement)])
		if statement == "" {
			break
		}
		key, afterKey, ok, err := locateKey(statement)
		if err != nil {
			return errors.New("原配置格式错误，未写入")
		}
		_, afterValue, err := extractValue(afterKey, nil)
		if err != nil {
			return errors.New("原配置格式错误，未写入")
		}
		remaining = afterValue
		if !ok || key == "" {
			builder.WriteString(statement[:len(statement)-len(afterValue)])
			continue
		}
		if value, exists := c.fileValues[key]; exists {
			builder.WriteString(key + "=" + formatEnvValue(value))
			written[key] = true
		}
	}
	content := strings.TrimRight(builder.String(), "\n")
	for _, key := range sortedKeys(c.fileValues) {
		if !written[key] {
			if content != "" {
				content += "\n"
			}
			content += key + "=" + formatEnvValue(c.fileValues[key])
		}
	}
	content += "\n"
	values, err := parseEnv(content)
	if err != nil || !maps.Equal(values, c.fileValues) {
		return errors.New("配置无法无损保存，未写入")
	}
	temp, err := os.CreateTemp(filepath.Dir(c.EnvFile), ".env-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.WriteString(content)
	if writeErr == nil {
		writeErr = temp.Sync()
	}
	closeErr := temp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Chmod(temp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(temp.Name(), c.EnvFile)
}

// formatEnvValue 按 dotenv 语法输出一个值：含空格或 # 时加引号，
// 单引号里是字面量，双引号里会做变量展开，所以要转义 $。
func formatEnvValue(value string) string {
	if value == "" {
		return ""
	}
	if !strings.ContainsAny(value, " \t\r\n\"'#$") {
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
	value := strings.TrimSpace(values[key])
	if value == "" {
		return fallback
	}
	if parsed, ok := parseBoolValue(value); ok {
		return parsed
	}
	fmt.Fprintf(os.Stderr, "警告：配置项 %s 的开关值无效，已使用默认值 %t\n", key, fallback)
	return fallback
}

// parseBoolValue 供加载和校验开关配置时共同使用。
func parseBoolValue(value string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	}
	return false, false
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
	return cfg.Apply(updates, nil)
}

func (c *Config) Apply(updates map[string]string, remove []string) error {
	return c.apply(updates, remove, false)
}
func (c *Config) apply(updates map[string]string, remove []string, login bool) error {
	if c.EnvFile == "" {
		return errors.New("缺少配置文件路径")
	}
	path := c.EnvFile
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	} else if !os.IsNotExist(err) {
		return err
	}
	lock, err := localguard.Acquire(path+".lock", 5*time.Second)
	if err != nil {
		return err
	}
	defer lock.Close()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	file, err := parseEnv(string(data))
	if err != nil {
		return errors.New("原配置格式错误，未写入")
	}
	if login && !sameIdentity(c.base, file) {
		return errors.New("登录期间账号或凭据已更改，请重新操作")
	}
	changes := map[string]string{}
	maps.Copy(changes, c.pending)
	maps.Copy(changes, updates)
	for _, key := range remove {
		delete(changes, key)
	}
	if err := mergeIdentity(c.base, file, changes, updates, remove); err != nil {
		return err
	}
	for _, key := range remove {
		delete(file, key)
	}
	maps.Copy(file, changes)
	values := effectiveValues(file)
	if strings.TrimSpace(file["QMC_PHONE"]) != strings.TrimSpace(c.base["QMC_PHONE"]) {
		delete(values, "QMC_OA_TOKEN")
	}
	maps.Copy(values, changes)
	next, err := fromValues(path, c.LogDir, values, file)
	if err != nil {
		return err
	}
	if err := next.writeEnv(string(data)); err != nil {
		return err
	}
	next.EnvFile = c.EnvFile
	next.ProjectDir = c.ProjectDir
	*c = *next
	return nil
}
