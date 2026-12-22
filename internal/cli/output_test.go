package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// JSON 输出要能直接喂给脚本解析。
func TestPrintJSON(t *testing.T) {
	output := captureStdout(t, func() {
		printJSON(map[string]any{"name": "张三", "count": 2})
	})
	var parsed map[string]any
	if err := json.Unmarshal([]byte(output), &parsed); err != nil {
		t.Fatalf("输出该是合法 JSON：%v（%q）", err, output)
	}
	if parsed["name"] != "张三" {
		t.Errorf("内容不对：%v", parsed)
	}
	// 不要把 HTML 字符转义掉，脚本读起来更省事。
	if strings.Contains(output, "\\u003c") {
		t.Errorf("不该转义 HTML 字符：%q", output)
	}
}
