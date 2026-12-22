package cli

import (
	"fmt"
	"qmc-attendance/internal/config"
	"strings"
	"unicode"
)

// configLabelWidth 是「键（说明）」这一列的显示宽度，中文算两格。
const configLabelWidth = 52

// configValueWidth 是「值」这一列的显示宽度。
const configValueWidth = 20

// RunConfigs 展示 .env 里的配置项，或用 --set 更新其中的值。
// 清单在 internal/config 的 AllowedKeys 里：清单里有但 .env 里没写的，值留空。
func RunConfigs(cfg *config.Config, options Options, args []string) int {
	if len(args) > 0 {
		fmt.Printf("多余的参数：%s\n", strings.Join(args, " "))
		return 2
	}
	if len(options.Sets) > 0 {
		return setConfigs(cfg, options.Sets)
	}
	return showConfigs(cfg, options)
}

// showConfigs 按清单列出所有允许的配置项，以及 .env 里实际写的值。
func showConfigs(cfg *config.Config, options Options) int {
	if options.JSONOut {
		printJSON(configsJSON(cfg, options))
		return 0
	}
	fmt.Printf("配置文件：%s\n", cfg.EnvFile)
	group := ""
	for _, spec := range config.AllowedKeys {
		if spec.Group != group {
			group = spec.Group
			fmt.Printf("\n%s：\n", group)
		}
		fmt.Println(configLine(spec.Key, spec.Description, fileValueOf(cfg, spec, options), spec.DefaultText()))
	}
	if extra := extraKeys(cfg); len(extra) > 0 {
		fmt.Println("\n不在清单里的配置项（可能是历史残留，程序不读它们）：")
		for _, item := range extra {
			value, _ := cfg.FileValue(item)
			if !options.ShowSecrets {
				value = config.MaskedValue
			}
			fmt.Println(configLine(item, "", value, ""))
		}
	}
	fmt.Println("\n改配置：qmc configs --set KEY=VALUE（敏感项默认打码，加 --show-secrets 看明文）")
	return 0
}

// setConfigs 按 --set 的内容更新 .env。
// 先把所有值校验一遍，再一次性写回，避免写了一半才发现有一项不合法。
func setConfigs(cfg *config.Config, items []string) int {
	type change struct {
		key    string
		value  string
		secret bool
	}
	changes := []change{}
	for _, item := range items {
		key, value, found := strings.Cut(item, "=")
		if !found {
			fmt.Printf("参数写法不对：--set %s，应该写成 --set KEY=VALUE\n", item)
			return 2
		}
		spec, ok := config.FindKey(key)
		if !ok {
			fmt.Printf("未知的配置项：%s\n", key)
			fmt.Println("可用的配置项见 qmc configs")
			return 2
		}
		if err := spec.ValidateValue(value); err != nil {
			fmt.Printf("%s 的值不合法：%v\n", spec.Key, err)
			return 2
		}
		changes = append(changes, change{key: spec.Key, value: value, secret: spec.Secret})
	}
	updates := map[string]string{}
	for _, item := range changes {
		updates[item.key] = item.value
	}
	if err := config.UpdateFile(cfg, updates); err != nil {
		fmt.Printf("写入 .env 失败: %v\n", err)
		return 1
	}
	for _, item := range changes {
		if item.secret {
			fmt.Printf("已更新 %s（值不回显），已写进 %s\n", item.key, cfg.EnvFile)
			continue
		}
		fmt.Printf("已更新 %s = %s，已写进 %s\n", item.key, item.value, cfg.EnvFile)
	}
	return 0
}

// configsJSON 是 --json 时的输出结构。
func configsJSON(cfg *config.Config, options Options) map[string]any {
	items := []map[string]any{}
	for _, spec := range config.AllowedKeys {
		value, ok := cfg.FileValue(spec.Key)
		if spec.Secret && value != "" && !options.ShowSecrets {
			value = config.MaskedValue
		}
		items = append(items, map[string]any{
			"key":         spec.Key,
			"group":       spec.Group,
			"description": spec.Description,
			"secret":      spec.Secret,
			"set":         ok,
			"value":       value,
			"default":     spec.DefaultText(),
		})
	}
	return map[string]any{
		"env_file": cfg.EnvFile,
		"items":    items,
	}
}

// extraKeys 找出 .env 里写了、但不在清单里的键。
func extraKeys(cfg *config.Config) []string {
	extra := []string{}
	for _, key := range cfg.FileKeys() {
		if _, ok := config.FindKey(key); !ok {
			extra = append(extra, key)
		}
	}
	return extra
}

// fileValueOf 取 .env 里的值；敏感项没开 --show-secrets 时打码。
func fileValueOf(cfg *config.Config, spec config.KeySpec, options Options) string {
	value, _ := cfg.FileValue(spec.Key)
	if spec.Secret && value != "" && !options.ShowSecrets {
		return config.MaskedValue
	}
	return value
}

// configLine 拼一行「键（说明） 值 默认值」：
// 键列按显示宽度对齐（中文算两格），值留空时行尾就是空的。
func configLine(key, description, value, defaultText string) string {
	label := key
	if description != "" {
		label = key + "（" + description + "）"
	}
	line := fmt.Sprintf("  %s %s", padDisplay(label, configLabelWidth), padDisplay(value, configValueWidth))
	if defaultText != "" {
		line += " 默认 " + defaultText
	}
	return strings.TrimRight(line, " ")
}

// padDisplay 按显示宽度补齐：中文与全角符号算两格，其余算一格。
func padDisplay(text string, width int) string {
	used := 0
	for _, char := range text {
		used += displayWidth(char)
	}
	if used >= width {
		return text
	}
	return text + strings.Repeat(" ", width-used)
}

// displayWidth 返回一个字符占几列。
func displayWidth(char rune) int {
	if unicode.Is(unicode.Han, char) {
		return 2
	}
	if unicode.In(char, unicode.Hiragana, unicode.Katakana) {
		return 2
	}
	if char >= 0xFF01 && char <= 0xFF60 {
		return 2
	}
	if char >= 0x3000 && char <= 0x303F {
		return 2
	}
	return 1
}
