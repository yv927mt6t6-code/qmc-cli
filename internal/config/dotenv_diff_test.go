package config

import (
	"os"
	"strings"
	"testing"

	"github.com/joho/godotenv"
)

// godotenv 只在测试里出现：当差分基准用，生产二进制不链接它。
//
// 下面这些用例是解析器的行为契约：每一条都要和 godotenv 给出相同的结果，
// 解析器改动时先看这里。

// envCorpus 是差分语料，同时作为 fuzz 的种子。
func envCorpus() []string {
	return []string{
		// 基础形态
		"",
		"KEY=value",
		"KEY=value\n",
		"KEY=value\nOTHER=2\n",
		"KEY=1\nKEY=2\n",
		"KEY=a=b\n",
		"KEY==value\n",
		"KEY=\n",
		"KEY= \n",
		"KEY=\nOTHER=2\n",

		// 换行与行结束符
		"KEY=value\r\n",
		"KEY=value\r\nOTHER=2\r\n",
		"KEY=value\r",
		"KEY=va\rlue\n",
		"\r\n\r\nKEY=value\r\n",
		"KEY=value\n\r\nOTHER=2\n",
		"KEY=value\r\nOTHER=2\n",

		// 键名
		"KEY_2=value\n",
		"KEY.NAME=value\n",
		"2KEY=value\n",
		"_KEY=value\n",
		"KEY =value\n",
		"KEY= value\n",
		"KEY = value\n",
		"KEY:\tvalue\n",
		"KEY:value\n",
		"KEY\t=\tvalue\n",
		"export KEY=value\n",
		"export\tKEY=value\n",
		"export  KEY=value\n",
		"export KEY = value\n",
		"exportKEY=value\n",
		"export=1\n",
		"export\nKEY=value\n",
		"export\n",
		"KEY=value\n",

		// 注释
		"# comment\n",
		"#comment\nKEY=value\n",
		"   # comment\nKEY=value\n",
		"\t# comment\nKEY=value\n",
		"KEY=value # comment\n",
		"KEY=value #comment\n",
		"KEY=value#comment\n",
		"KEY=#comment\n",
		"KEY= # comment\n",
		"KEY= value # comment \n",
		"#",
		"#\n",

		// 引号
		"KEY='single'\n",
		"KEY=\"double\"\n",
		"KEY=''\n",
		"KEY=\"\"\n",
		"KEY='a\"b'\n",
		"KEY=\"a'b\"\n",
		"KEY='a\\'b'\n",
		"KEY=\"a\\\"b\"\n",
		"KEY=\"a\"b\"c\"\n",
		"KEY=\"unclosed\n",
		"KEY='unclosed\n",
		"KEY=\"multi\nline\"\n",
		"KEY='multi\nline'\n",
		"KEY=\"\"\n",
		"KEY=\"  padded  \"\n",
		"KEY='  padded  '\n",

		// 双引号里的转义
		"KEY=\"tab\\there\"\n",
		"KEY=\"line\\nbreak\"\n",
		"KEY=\"cr\\rreturn\"\n",
		"KEY=\"back\\\\slash\"\n",
		"KEY=\"\\\"\n",
		"KEY=\"\\$\"\n",
		"KEY=\"a\\$b\"\n",
		"KEY=\"a\\\\$b\"\n",
		"KEY=\"\\n\\r\\t\\\\\\\"\"\n",
		"KEY=\"trailing\\\"\n",

		// 变量展开
		"KEY=$OTHER\n",
		"OTHER=2\nKEY=$OTHER\n",
		"KEY=${OTHER}\n",
		"OTHER=2\nKEY=${OTHER}\n",
		"OTHER=2\nKEY=\"${OTHER}\"\n",
		"OTHER=2\nKEY='${OTHER}'\n",
		"KEY=${MISSING}\n",
		"KEY=$missing\n",
		"KEY=$(OTHER)\n",
		"OTHER=2\nKEY=$(OTHER)\n",
		"KEY=${OTHER\n",
		"OTHER=2\nKEY=${OTHER\n",
		"OTHER=2\nKEY=$OTHER}\n",
		"KEY=$$\n",
		"KEY=a$b\n",
		"KEY=A$B\n",
		"KEY=${}\n",
		"KEY=$( )\n",
		"KEY=\"$OTHER\"\n",
		"OTHER=2\nKEY=\"prefix-$OTHER-suffix\"\n",
		"OTHER=2\nKEY=${OTHER}${OTHER}\n",
		"OTHER=2\nKEY=\\$OTHER\n",

		// 值里的杂项
		"KEY=value with spaces\n",
		"KEY=value\twith\ttabs\n",
		"KEY=值中文\n",
		"KEY=\"值中文\"\n",
		"KEY=!@#$%^&*()\n",
		"KEY=100%\n",
		"KEY=a:b:c\n",
		"not an assignment",
		"not an assignment\nKEY=value\n",
		"KEY=value\nnot an assignment\n",

		// fuzz 找出来的三个回归点（历史分歧，改解析器时别再退回去）
		"=\"000\n",     // 键名为空：值照样要解析（godotenv 会报未闭合引号）
		"export \n",    // export 后面啥都没有：godotenv 报 zero length string
		"0\rexport \n", // 没有 = 的行按值处理后，后面还能暴露新的语法错
		"=\"000",
		"export ",

		// 补全的边界用例：BOM、Unicode 空白、冒号分隔、奇数反斜杠、
		// NUL 字节、无效 UTF-8、引号值跨行等。
		"\ufeffKEY=value\n",            // UTF-8 BOM 打头
		"\ufeff",                       // 整份只有一个 BOM
		"  export KEY=value\n",         // export 前面有空白
		"export export KEY=value\n",    // export 叠 export
		"export KEY=\"a b\"\n",         // export + 带引号的值
		"export\r\nKEY=value\r\n",      // CRLF + export 单独占一行
		"KEY: value\n",                 // 冒号分隔，后面有空格
		"KEY :value\n",                 // 冒号分隔，键名后面有空格
		"KEY\t:\tvalue\n",              // 冒号分隔 + 制表符
		":value\n",                     // 冒号打头：键名为空
		"KEY::value\n",                 // 两个冒号
		"KEY= \t \n",                   // 值全是空白
		"KEY=value   \n",               // 值后面有尾随空白
		"KEY=value\t# comment\n",       // 制表符后跟行尾注释
		"KEY=a#b\n",                    // # 前面没有空白，不算注释
		"KEY='a\\nb'\n",                // 单引号里不展开转义
		"KEY=\"\" # c\n",               // 空引号 + 行尾注释
		"KEY=\"a\" # c\n",              // 引号值 + 行尾注释
		"KEY='a'#c\n",                  // 单引号值后紧跟 #
		"KEY=\"a\r\nb\"\r\n",           // 引号值里有 CRLF
		"KEY='a\r\nb'\r\n",             // 单引号值里有 CRLF
		"KEY=value\\\n",                // 值以反斜杠结尾
		"KEY=\"abc\\\"\n",              // 双引号里末尾一个反斜杠
		"KEY=value\x00\n",              // NUL 字节
		"KEY=\xff\xfe\n",               // 无效 UTF-8
		"\u00a0KEY=value\n",            // NBSP 开头
		"KEY=\u00a0value\u00a0\n",      // 值里用 NBSP 当空白
		"KEY=value\r\n\r\nOTHER=2\r\n", // CRLF 空行
		"KEY=value\r\r\n",              // CR CR LF
		"\n\n\nKEY=value\n",            // 多个空行开头
		"KEY=${OTHER:-def}\n",          // 带默认值的展开：应按字面量处理
		"KEY=$(cmd)\n",                 // 命令替换：应按字面量处理
		"KEY='\n",                      // 只有一个起始单引号
	}
}

