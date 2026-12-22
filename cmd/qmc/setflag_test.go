package main

import (
	"slices"
	"testing"
)

// `--set KEY VALUE` 要先改写成 `--set=KEY=VALUE`，
// 因为标准库的 flag 一个参数只能吃一个值。
func TestNormalizeSetArgs(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want []string
	}{
		{
			name: "键和值分开写",
			args: []string{"--set", "QMC_PLACE_NAME", "示例园区"},
			want: []string{"--set=QMC_PLACE_NAME=示例园区"},
		},
		{
			name: "本来就带等号",
			args: []string{"--set=QMC_PLACE_NAME=示例园区"},
			want: []string{"--set=QMC_PLACE_NAME=示例园区"},
		},
		{
			name: "值里带等号",
			args: []string{"--set", "QMC_PASSWORD", "a=b"},
			want: []string{"--set=QMC_PASSWORD=a=b"},
		},
		{
			name: "只写了键",
			args: []string{"--set", "QMC_PLACE_NAME"},
			want: []string{"--set", "QMC_PLACE_NAME"},
		},
		{
			name: "值像个参数",
			args: []string{"--set", "QMC_PLACE_NAME", "--verbose"},
			want: []string{"--set", "QMC_PLACE_NAME", "--verbose"},
		},
	}
	for _, item := range cases {
		got := normalizeSetArgs(item.args)
		if !slices.Equal(got, item.want) {
			t.Errorf("%s：得到 %v，期望 %v", item.name, got, item.want)
		}
	}
}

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
