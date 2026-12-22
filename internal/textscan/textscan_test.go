package textscan

import (
	"regexp"
	"strings"
	"testing"
)

// 下面的测试把最初的实现（正则）当作基准，验证手写扫描的结果完全一致。
// 正则只在测试里出现，不会进二进制。

var (
	oracleQueryValue = regexp.MustCompile(`[?&]code=([^&]+)`)
	oracleAttrID     = regexp.MustCompile(`id="appCsrfToken"[^>]*value="([^"]+)"`)
	oracleAttrName   = regexp.MustCompile(`name="_csrf"\s+value="([^"]+)"`)
)

// oracleMatch 取正则的第一个捕获组。
func oracleMatch(pattern *regexp.Regexp, text string) (string, bool) {
	match := pattern.FindStringSubmatch(text)
	if len(match) < 2 {
		return "", false
	}
	return match[1], true
}

func TestQueryValueMatchesRegex(t *testing.T) {
	cases := []string{
		"https://example.com/cb?code=abc123&state=xyz",
		"?code=abc",
		"&code=abc",
		"code=abc",
		"?code=",
		"?code=abc&code=def",
		"?a=1&b=2",
		"?xcode=abc",
		"?Code=abc",
		"?code=a?b",
		"?state=1&code=2",
		"?code=abc#fragment",
		"?code=%E4%B8%AD%E6%96%87",
		"?code=abc&",
		"?x=1?code=abc",
		"?code=abc&state=",
		"",
		"?",
		"?=abc",
	}
	for _, input := range cases {
		wantValue, wantOK := oracleMatch(oracleQueryValue, input)
		gotValue, gotOK := QueryValue(input, "code")
		if gotOK != wantOK || gotValue != wantValue {
			t.Errorf("QueryValue(%q) = (%q, %v), want (%q, %v)", input, gotValue, gotOK, wantValue, wantOK)
		}
	}
}

func TestAttrAfterIDMatchesRegex(t *testing.T) {
	cases := []string{
		`<input id="appCsrfToken" type="hidden" value="abc123" />`,
		`<input id="appCsrfToken" value="abc"/>`,
		`<input value="x" id="appCsrfToken">`,
		`<div id="appCsrfToken"><input value="x"></div>`,
		`<input id="appCsrfToken" data-value="1" value="2">`,
		`<input id="appCsrfToken" value="">`,
		`<input id="appCsrfToken" value="unclosed>`,
		`<input id="appCsrfToken"><input id="appCsrfToken" value="ok">`,
		`<input id="appCsrfToken" value="a>b">`,
		`<input id="appCsrfToken">`,
		`<input id="other" value="x">`,
		`<input id="appCsrfToken" value="x" value="y">`,
		`前缀 <input id="appCsrfToken" value="中文"> 后缀`,
	}
	for _, input := range cases {
		wantValue, wantOK := oracleMatch(oracleAttrID, input)
		gotValue, gotOK := AttrAfterID(input, "appCsrfToken", "value")
		if gotOK != wantOK || gotValue != wantValue {
			t.Errorf("AttrAfterID(%q) = (%q, %v), want (%q, %v)", input, gotValue, gotOK, wantValue, wantOK)
		}
	}
}

func TestAttrAfterNameMatchesRegex(t *testing.T) {
	cases := []string{
		`<input name="_csrf" value="abc123">`,
		`<input name="_csrf"    value="abc123">`,
		"<input name=\"_csrf\"\n\tvalue=\"abc123\">",
		`<input name="_csrf"value="abc123">`,
		`<input name="_csrf" value="">`,
		`<input name="_csrf" value="unclosed>`,
		`<input name="_csrf"><input name="_csrf" value="ok">`,
		`<input name="_csrf" value="a>b">`,
		`<input name="_csrf" data-x="1" value="v">`,
		`<input name="other" value="x">`,
		`<input data-name="_csrf" value="v">`,
	}
	for _, input := range cases {
		wantValue, wantOK := oracleMatch(oracleAttrName, input)
		gotValue, gotOK := AttrAfterName(input, "_csrf", "value")
		if gotOK != wantOK || gotValue != wantValue {
			t.Errorf("AttrAfterName(%q) = (%q, %v), want (%q, %v)", input, gotValue, gotOK, wantValue, wantOK)
		}
	}
}

func TestIsAlphanumeric(t *testing.T) {
	oracle := regexp.MustCompile(`^[A-Za-z0-9]+$`)
	cases := []string{"", "a", "Z9", "a-b", "中文", "a b", "_", "0"}
	for _, input := range cases {
		want := oracle.MatchString(input)
		if got := IsAlphanumeric(input); got != want {
			t.Errorf("IsAlphanumeric(%q) = %v, want %v", input, got, want)
		}
	}
}

