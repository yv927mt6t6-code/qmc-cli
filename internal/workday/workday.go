package workday

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
	"strings"
	"time"
)

// holidayTimeout 节假日接口的超时。
const holidayTimeout = 10 * time.Second

// RandomStartPlan 是本次该在什么时刻签到的计划。
type RandomStartPlan struct {
	Delay       int
	Description string
	Target      time.Time
	HasTarget   bool
}

// Check 判断今天是不是工作日。
func Check(cfg *config.Config) (bool, string) {
	return CheckAt(cfg, time.Now())
}

// CheckAt 让通知预览与场次判定使用同一个本地日期。
func CheckAt(cfg *config.Config, now time.Time) (bool, string) {
	return checkAt(cfg, now, "https://apis.tianapi.com/jiejiari/index")
}

func checkAt(cfg *config.Config, now time.Time, base string) (bool, string) {
	if cfg.TianAPIKey == "" {
		return localWorkdayFallback(now, "未配置 TIANAPI_KEY")
	}
	endpoint := base + "?key=" + url.QueryEscape(cfg.TianAPIKey) + "&date=" + now.Format("2006-01-02")
	client := api.NewHTTPClient(holidayTimeout)
	status, _, data, err := client.DoJSON(context.Background(), http.MethodGet, endpoint, nil, nil, "")
	if err != nil {
		return localWorkdayFallback(now, fmt.Sprintf("节假日接口失败: %v", err))
	}
	if status != http.StatusOK {
		return localWorkdayFallback(now, fmt.Sprintf("节假日接口 HTTP %d", status))
	}
	var body struct {
		Code   int `json:"code"`
		Result struct {
			List []struct {
				IsNotWork any    `json:"isnotwork"`
				Name      string `json:"name"`
			} `json:"list"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return localWorkdayFallback(now, "节假日接口响应解析失败")
	}
	if body.Code != http.StatusOK {
		return localWorkdayFallback(now, fmt.Sprintf("节假日接口返回 code=%d", body.Code))
	}
	if len(body.Result.List) == 0 {
		return localWorkdayFallback(now, "节假日接口没返回日期数据")
	}
	item := body.Result.List[0]
	isNotWork, ok := holidayFlag(item.IsNotWork)
	if !ok {
		return localWorkdayFallback(now, "节假日接口的 isnotwork 字段异常")
	}
	if isNotWork {
		if item.Name != "" {
			return false, fmt.Sprintf("节假日（%s）", item.Name)
		}
		return false, "休息日"
	}
	if item.Name != "" {
		return true, fmt.Sprintf("工作日（%s）", item.Name)
	}
	return true, "工作日"
}

// holidayFlag 解析节假日接口的 isnotwork 字段：0 表示工作日，1 表示休息日。
func holidayFlag(value any) (isNotWork bool, ok bool) {
	switch typed := value.(type) {
	case string:
		switch strings.TrimSpace(typed) {
		case "0":
			return false, true
		case "1":
			return true, true
		}
	case float64:
		return typed == 1, typed == 0 || typed == 1
	case bool:
		return typed, true
	}
	return false, false
}

// localWorkdayFallback 节假日接口不可用时的兜底：周一至周五算工作日。
func localWorkdayFallback(now time.Time, reason string) (bool, string) {
	log.Info(fmt.Sprintf("⚠️ %s，本次改用本地判断（周一至周五=工作日）", reason))
	switch now.Weekday() {
	case time.Saturday, time.Sunday:
		return false, "周末（本地判断，天行数据不可用）"
	default:
		return true, "工作日（本地判断，天行数据不可用）"
	}
}

// Plan 在上下班窗口内随机挑一个签到时刻。
// 若当前时间比窗口起点还早（但不超过 windowLead），会等到窗口内的随机时刻再打。
func Plan(cfg *config.Config, now time.Time) RandomStartPlan {
	if !cfg.RandomStart {
		return RandomStartPlan{}
	}
	windows := []struct {
		start string
		end   string
		label string
	}{
		{cfg.MorningStart, cfg.MorningEnd, "上班卡"},
		{cfg.EveningStart, cfg.EveningEnd, "下班卡"},
	}
	for _, window := range windows {
		startDuration, errStart := clock.ParseClockTime(window.start)
		endDuration, errEnd := clock.ParseClockTime(window.end)
		if errStart != nil || errEnd != nil {
			continue
		}
		wallTime := func(offset time.Duration) time.Time {
			return time.Date(now.Year(), now.Month(), now.Day(), int(offset/time.Hour), int(offset/time.Minute)%60, int(offset/time.Second)%60, 0, now.Location())
		}
		start, end := wallTime(startDuration), wallTime(endDuration)
		if now.After(end) || now.Before(start.Add(-time.Duration(cfg.WindowLead)*time.Second)) {
			continue
		}
		span := int(end.Sub(start).Seconds())
		if span <= 0 {
			continue
		}
		number, err := rand.Int(rand.Reader, big.NewInt(int64(span)+1))
		if err != nil {
			return RandomStartPlan{}
		}
		target := start.Add(time.Duration(number.Int64()) * time.Second)
		delay := int((target.Sub(now) + time.Second - 1) / time.Second)
		if delay < 0 {
			delay = 0
		}
		description := fmt.Sprintf("%s窗口 %s - %s", window.label, start.Format("15:04"), end.Format("15:04"))
		return RandomStartPlan{Delay: delay, Description: description, Target: target, HasTarget: true}
	}
	return RandomStartPlan{}
}

// DayType 返回今天的类型描述（工作日 / 休息日 / 节假日…）。
func DayType(cfg *config.Config) string {
	_, dayType := Check(cfg)
	return dayType
}
