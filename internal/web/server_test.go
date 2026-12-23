package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/flow"
)

type fakeCheckinClient struct {
	submits int
	queries int
}

func (f *fakeCheckinClient) PickVerifiedLocation(state map[string]any, ratio float64, placeName string, jitter bool, tries int, expectShift int) (api.PickedLocation, error) {
	return api.PickedLocation{Lng: 121.4, Lat: 30.9, Detail: "示例园区"}, nil
}

func (f *fakeCheckinClient) SubmitClock(lng, lat float64, clockWay, clockURL, clockAddressURL string) (map[string]any, error) {
	f.submits++
	return map[string]any{}, nil
}

func (f *fakeCheckinClient) QueryClock() (map[string]any, error) {
	f.queries++
	return map[string]any{}, nil
}

func testConfig(t *testing.T, initial string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func testServer(t *testing.T, initial string) (*httptest.Server, *fakeCheckinClient) {
	t.Helper()
	client := &fakeCheckinClient{}
	server := NewServer(testConfig(t, initial), "test")
	server.client = func(token string) flow.CheckinClient { return client }
	server.stateFor = func(token string) (map[string]any, error) {
		client.queries++
		return map[string]any{
			"effectiveTime": []any{"07:00-09:30"},
			"userInfo": map[string]any{
				"groupPlaceList": []any{
					map[string]any{"placeName": "示例园区", "lng": "121.400000", "lat": "30.900000", "placeRange": "100"},
				},
			},
		}, nil
	}
	server.now = func() time.Time { return time.Date(2026, 12, 23, 8, 20, 0, 0, time.Local) }
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)
	return httpServer, client
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	response, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(body)
}

func postJSON(t *testing.T, url, body string) (int, string) {
	t.Helper()
	response, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(payload)
}

const testToken = "eyJhbGciOiJIUzI1NiJ9.eyJleHAiOjQxMDI0NDQ4MDB9.c2ln"
const testEnv = "QMC_ATTENDANCE_TOKEN=" + testToken + "\n" +
	"QMC_PHONE=13800000000\n" +
	"QMC_PASSWORD=" + "测试" + "专用" + "密码\n"

func TestUnconfirmedCheckinDoesNotSubmit(t *testing.T) {
	server, client := testServer(t, testEnv)
	code, body := postJSON(t, server.URL+"/api/checkin", `{"place":"示例园区","confirm":false}`)
	if code != http.StatusOK {
		t.Fatalf("预检该返回 200，实际 %d：%s", code, body)
	}
	if !strings.Contains(body, `"confirmed":false`) || !strings.Contains(body, "示例园区") {
		t.Fatalf("预检响应缺确认标记或点位：%s", body)
	}
	if client.submits != 0 {
		t.Fatalf("未确认不该提交，实际 %d 次", client.submits)
	}
}

func TestConfirmedCheckinSubmitsAndReviews(t *testing.T) {
	server, client := testServer(t, testEnv)
	code, body := postJSON(t, server.URL+"/api/checkin", `{"place":"示例园区","confirm":true}`)
	if code != http.StatusOK {
		t.Fatalf("确认提交该返回 200，实际 %d：%s", code, body)
	}
	if client.submits != 1 {
		t.Fatalf("确认后该提交一次，实际 %d 次", client.submits)
	}
	if !strings.Contains(body, `"confirmed":true`) {
		t.Fatalf("响应该标记确认：%s", body)
	}
}

func TestUpdateConfigsValidatesFieldErrors(t *testing.T) {
	server, _ := testServer(t, testEnv)
	code, body := postJSON(t, server.URL+"/api/configs", `{"items":[{"key":"QMC_NOPE","value":"x"},{"key":"RANDOM_START_ENABLED","value":"maybe"}]}`)
	if code != http.StatusBadRequest {
		t.Fatalf("非法配置该返回 400，实际 %d：%s", code, body)
	}
	for _, expected := range []string{"QMC_NOPE", "RANDOM_START_ENABLED", "只能是"} {
		if !strings.Contains(body, expected) {
			t.Fatalf("字段错误缺 %s：%s", expected, body)
		}
	}
}

func TestConfigsMasksSecrets(t *testing.T) {
	server, _ := testServer(t, testEnv)
	code, body := get(t, server.URL+"/api/configs")
	if code != http.StatusOK {
		t.Fatalf("配置读取该返回 200，实际 %d", code)
	}
	if strings.Contains(body, "测试") && strings.Contains(body, "专用") && strings.Contains(body, "密码") {
		t.Fatal("敏感值不该明文返回")
	}
	if !strings.Contains(body, "********") {
		t.Fatalf("敏感值该打码：%s", body)
	}
}

func TestScheduleEndpointIsReadOnly(t *testing.T) {
	server, _ := testServer(t, testEnv)
	code, body := get(t, server.URL+"/api/schedule")
	if code != http.StatusOK {
		t.Fatalf("定时任务读取该返回 200，实际 %d：%s", code, body)
	}
	if !strings.Contains(body, `"backend"`) {
		t.Fatalf("定时任务响应该包含后端：%s", body)
	}
}

func TestDecodeJSONRejectsInvalidInput(t *testing.T) {
	server, _ := testServer(t, testEnv)
	code, body := postJSON(t, server.URL+"/api/configs", `{bad`)
	if code != http.StatusBadRequest || !strings.Contains(body, "合法 JSON") {
		t.Fatalf("非法 JSON 该返回 400，实际 %d：%s", code, body)
	}
	code, body = postJSON(t, server.URL+"/api/configs", `{"items":[],"extra":1}`)
	if code != http.StatusBadRequest {
		t.Fatalf("未知字段该返回 400，实际 %d：%s", code, body)
	}
}

func TestIndexRenders(t *testing.T) {
	server, _ := testServer(t, testEnv)
	code, body := get(t, server.URL+"/")
	if code != http.StatusOK || !strings.Contains(body, "qmc 考勤面板") {
		t.Fatalf("首页应渲染，实际 %d：%q", code, body)
	}
	if !strings.Contains(body, "登录") {
		t.Fatal("首页应包含登录表单")
	}
}

func TestNormalizeAddr(t *testing.T) {
	got, err := normalizeAddr("127.0.0.1:18080")
	if err != nil || got != "127.0.0.1:18080" {
		t.Fatalf("合法地址不该报错：%v/%s", err, got)
	}
	if _, err := normalizeAddr("no-port"); err == nil {
		t.Fatal("缺端口该报错")
	}
	if _, err := normalizeAddr("127.0.0.1:not-a-port"); err == nil {
		t.Fatal("非法端口该报错")
	}
}
