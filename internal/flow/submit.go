package flow

import (
	"fmt"
	"qmc-attendance/internal/log"
	"strings"
	"time"
)

// SubmitClockWithRetry 提交签到，失败时按原因调整：外勤就往圆心收，
// 限流就多等一会儿。
func SubmitClockWithRetry(client CheckinClient, lng, lat float64, attempts int, anchor *[2]float64) (map[string]any, error) {
	var lastError error
	for attempt := 1; attempt <= attempts; attempt++ {
		result, err := client.SubmitClock(lng, lat, "0", "", "")
		if err == nil {
			return result, nil
		}
		lastError = err
		log.Info(fmt.Sprintf("提交签到失败（第 %d/%d 次）: %v", attempt, attempts, err))
		if attempt == attempts {
			break
		}
		message := err.Error()
		switch {
		case strings.Contains(message, "外勤"):
			if anchor != nil {
				lng = lng*0.5 + anchor[0]*0.5
				lat = lat*0.5 + anchor[1]*0.5
			}
			log.Info(fmt.Sprintf("  → 坐标超出考勤范围，收敛到 %.6f, %.6f 重试", lng, lat))
			time.Sleep(2 * time.Second)
		// 这里匹配的是服务端原话（「N 秒内不能再次打卡」），不是本程序的说法。
		case strings.Contains(message, "秒内不能再次打卡"):
			log.Info("  → 触发提交限流，等待 8 秒后重试")
			time.Sleep(8 * time.Second)
		default:
			time.Sleep(5 * time.Second)
		}
	}
	return nil, fmt.Errorf("提交签到连续 %d 次失败: %w", attempts, lastError)
}
