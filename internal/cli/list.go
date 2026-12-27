package cli

import (
	"fmt"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

// RunList 列出可签到的考勤点（名称 / 圆心 / 允许半径）。
// 考勤点是考勤组下的固定配置，跟当前所在位置无关，所以不挑坐标也能查。
// 带 --use <地点> 时，顺手把那个点设成默认（写进 .env 的 QMC_PLACE_NAME）。
func RunList(cfg *config.Config, options Options) int {
	_, state, err := fetchState(cfg, options)
	if err != nil {
		printFetchFailure(cfg, err)
		return 1
	}
	parsed := api.ParseAttendanceState(state)
	locations := parsed.Locations
	if len(locations) == 0 {
		fmt.Println("接口没有返回考勤点列表")
		return 1
	}
	if options.JSONOut {
		if options.Use != "" {
			if err := savePlace(cfg, locations, options.Use); err != nil {
				printJSON(map[string]any{"error": err.Error()})
				return 1
			}
		}
		printJSON(map[string]any{"profile": parsed.Profile, "locations": locations})
		return 0
	}
	fmt.Printf("用户 %s 可签到的考勤点（共 %d 个）：\n", parsed.Profile.DisplayName(), len(locations))
	for index, item := range locations {
		mark := ""
		if item.Name == cfg.PlaceName {
			mark = " ← 当前默认"
		}
		fmt.Printf("%d. %s（%.6f, %.6f，允许半径 %dm）%s\n", index+1, item.Name, item.Lng, item.Lat, item.Range, mark)
	}
	if options.Use != "" {
		return usePlace(cfg, locations, options.Use)
	}
	if cfg.PlaceName == "" {
		fmt.Println("（还没指定考勤点：用 `qmc att list --use <地点>` 选一个，之后签到就用它）")
	} else {
		fmt.Println("（换默认点用 `qmc att list --use <地点>`；单次临时换点用 `qmc att checkin --at <地点>`）")
	}
	return 0
}

// usePlace 把某个考勤点设成默认：按名称匹配（先精确后模糊），
// 匹配到就把规范名称写进 .env 的 QMC_PLACE_NAME。
func usePlace(cfg *config.Config, locations []api.Location, name string) int {
	if err := savePlace(cfg, locations, name); err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Printf("默认考勤点已设为「%s」，已写进 %s\n", cfg.Get("QMC_PLACE_NAME"), cfg.EnvFile)
	return 0
}
func savePlace(cfg *config.Config, locations []api.Location, name string) error {
	item, ok := api.FindLocation(locations, name)
	if !ok {
		return fmt.Errorf("没有名为「%s」的考勤点，请使用列表中的名字", name)
	}
	if err := config.SaveValue(cfg, "QMC_PLACE_NAME", item.Name); err != nil {
		return fmt.Errorf("写入 .env 失败: %w", err)
	}
	return nil
}
