package main

import "strings"

// setValues 收集 --set 的取值，一个参数可以写多次。
// 取值统一是 KEY=VALUE 的形式，所以一个字符串就装得下。
type setValues struct {
	items []string
}

func (s *setValues) String() string { return "" }

func (s *setValues) Set(value string) error {
	s.items = append(s.items, value)
	return nil
}

// Get 让 flag.Getter 成立；返回的不是布尔值，
// 所以用法输出里它会被当成普通带值参数。
func (s *setValues) Get() any { return s.items }

// normalizeSetArgs 把 `--set KEY VALUE` 改写成 `--set=KEY=VALUE`。
// 标准库的 flag 一个参数只能吃一个值，而 --set 要键和值两个，
// 所以在解析前先把命令行改写一下，后面的解析逻辑就只剩一种形态。
func normalizeSetArgs(args []string) []string {
	result := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		item := args[index]
		if item != "--set" || index+2 >= len(args) {
			result = append(result, item)
			continue
		}
		key := args[index+1]
		value := args[index+2]
		// 键长得像参数、或者值是个长参数（--xxx）时不动它，
		// 交给 flag 自己报错，别把参数当成值写进 .env。
		if strings.HasPrefix(key, "-") || strings.HasPrefix(value, "--") {
			result = append(result, item)
			continue
		}
		result = append(result, "--set="+key+"="+value)
		index += 2
	}
	return result
}
