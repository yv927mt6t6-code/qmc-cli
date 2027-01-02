package main

import (
	"slices"
	"testing"
)

// 走一遍真实的解析流程：--set KEY VALUE 要能收到 KEY=VALUE。
func TestConfigsFlagCollectsSets(t *testing.T) {
	flags, set := newFlagSet("configs")
	positional, err := parseFlags(flags, normalizeSetArgs([]string{"--set", "QMC_PLACE_NAME", "示例园区", "--set", "QMC_TOKEN", "abc"}))
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if len(positional) != 0 {
		t.Errorf("不该有位置参数：%v", positional)
	}
	options := set.options()
	want := []string{"QMC_PLACE_NAME=示例园区", "QMC_TOKEN=abc"}
	if !slices.Equal(options.Sets, want) {
		t.Errorf("收集到的 --set 不对：%v", options.Sets)
	}
}
