package web

import (
	"net/http"
	"strings"
	"testing"
)

func TestEmptyConfigValueClearsKey(t *testing.T) {
	initial := testEnv + "\nQMC_PLACE_NAME=示例园区\n"
	server := NewServer(testConfig(t, initial), "test")
	mux := server.Handler()
	code, body := postJSONToMux(t, mux, "/api/configs", `{"items":[{"key":"QMC_PLACE_NAME","value":""}]}`)
	if code != http.StatusOK {
		t.Fatalf("空值清除该返回 200，实际 %d：%s", code, body)
	}
	if _, exists := server.cfg.FileValue("QMC_PLACE_NAME"); exists {
		t.Fatal("空值没有从 .env 清除键")
	}
	if !strings.Contains(body, `"updated":1`) {
		t.Fatalf("响应应更新一项：%s", body)
	}
}

func postJSONToMux(t *testing.T, handler http.Handler, path, body string) (int, string) {
	t.Helper()
	response := &responseRecorder{}
	request, err := http.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(response, request)
	return response.code, response.body
}

type responseRecorder struct {
	code   int
	body   string
	header http.Header
}

func (r *responseRecorder) Header() http.Header {
	if r.header == nil {
		r.header = http.Header{}
	}
	return r.header
}

func (r *responseRecorder) WriteHeader(code int) { r.code = code }

func (r *responseRecorder) Write(data []byte) (int, error) {
	r.body += string(data)
	return len(data), nil
}
