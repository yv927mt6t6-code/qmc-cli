package workday

import (
	"io"
	"net/http"
	"net/http/httptest"
	"qmc-attendance/internal/config"
	"strings"
	"testing"
	"time"
)

func TestHolidayFlagParsing(t *testing.T) {
	cases := []struct {
		value    any
		expected bool
		ok       bool
	}{
		{"0", false, true},
		{"1", true, true},
		{float64(0), false, true},
		{float64(1), true, true},
		{"", false, false},
		{nil, false, false},
	}
	for _, item := range cases {
		got, ok := holidayFlag(item.value)
		if got != item.expected || ok != item.ok {
			t.Fatalf("holidayFlag(%v) = %v,%v，期望 %v,%v", item.value, got, ok, item.expected, item.ok)
		}
	}
}

func TestPlanRandomStartReturnsPlanInsideWindow(t *testing.T) {
	cfg := &config.Config{
		RandomStart:  true,
		WindowLead:   600,
		MorningStart: "08:18", MorningEnd: "08:25",
		EveningStart: "19:20", EveningEnd: "20:30",
	}
	now := time.Date(2026, 12, 21, 8, 15, 0, 0, time.Local)
	plan := Plan(cfg, now)
	if !plan.HasTarget {
		t.Fatal("08:15 触发应落在上班窗口的提前量内")
	}
	start := time.Date(2026, 12, 21, 8, 18, 0, 0, time.Local)
	end := time.Date(2026, 12, 21, 8, 25, 0, 0, time.Local)
	if plan.Target.Before(start) || plan.Target.After(end) {
		t.Fatalf("随机时刻 %s 超出窗口 %s - %s", plan.Target, start, end)
	}
	if plan.Delay <= 0 {
		t.Fatalf("08:15 触发应等待到窗口内的随机时刻，实际 delay=%d", plan.Delay)
	}
}

func TestCheckAtUsesSuppliedDateAndFallback(t *testing.T) {
	saturday := time.Date(2026, 12, 19, 0, 30, 0, 0, time.FixedZone("test", 8*3600))
	monday := saturday.AddDate(0, 0, 2)
	for _, tc := range []struct {
		name   string
		now    time.Time
		status int
		body   string
		work   bool
		detail string
	}{
		{"makeup", saturday, 200, `{"code":200,"result":{"list":[{"isnotwork":0,"name":"调休"}]}}`, true, "工作日（调休）"},
		{"holiday", monday, 200, `{"code":200,"result":{"list":[{"isnotwork":"1","name":"示例节日"}]}}`, false, "节假日（示例节日）"},
		{"ordinary", monday, 200, `{"code":200,"result":{"list":[{"isnotwork":false}]}}`, true, "工作日"},
		{"rest", saturday, 200, `{"code":200,"result":{"list":[{"isnotwork":true}]}}`, false, "休息日"},
		{"bad flag", monday, 200, `{"code":200,"result":{"list":[{"isnotwork":2}]}}`, true, "本地判断"},
		{"http error", saturday, 503, "", false, "本地判断"},
		{"broken", monday, 200, "{", true, "本地判断"},
		{"code", saturday, 200, `{"code":403,"msg":"示例"}`, false, "本地判断"},
		{"empty", monday, 200, `{"code":200,"result":{"list":[]}}`, true, "本地判断"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("QMC_LOG_DIR", t.TempDir())
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("date") != tc.now.Format(time.DateOnly) || r.URL.Query().Get("key") != "a&b" {
					t.Error("请求日期或密钥编码错误")
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			work, detail := checkAt(&config.Config{TianAPIKey: "a&b"}, tc.now, server.URL)
			if work != tc.work || !strings.Contains(detail, tc.detail) {
				t.Fatalf("工作日判断结果 %t，说明 %q", work, detail)
			}
		})
	}
	t.Setenv("QMC_LOG_DIR", t.TempDir())
	if work, _ := CheckAt(&config.Config{}, saturday); work {
		t.Fatal("缺少密钥时应按本地周末跳过")
	}
	if work, _ := checkAt(&config.Config{TianAPIKey: "example"}, monday, "unsupported://example.invalid"); !work {
		t.Fatal("网络失败时应按本地工作日执行")
	}
}
