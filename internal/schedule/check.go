package schedule

import (
	"fmt"

	"qmc-attendance/internal/config"
)

// CheckUsage 是 qmc schedule check 的用法。
const CheckUsage = "用法：qmc schedule check（只读，不做任何修改）"

// RunCheck 复用只读 Inspect 体检定时任务。
// 退出码：0 正常；1 未安装、已失效、未加载、版本变化或读取失败；
// 2 用法错误。
func RunCheck(cfg *config.Config) int {
	inspection := Inspect(cfg)
	fmt.Printf("调度后端: %s\n", inspection.Backend)
	fmt.Printf("安装状态: %s\n", installedText(inspection.Installed))
	fmt.Printf("加载状态: %s\n", loadedText(inspection.Loaded))
	if inspection.Binary != "" {
		fmt.Printf("任务二进制: %s\n", inspection.Binary)
	}
	if inspection.HasFingerprint {
		if inspection.BinaryChanged {
			fmt.Println("二进制指纹: 已变化")
		} else {
			fmt.Println("二进制指纹: 匹配")
		}
	} else if inspection.Installed {
		fmt.Println("二进制指纹: 未记录（旧任务兼容，仅检查路径）")
	}
	printTriggers(inspection.Triggers)
	if inspection.Error != "" {
		fmt.Printf("异常: %s\n", inspection.Error)
		return 1
	}
	if !inspection.Installed {
		return 1
	}
	return 0
}

func loadedText(loaded bool) string {
	if loaded {
		return "已加载"
	}
	return "未加载"
}