// compareWithGodotenv 逐键比对两个解析结果。
func compareWithGodotenv(t *testing.T, content string) {
	t.Helper()
	want, wantErr := godotenv.Unmarshal(content)
	got, gotErr := parseEnv(content)
	if (wantErr != nil) != (gotErr != nil) {
		t.Errorf("parseEnv(%q) 错误 = %v，godotenv 错误 = %v", content, gotErr, wantErr)
		return
	}
	if wantErr != nil {
		return
	}
	for key, wantValue := range want {
		// godotenv 会把没有 = 的行存到空键上；我们直接跳过这种行。
		if key == "" {
			continue
		}
		gotValue, ok := got[key]
		if !ok {
			t.Errorf("parseEnv(%q) 缺少键 %q（godotenv 的值 %q）", content, key, wantValue)
			continue
		}
		if gotValue != wantValue {
			t.Errorf("parseEnv(%q)[%q] = %q, want %q", content, key, gotValue, wantValue)
		}
	}
	for key, gotValue := range got {
		if key == "" {
			continue
		}
		if _, ok := want[key]; !ok {
			t.Errorf("parseEnv(%q) 多出键 %q = %q", content, key, gotValue)
		}
	}
}

func TestParseEnvMatchesGodotenv(t *testing.T) {
	for _, content := range envCorpus() {
		compareWithGodotenv(t, content)
	}
}

// FuzzParseEnvMatchesGodotenv 用随机内容对拍两个解析器。
// 普通 go test 会跑一遍种子语料；`go test -fuzz=FuzzParseEnv` 可以长时间随机找分歧。
func FuzzParseEnvMatchesGodotenv(f *testing.F) {
	for _, content := range envCorpus() {
		f.Add(content)
	}
	f.Fuzz(func(t *testing.T, content string) {
		compareWithGodotenv(t, content)
	})
}

// envFragments 是拼装 .env 用的片段表。
var envFragments = []string{
	"KEY", "OTHER", "A.B", "_X", "2", "export ", "export", "=", ":", " ", "\t", "\v", "\f",
	"\n", "\r\n", "#", "# 注释", "'", "\"", "\\", "$", "${", "}", "(", ")", "value", "2",
	"a b", "中文", "\\n", "\\r", "\\t", "\\\"", "\\$", "\\\\", "\\", "x", "",
}

// FuzzParseEnvStructured 用结构化片段拼 .env。
// 纯随机字节大多落在「非法键名」这条早退路径上，这个目标专门深挖值解析：
// 引号、转义、变量展开、行尾注释各种组合。
func FuzzParseEnvStructured(f *testing.F) {
	f.Add("", []byte{0, 5, 9, 13, 17, 21})
	f.Fuzz(func(t *testing.T, prefix string, indexes []byte) {
		var builder strings.Builder
		builder.WriteString(prefix)
		for _, index := range indexes {
			builder.WriteString(envFragments[int(index)%len(envFragments)])
		}
		compareWithGodotenv(t, builder.String())
	})
}

func TestParseEnvMatchesGodotenvOnEnvExample(t *testing.T) {
	content, err := os.ReadFile("../../.env.example")
	if err != nil {
		t.Skipf("读不到 .env.example：%v", err)
	}
	compareWithGodotenv(t, string(content))
}
