package config

import (
	"strings"
	"testing"

	"github.com/joho/godotenv"
)

func TestParseEnvRejectsInvalidKey(t *testing.T) {
	if _, err := parseEnv("QMC-PHONE=123\n"); err == nil {
		t.Fatal("非法键名应该报错")
	}
	if _, err := godotenv.Unmarshal("QMC-PHONE=123\n"); err == nil {
		t.Fatal("godotenv 也应该报错")
	}
}

func TestParseEnvSkipsLineWithoutAssignment(t *testing.T) {
	// godotenv 会把这种行当成空键存起来；我们直接跳过。
	got, err := parseEnv("KEY=value\nnot an assignment")
	if err != nil {
		t.Fatalf("parseEnv: %v", err)
	}
	if got["KEY"] != "value" {
		t.Fatalf("parseEnv[KEY] = %q, want value", got["KEY"])
	}
	if len(got) != 1 {
		t.Fatalf("parseEnv 应该只保留一个键，实际 %v", got)
	}
}

func TestParseEnvRejectsNonASCIIKey(t *testing.T) {
	// 键名只允许 ASCII：和 godotenv 一致。
	if _, err := parseEnv("这行=值\n"); err == nil {
		t.Fatal("非 ASCII 键名应该报错")
	}
	if _, err := godotenv.Unmarshal("这行=值\n"); err == nil {
		t.Fatal("godotenv 也应该报错")
	}
}

func TestParseEnvRoundTripsSaveEnv(t *testing.T) {
	// SaveEnv 写出的内容必须能被自己的解析器读回来。
	values := map[string]string{
		"PLAIN":       "value",
		"WITH_SPACE":  "有 空格",
		"WITH_HASH":   "有#号",
		"WITH_QUOTE":  "有'单引号",
		"WITH_DOUBLE": `有"双引号"`,
		"EMPTY":       "",
	}
	for key, value := range values {
		content := key + "=" + formatEnvValue(value) + "\n"
		parsed, err := parseEnv(content)
		if err != nil {
			t.Fatalf("parseEnv(%q): %v", content, err)
		}
		if parsed[key] != value {
			t.Errorf("parseEnv(%q)[%q] = %q, want %q", content, key, parsed[key], value)
		}
	}
}

func TestParseEnvErrorDoesNotLeakValues(t *testing.T) {
	// 报错里不能带出 .env 的内容：日志会把报错写进 ~/.com.qmc.auto-sign/sign.log，
	// 里面可能是 CAS 票据、考勤 token 这种长期有效的凭据。
	cases := []string{
		"QMC-TOKEN=super-secret-cas-ticket\n",
		"QMC_ATTENDANCE_TOKEN=\"unclosed-secret-token\n",
		"QMC_ATTENDANCE_TOKEN='unclosed-secret-token\n",
		"QMC_PHONE=ok\nQMC-TICKET=secret-ticket-value\n",
	}
	for _, content := range cases {
		_, err := parseEnv(content)
		if err == nil {
			t.Fatalf("parseEnv(%q) 应该报错", content)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("错误信息泄露了内容：%v", err)
		}
	}
}

func TestReadEnvFileErrorDoesNotLeakValues(t *testing.T) {
	path := writeEnvFile(t, "QMC-TOKEN=super-secret-cas-ticket\n")
	_, err := readEnvFile(path)
	if err == nil {
		t.Fatal("应该报错")
	}
	if strings.Contains(err.Error(), "super-secret") {
		t.Errorf("错误信息泄露了内容：%v", err)
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("错误信息里应该有文件路径，便于定位：%v", err)
	}
}

// TestParseEnvEdgeCases 把一批容易出岔子的输入的**期望结果**钉死。
// 差分测试（dotenv_diff_test.go）保证「跟 godotenv 一致」，
// 这里保证「结果就是这些」，即使基准库升级也不跟着漂。
func TestParseEnvEdgeCases(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    map[string]string
		wantErr bool
	}{
		{name: "UTF-8 BOM 打头", content: "\ufeffKEY=value\n", wantErr: true},
		{name: "整份只有 BOM", content: "\ufeff", wantErr: true},
		{name: "export 前有空白", content: "  export KEY=value\n", want: map[string]string{"KEY": "value"}},
		{name: "export 叠 export", content: "export export KEY=value\n", want: map[string]string{"export KEY": "value"}},
		{name: "冒号分隔", content: "KEY:value\n", want: map[string]string{"KEY": "value"}},
		{name: "冒号分隔带空格", content: "KEY: value\n", want: map[string]string{"KEY": "value"}},
		{name: "键名后有空格再冒号", content: "KEY :value\n", want: map[string]string{"KEY": "value"}},
		{name: "两个冒号", content: "KEY::value\n", want: map[string]string{"KEY": ":value"}},
		{name: "冒号打头键名为空", content: ":value\n", want: map[string]string{}},
		{name: "制表符后跟行尾注释", content: "KEY=value\t# comment\n", want: map[string]string{"KEY": "value"}},
		{name: "井号前无空白不算注释", content: "KEY=a#b\n", want: map[string]string{"KEY": "a#b"}},
		{name: "单引号里不展开转义", content: "KEY='a\\nb'\n", want: map[string]string{"KEY": "a\\nb"}},
		{name: "双引号里展开转义", content: "KEY=\"a\\nb\"\n", want: map[string]string{"KEY": "a\nb"}},
		{name: "引号值里有 CRLF", content: "KEY=\"a\r\nb\"\r\n", want: map[string]string{"KEY": "a\nb"}},
		{name: "值以反斜杠结尾", content: "KEY=value\\\n", want: map[string]string{"KEY": "value\\"}},
		{name: "NUL 字节", content: "KEY=value\x00\n", want: map[string]string{"KEY": "value\x00"}},
		// 无效字节按 rune 解码，两个字节各变成一个替换字符（godotenv 也一样）。
		{name: "无效 UTF-8", content: "KEY=\xff\xfe\n", want: map[string]string{"KEY": "\uFFFD\uFFFD"}},
		{name: "NBSP 开头", content: "\u00a0KEY=value\n", want: map[string]string{"KEY": "value"}},
		{name: "值里用 NBSP 当空白", content: "KEY=\u00a0value\u00a0\n", want: map[string]string{"KEY": "value"}},
		{name: "带默认值的展开按字面量", content: "KEY=${OTHER:-def}\n", want: map[string]string{"KEY": ":-def}"}},
		{name: "命令替换按字面量", content: "KEY=$(cmd)\n", want: map[string]string{"KEY": "$(cmd)"}},
		{name: "值全是空白", content: "KEY= \t \n", want: map[string]string{"KEY": ""}},
		{name: "空引号", content: "KEY=\"\"\n", want: map[string]string{"KEY": ""}},
		{name: "空引号加行尾注释", content: "KEY=\"\" # c\n", want: map[string]string{"KEY": ""}},
		{name: "键名为空但值要解析", content: "=\"unclosed\n", wantErr: true},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			got, err := parseEnv(item.content)
			if item.wantErr {
				if err == nil {
					t.Fatalf("parseEnv(%q) 应该报错，实际得到 %v", item.content, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseEnv(%q): %v", item.content, err)
			}
			if len(got) != len(item.want) {
				t.Fatalf("parseEnv(%q) = %v, want %v", item.content, got, item.want)
			}
			for key, wantValue := range item.want {
				if got[key] != wantValue {
					t.Errorf("parseEnv(%q)[%q] = %q, want %q", item.content, key, got[key], wantValue)
				}
			}
		})
	}
}
