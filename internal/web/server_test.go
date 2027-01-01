package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/flow"
	"qmc-attendance/internal/notify"
)

type fakeCheckinClient struct {
	before    map[string]any
	submitErr error
	submits   int
	queries   int
}

func (f *fakeCheckinClient) PickVerifiedLocation(ctx context.Context, state map[string]any, ratio float64, placeName string, jitter bool, tries int, expectShift int) (api.PickedLocation, error) {
	f.before = state
	return api.PickedLocation{
		Lng:    121.4,
		Lat:    30.9,
		Center: [2]float64{121.400100, 30.900100},
		Detail: "示例园区",
	}, nil
}

func (f *fakeCheckinClient) SubmitClock(ctx context.Context, lng, lat float64, clockWay, clockURL, clockAddressURL string) (map[string]any, error) {
	f.submits++
	if f.submitErr != nil {
		return map[string]any{}, f.submitErr
	}
	return map[string]any{}, nil
}

func (f *fakeCheckinClient) QueryClock(context.Context) (map[string]any, error) {
	f.queries++
	if f.before != nil {
		return map[string]any{"result": f.before}, nil
	}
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
	server.client = func(*config.Config) flow.CheckinClient { return client }
	server.stateFor = func(context.Context, *config.Config) (map[string]any, error) {
		client.queries++
		return map[string]any{
			"effectiveTime": []any{"07:00-09:30"},
			"userInfo": map[string]any{
				"realname": "张三",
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

func testServerWithNotify(t *testing.T, initial string) (*httptest.Server, *fakeCheckinClient, *[]notify.Message) {
	t.Helper()
	client := &fakeCheckinClient{}
	server := NewServer(testConfig(t, initial), "test")
	server.client = func(*config.Config) flow.CheckinClient { return client }
	server.stateFor = func(context.Context, *config.Config) (map[string]any, error) {
		client.queries++
		return map[string]any{
			"effectiveTime": []any{"07:00-09:30"},
			"userInfo": map[string]any{
				"realname": "张三",
				"groupPlaceList": []any{
					map[string]any{"placeName": "示例园区", "lng": "121.400000", "lat": "30.900000", "placeRange": "100"},
				},
			},
		}, nil
	}
	server.now = func() time.Time { return time.Date(2026, 12, 23, 8, 20, 0, 0, time.Local) }
	sent := []notify.Message{}
	server.sendResult = func(cfg *config.Config, message notify.Message) notify.Outcome {
		sent = append(sent, message)
		return notify.OutcomeSent
	}
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)
	return httpServer, client, &sent
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	response, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	bodyBytes, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	body := string(bodyBytes)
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

const testToken = "header.eyJjbGllbnRfaWQiOiAia3Fka19hcHAiLCAidXNlck5hbWUiOiAiMTM4MDAwMDAwMDAiLCAiY29tcGFueUlkIjogImV4YW1wbGUtb3JnIiwgImV4cCI6IDQxMDI0NDQ4MDB9.signature"
const expiredToken = "header.eyJjbGllbnRfaWQiOiAia3Fka19hcHAiLCAidXNlck5hbWUiOiAiMTM4MDAwMDAwMDAiLCAiY29tcGFueUlkIjogImV4YW1wbGUtb3JnIiwgImV4cCI6IDF9.signature"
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

func TestCheckinPreviewJSONFields(t *testing.T) {
	server, client := testServer(t, testEnv)
	code, body := postJSON(t, server.URL+"/api/checkin", `{"place":"示例园区","confirm":false}`)
	if code != http.StatusOK {
		t.Fatalf("预检该返回 200，实际 %d：%s", code, body)
	}
	var payload struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("预检响应不是合法 JSON：%v\n%s", err, body)
	}
	result := payload.Result
	for _, key := range []string{"userName", "placeName", "slotLabel", "detail", "lng", "lat", "offsetM"} {
		if _, ok := result[key]; !ok {
			t.Fatalf("预检响应缺 %s：%s", key, body)
		}
	}
	if result["userName"] != "张三" || result["placeName"] != "示例园区" || result["slotLabel"] != "上班卡" || result["detail"] != "示例园区" {
		t.Fatalf("预检缺少用户、点位、场次或详情：%s", body)
	}
	if result["lng"] != 121.4 || result["lat"] != 30.9 || result["offsetM"].(float64) <= 0 {
		t.Fatalf("预检缺少坐标或偏移：%s", body)
	}
	if result["dryRun"] != true || client.submits != 0 {
		t.Fatalf("预检必须是未提交：%s / %d 次", body, client.submits)
	}
}

func TestCheckinPreviewRendersFallbacks(t *testing.T) {
	page, err := static.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source := string(page)
	for _, expected := range []string{
		"text(r.userName)", "const place=text(r.placeName)", "text(r.slotLabel)", "const detailValue=text(r.detail,'—')",
		"r.lng===undefined?'—':r.lng", "r.offsetM===undefined?'—':Number(r.offsetM).toFixed(1)",
	} {
		if !strings.Contains(source, expected) {
			t.Fatalf("预检渲染缺空值兜底 %s", expected)
		}
	}
	for _, forbidden := range []string{"${r.userName}", "${r.offsetM}"} {
		if strings.Contains(source, forbidden) {
			t.Fatalf("预检渲染不得直接输出可能为 undefined 的字段：%s", forbidden)
		}
	}
}

func TestConfirmedCheckinSubmitsAndReviews(t *testing.T) {
	server, client := testServer(t, testEnv)
	code, body := postJSON(t, server.URL+"/api/checkin", confirmBody(t, server.URL))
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

// web 预检不发通知；确认后的真实成功与失败发同样结构的通知。
func TestWebManualCheckinNotifications(t *testing.T) {
	server, client, sent := testServerWithNotify(t, testEnv)
	code, body := postJSON(t, server.URL+"/api/checkin", `{"place":"示例园区","confirm":false}`)
	if code != http.StatusOK || client.submits != 0 || len(*sent) != 0 {
		t.Fatalf("预检不该发通知：%d / %s / %d", code, body, len(*sent))
	}

	code, body = postJSON(t, server.URL+"/api/checkin", confirmBody(t, server.URL))
	if code != http.StatusOK || client.submits != 1 || len(*sent) != 1 {
		t.Fatalf("确认提交该发一条通知：%d / %s / %d", code, body, len(*sent))
	}
	if (*sent)[0].Title != "⚠️ 签到已受理，待复核" {
		t.Fatalf("成功通知标题不对：%+v", (*sent)[0])
	}

	*sent = nil
	client.submitErr = errors.New("示例提交失败")
	code, _ = postJSON(t, server.URL+"/api/checkin", confirmBody(t, server.URL))
	if code != http.StatusBadGateway || len(*sent) != 1 {
		t.Fatalf("确认失败该发一条通知：%d / %d", code, len(*sent))
	}
	if (*sent)[0].Title != "⚠️ 签到受理状态未知" || strings.Contains(RenderForTest((*sent)[0]), "示例提交失败") {
		t.Fatalf("失败通知内容不对：%+v", (*sent)[0])
	}
}

// RenderForTest 供 web 包测试把通知渲染出来核对文字。
func RenderForTest(message notify.Message) string {
	return notify.RenderPlain(message)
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

// 定时任务的状态字段要能表达「任务已失效」：面板靠它提示重装。
func TestScheduleEndpointReportsStaleField(t *testing.T) {
	server, _ := testServer(t, testEnv)
	code, body := get(t, server.URL+"/api/schedule")
	if code != http.StatusOK {
		t.Fatalf("定时任务读取该返回 200，实际 %d：%s", code, body)
	}
	for _, field := range []string{`"stale"`, `"binary"`, `"running"`, `"pid"`} {
		if !strings.Contains(body, field) {
			t.Fatalf("定时任务响应该包含 %s：%s", field, body)
		}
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
	response, err := http.Get(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	bodyBytes, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	body := string(bodyBytes)
	code := response.StatusCode
	if got := response.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("首页应禁止缓存，实际 Cache-Control=%q", got)
	}
	if got := response.Header.Get("X-QMC-UI-Version"); got != "v2" {
		t.Fatalf("首页应标记界面版本，实际 X-QMC-UI-Version=%q", got)
	}
	if code != http.StatusOK || !strings.Contains(body, "量子密信命令行控制台") {
		t.Fatalf("首页应渲染，实际 %d：%q", code, body)
	}
	if !strings.Contains(body, "登录") {
		t.Fatal("首页应包含登录表单")
	}
}

func TestStatusIncludesSelectedPlace(t *testing.T) {
	server, _ := testServer(t, testEnv+"\nQMC_PLACE_NAME=示例园区\n")
	code, body := get(t, server.URL+"/api/status")
	if code != http.StatusOK {
		t.Fatalf("状态读取该返回 200，实际 %d：%s", code, body)
	}
	if !strings.Contains(body, `"selected":"示例园区"`) {
		t.Fatalf("状态响应该包含本地默认考勤点：%s", body)
	}
}

func TestStatusUsesOrgNameForCompanyFallback(t *testing.T) {
	server, _ := testServer(t, testEnv+"\nQMC_ORG_NAME=示例科技\n")
	code, body := get(t, server.URL+"/api/status")
	if code != http.StatusOK {
		t.Fatalf("状态读取该返回 200，实际 %d：%s", code, body)
	}
	if !strings.Contains(body, `"company":"示例科技"`) {
		t.Fatalf("状态响应该用组织名兜底公司：%s", body)
	}
}

func TestStatusIncludesProfileIDsAndTodaySummary(t *testing.T) {
	server, _ := testServer(t, testEnv+"\nQMC_ORG_ID=example-org\nQMC_ORG_NAME=示例科技\n")
	code, body := get(t, server.URL+"/api/status")
	if code != http.StatusOK {
		t.Fatalf("状态读取该返回 200，实际 %d：%s", code, body)
	}
	for _, want := range []string{
		`"company":"示例科技"`,
		`"company_id":"example-org"`,
		`"depart_id":""`,
		`"today_summary"`,
		`"need_checkin":false`,
		`"missing_shifts":[]`,
		`"text":"今日已全部完成。"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("状态响应该包含 %s：%s", want, body)
		}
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

func TestAPIPostGuards(t *testing.T) {
	server := NewServer(testConfig(t, ""), "test")
	server.loginForToken = func(context.Context, *config.Config) (string, string, error) {
		t.Fatal("请求校验失败时不得进入登录流程")
		return "", "", nil
	}
	handler := server.Handler()
	for _, path := range []string{"/api/checkin", "/api/login", "/api/configs", "/api/reapply-preview", "/api/contacts/phone"} {
		t.Run(path, func(t *testing.T) {
			limit := maxRequestBody
			if path == "/api/contacts/phone" {
				limit = 4096
			}
			for _, item := range []struct {
				origin string
				size   int
				want   int
			}{
				{"https://example.invalid", 2, http.StatusForbidden},
				{"http://127.0.0.1:8800", limit, http.StatusBadRequest},
				{"", limit + 1, http.StatusRequestEntityTooLarge},
			} {
				req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8800"+path, strings.NewReader(strings.Repeat(" ", item.size)))
				req.Header.Set("Content-Type", "application/json")
				if item.origin != "" {
					req.Header.Set("Origin", item.origin)
				}
				// 分块请求也必须受限，不能依赖 Content-Length。
				req.ContentLength = -1
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				if w.Code != item.want || w.Header().Get("Cache-Control") != "no-store" {
					t.Errorf("来源 %q，长度 %d，期望 %d，实际 %d", item.origin, item.size, item.want, w.Code)
				}
			}
		})
	}
}

func TestCanceledRequestStopsState(t *testing.T) {
	server := NewServer(testConfig(t, testEnv), "test")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	server.stateFor = func(requestCtx context.Context, cfg *config.Config) (map[string]any, error) {
		close(started)
		select {
		case <-requestCtx.Done():
			return nil, requestCtx.Err()
		case <-time.After(3 * time.Second):
			return nil, errors.New("取消信号未到达查询")
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/list", nil))
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("请求未进入查询")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("取消后查询仍阻塞")
	}
}

func TestCanceledRenewalSkipsQueue(t *testing.T) {
	initial := strings.Replace(testEnv, testToken, expiredToken, 1)
	server := NewServer(testConfig(t, initial), "test")
	server.renewing <- struct{}{}
	defer func() { <-server.renewing }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan string, 1)
	go func() {
		_, _, reason := server.ensureToken(ctx, server.cfg.Load())
		done <- reason
	}()
	select {
	case reason := <-done:
		if !strings.Contains(reason, "取消") {
			t.Fatal("等待中的续期未识别取消")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("已取消的续期不应等待其他请求")
	}
}

func confirmBody(t *testing.T, base string) string {
	t.Helper()
	code, body := postJSON(t, base+"/api/checkin", `{"place":"示例园区"}`)
	var data struct {
		PreviewID string `json:"previewId"`
	}
	if code != 200 || json.Unmarshal([]byte(body), &data) != nil || data.PreviewID == "" {
		t.Fatal(code, body)
	}
	return `{"place":"示例园区","confirm":true,"previewId":"` + data.PreviewID + `"}`
}
func TestPreviewSingleUse(t *testing.T) {
	s, client := testServer(t, testEnv)
	body := confirmBody(t, s.URL)
	for i, want := range []int{200, 409} {
		if status, _ := postJSON(t, s.URL+"/api/checkin", body); status != want || client.submits != 1 {
			t.Fatal(i, status, client.submits)
		}
	}
}

// 并发双 confirm 只许提交一次：同一个 previewId 被两个请求同时拿走时，
// 后到的必须在锁里发现标记已被清空，落到 409，绝不能都提交。
func TestConcurrentConfirmSingleSubmit(t *testing.T) {
	s, client := testServer(t, testEnv)
	body := confirmBody(t, s.URL)
	const workers = 8
	codes := make([]int, workers)
	var start, done sync.WaitGroup
	start.Add(1)
	done.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer done.Done()
			start.Wait()
			codes[i], _ = postJSON(t, s.URL+"/api/checkin", body)
		}(i)
	}
	start.Done()
	done.Wait()
	successes := 0
	for i, status := range codes {
		if status == 200 {
			successes++
			continue
		}
		if status != 409 {
			t.Fatalf("第 %d 个 confirm 该是 200 或 409，实际 %d", i, status)
		}
	}
	if successes != 1 {
		t.Fatalf("并发双 confirm 只许一个成功，实际 %d 个 200：%v", successes, codes)
	}
	if client.submits != 1 {
		t.Fatalf("并发双 confirm 只许提交一次，实际 %d 次", client.submits)
	}
}