// FuzzQueryValue 随机地址对拍：手写扫描与正则必须给出同样的参数值。
func FuzzQueryValue(f *testing.F) {
	seeds := []string{
		"", "?code=abc", "&code=abc", "code=abc", "?code=", "?a=1&b=2",
		"?x=1?code=abc", "?code=a?b", "?code=abc&code=def", "?code=abc#frag",
		"?state=1&code=2", "?Code=abc", "?code=%E4%B8%AD",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		wantValue, wantOK := oracleMatch(oracleQueryValue, text)
		gotValue, gotOK := QueryValue(text, "code")
		if gotOK != wantOK || gotValue != wantValue {
			t.Fatalf("QueryValue(%q) = (%q, %v), want (%q, %v)", text, gotValue, gotOK, wantValue, wantOK)
		}
	})
}

// FuzzAttrAfterID 随机 HTML 对拍：id="appCsrfToken" 之后的 value 属性。
func FuzzAttrAfterID(f *testing.F) {
	seeds := []string{
		"", `<input id="appCsrfToken" value="abc">`, `<input id="appCsrfToken">`,
		`<input id="appCsrfToken" value="">`, `<input id="appCsrfToken" value="a>b">`,
		`<input value="x" id="appCsrfToken">`, `<div id="appCsrfToken"><input value="x">`,
		`<input id="appCsrfToken" data-value="1" value="2">`,
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		wantValue, wantOK := oracleMatch(oracleAttrID, text)
		gotValue, gotOK := AttrAfterID(text, "appCsrfToken", "value")
		if gotOK != wantOK || gotValue != wantValue {
			t.Fatalf("AttrAfterID(%q) = (%q, %v), want (%q, %v)", text, gotValue, gotOK, wantValue, wantOK)
		}
	})
}

// FuzzAttrAfterName 随机 HTML 对拍：name="_csrf" 之后的 value 属性。
func FuzzAttrAfterName(f *testing.F) {
	seeds := []string{
		"", `<input name="_csrf" value="abc">`, `<input name="_csrf"value="abc">`,
		`<input name="_csrf"    value="abc">`, "<input name=\"_csrf\"\n\tvalue=\"abc\">",
		`<input name="_csrf" value="">`, `<input name="_csrf" value="a>b">`,
		`<input data-name="_csrf" value="v">`,
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		wantValue, wantOK := oracleMatch(oracleAttrName, text)
		gotValue, gotOK := AttrAfterName(text, "_csrf", "value")
		if gotOK != wantOK || gotValue != wantValue {
			t.Fatalf("AttrAfterName(%q) = (%q, %v), want (%q, %v)", text, gotValue, gotOK, wantValue, wantOK)
		}
	})
}

// FuzzIsAlphanumeric 随机字符串对拍字母数字判断。
func FuzzIsAlphanumeric(f *testing.F) {
	oracle := regexp.MustCompile(`^[A-Za-z0-9]+$`)
	for _, seed := range []string{"", "a", "Z9", "a-b", "中文", "a b", "0"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		want := oracle.MatchString(text)
		if got := IsAlphanumeric(text); got != want {
			t.Fatalf("IsAlphanumeric(%q) = %v, want %v", text, got, want)
		}
	})
}

// htmlFragments 是拼装更像真实 HTML 的片段表。
var htmlFragments = []string{
	`<input`, `id="appCsrfToken"`, `name="_csrf"`, `value="`, `"`, `>`, ` `, `type="hidden"`,
	`data-value="1"`, `abc`, `\`, `'`, "\n", "\t", "=", "&", "#", "中文",
}

// FuzzAttrScanners 拼装 HTML 片段，一次对拍两个属性扫描器。
func FuzzAttrScanners(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4})
	f.Fuzz(func(t *testing.T, indexes []byte) {
		var builder strings.Builder
		for _, index := range indexes {
			builder.WriteString(htmlFragments[int(index)%len(htmlFragments)])
		}
		text := builder.String()
		wantValue, wantOK := oracleMatch(oracleAttrID, text)
		gotValue, gotOK := AttrAfterID(text, "appCsrfToken", "value")
		if gotOK != wantOK || gotValue != wantValue {
			t.Fatalf("AttrAfterID(%q) = (%q, %v), want (%q, %v)", text, gotValue, gotOK, wantValue, wantOK)
		}
		wantValue, wantOK = oracleMatch(oracleAttrName, text)
		gotValue, gotOK = AttrAfterName(text, "_csrf", "value")
		if gotOK != wantOK || gotValue != wantValue {
			t.Fatalf("AttrAfterName(%q) = (%q, %v), want (%q, %v)", text, gotValue, gotOK, wantValue, wantOK)
		}
	})
}
