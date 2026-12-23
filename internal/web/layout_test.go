package web

import (
	"strings"
	"testing"

	"embed"
)

//go:embed static/index.html
var layoutStatic embed.FS

func TestStaticPageMaintainsUniformVerticalSpacing(t *testing.T) {
	page, err := layoutStatic.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	if !strings.Contains(source, ".page>*+*{margin-top:24px}") {
		t.Fatal("页面顶层元素未统一使用 24px 垂直间距")
	}
	if strings.Contains(source, ".page>.section+.section") {
		t.Fatal("旧的顶层相邻选择器只覆盖部分卡片，会让配置清单与分组卡片相邻挤压")
	}
	for _, expected := range []string{`id="page-configs"`, `id="config-groups"`, `id="config-message"`} {
		if !strings.Contains(source, expected) {
			t.Fatalf("配置页缺关键布局节点：%s", expected)
		}
	}
}
