package clock

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

func ParseClockTime(value string) (time.Duration, error) {
	parts := strings.Split(value, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, fmt.Errorf("时刻格式不对: %q", value)
	}
	nums := make([]int, len(parts))
	for i, part := range parts {
		number, err := strconv.Atoi(part)
		if err != nil {
			return 0, fmt.Errorf("时刻格式不对: %q", value)
		}
		nums[i] = number
	}
	duration := time.Duration(nums[0])*time.Hour + time.Duration(nums[1])*time.Minute
	if len(nums) == 3 {
		duration += time.Duration(nums[2]) * time.Second
	}
	return duration, nil
}
