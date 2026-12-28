package mcp

import (
	"strings"
	"sync"
	"testing"
)

func TestToolConfigsDoesNotImplicitlyDeleteKey(t *testing.T) {
	env := "QMC_PLACE_NAME=示例园区\n"
	server := newTestServer(t, env)
	text, isError := server.callTool("qmc_configs", map[string]any{"key": "QMC_PLACE_NAME", "value": ""})
	if !isError || !strings.Contains(text, "空值不会隐式删键") {
		t.Fatalf("空值应报错且不删键：%q", text)
	}
	if value, exists := server.cfg.FileValue("QMC_PLACE_NAME"); !exists || value != "示例园区" {
		t.Fatalf("键不该被删除：%q exists=%v", value, exists)
	}
}

func TestToolConfigsExplicitClearRemovesKey(t *testing.T) {
	env := "QMC_PLACE_NAME=示例园区\n"
	server := newTestServer(t, env)
	text, isError := server.callTool("qmc_configs", map[string]any{"key": "QMC_PLACE_NAME", "clear": true})
	if isError || !strings.Contains(text, "已清除") {
		t.Fatalf("显式清除应成功：%q", text)
	}
	if _, exists := server.cfg.FileValue("QMC_PLACE_NAME"); exists {
		t.Fatal("显式清除后键还存在")
	}
}

func TestToolConfigsRejectsStalePhoneChange(t *testing.T) {
	env := "QMC_PHONE=13800000000\nQMC_PASSWORD=old-password\n"
	server := newTestServer(t, env)
	text, isError := server.callTool("qmc_configs", map[string]any{"key": "QMC_PHONE", "value": "13900000000"})
	if !isError || !strings.Contains(text, "qmc_login") {
		t.Fatalf("跨账号改手机号应拒绝：%q", text)
	}
}

func TestToolConfigsConcurrentMutationsStayLocked(t *testing.T) {
	server := newTestServer(t, "QMC_PLACE_NAME=示例园区\n")
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			server.callTool("qmc_configs", map[string]any{"key": "QMC_PLACE_NAME", "value": "新园区"})
		})
	}
	group.Wait()
	if value, exists := server.cfg.FileValue("QMC_PLACE_NAME"); !exists || value != "新园区" {
		t.Fatalf("并发写入后应落库一次终值：%q exists=%v", value, exists)
	}
}
