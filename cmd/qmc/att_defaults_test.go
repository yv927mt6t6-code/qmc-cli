package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/cryptotest"
	"testing/synctest"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/log"
)

// 仅供虚拟时钟下的本地有效期检查，不含真实账号、组织、签名或密码。
func withSampleSession(t *testing.T) {
	t.Helper()
	emptyEnv(t)
	time.Sleep(time.Until(time.Date(2000, 1, 2, 12, 0, 0, 0, time.Local)))
	claims := fmt.Sprintf(`{"client_id":%q,"userName":"sample","exp":%d}`, api.OAuthClientID, time.Now().Add(time.Hour).Unix())
	t.Setenv("QMC_ATTENDANCE_TOKEN", "sample."+base64.RawURLEncoding.EncodeToString([]byte(claims))+".unsigned")
	verbose, output := log.VerboseEnabled, log.Current()
	t.Cleanup(func() { log.VerboseEnabled = verbose; log.SetOutput(output) })
	log.SetOutput(nil)
}

// 单日离线组装平时不写详细日志，用同一日志通道检查是否意外开启了 --verbose。
func runQuietly(t *testing.T, args ...string) string {
	t.Helper()
	const marker = "示例详细日志"
	var code int
	out, diag := captureBoth(t, func() {
		code = run(args)
		log.Verbose(marker)
	})
	if code != 0 || diag != "" {
		first, _, _ := strings.Cut(out, "\n")
		t.Fatalf("预期成功，实际退出码 %d，首行 %q，标准错误 %q", code, first, diag)
	}
	if strings.Contains(out, marker) {
		t.Error("省略 --verbose 时不应输出详细日志")
	}
	return out
}

func TestRunSingleDayRequestDefaults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		withSampleSession(t)
		forbidRequests(t)
		const form = `{"formDefId":"sample","formId":"example","assemblyList":[
			{"type":"date","id":"day","props":{"required":true}},
			{"type":"textarea","id":"note","props":{"label":"理由","required":true}}]}`
		path := filepath.Join(t.TempDir(), "form.json")
		if err := os.WriteFile(path, []byte(form), 0o600); err != nil {
			t.Fatal(err)
		}
		args := []string{"att", "request", "--date", "2026-01-05", "--shift", "上班", "--reason", "示例理由", "--form-model", path}
		out := runQuietly(t, args...)
		if !strings.Contains(out, "审批与抄送：未核实") || !strings.Contains(out, "读取表单：0 次网络请求") ||
			!strings.Contains(out, "sent=false") || strings.Contains(out, "bodyData") {
			t.Error("单日补卡默认应显示本地表单摘要，不获取审批预览、不打印密文、不提交")
		}
		// 默认没有 --dry-run，显式 --confirm 才会组装密文，依然不能发送。
		out = runQuietly(t, append(args, "--confirm")...)
		if !strings.Contains(out, "bodyData") || !strings.Contains(out, "sent=false") {
			t.Error("单独指定 --confirm 应只在本地组装密文")
		}
	})
}

// 本地响应复用 API 的离线封装，测试请求与响应从同一随机种子开始，每次往返后重置。
// 不解析请求中的凭据，也不把任何请求转给实际传输层。
type attendanceFixture struct {
	t     *testing.T
	paths []string
}

func (f *attendanceFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		req.Body.Close()
	}
	path := strings.TrimPrefix(req.URL.String(), api.OAAPIBase)
	f.paths = append(f.paths, path)
	var result json.RawMessage
	switch path {
	case api.ClockQueryPath:
		result = json.RawMessage(`{"effectiveTime":["00:00-23:59"],"userInfo":{"groupPlaceList":[
			{"placeName":"示例东区","lng":1,"lat":1},{"placeName":"示例西区","lng":2,"lat":2}]}}`)
	case api.MatchNodePath:
		result = json.RawMessage(`{"result":{"clockAddress":"示例西区","shiftType":1}}`)
	case api.CensusMonthUserPath:
		result = json.RawMessage(`{"late":1}`)
	case api.CensusMonthEvPath:
		result = json.RawMessage(`[{"dayOfMonth":"2000-01-01","preOrNext":2,"attShiftInfoList":[
			{"times":[{"censusNodes":[{"isNeedclock":1,"clockState":1}]}]}]}]`)
	default:
		return nil, fmt.Errorf("意外的业务请求")
	}
	cryptotest.SetGlobalRandom(f.t, 1)
	client := api.NewAttendanceClient("", "", time.Second)
	response, err := client.PrepareReapplyRequest(path, map[string]any{"success": true, "result": result}, "")
	if err != nil {
		return nil, err
	}
	cryptotest.SetGlobalRandom(f.t, 1)
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(response.Summary().BodyData))}, nil
}

func TestRunAttendanceDefaults(t *testing.T) {
	for _, test := range []struct {
		command, text string
		requests      []string
	}{
		{"att", "按每日明细核对（截至 2000-01-01", []string{api.ClockQueryPath, api.CensusMonthUserPath, api.CensusMonthEvPath}},
		{"att status", "今日签到记录", []string{api.ClockQueryPath, api.ClockQueryPath}},
		{"att list", "可签到的考勤点", []string{api.ClockQueryPath, api.ClockQueryPath}},
		{"att checkin --dry-run", "将在 示例西区 签到", []string{api.ClockQueryPath, api.ClockQueryPath, api.MatchNodePath}},
	} {
		t.Run(test.command, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				withSampleSession(t)
				t.Setenv("QMC_PLACE_NAME", "示例西区")
				t.Setenv("QMC_LOCATION_JITTER", "0")
				file := os.Getenv("QMC_ENV_FILE")
				before, err := os.Stat(file)
				if err != nil {
					t.Fatal(err)
				}
				fixture, previous := &attendanceFixture{t: t}, http.DefaultTransport
				http.DefaultTransport = fixture
				t.Cleanup(func() { http.DefaultTransport = previous })
				cryptotest.SetGlobalRandom(t, 1)
				out := runQuietly(t, strings.Fields(test.command)...)
				if !strings.Contains(out, test.text) || strings.Contains(out, "已写进") {
					t.Errorf("应以文本显示 %q，不修改默认地点，实际 %q", test.text, out)
				}
				if !slices.Equal(fixture.paths, test.requests) {
					t.Errorf("探测及业务请求应为 %v，实际 %v", test.requests, fixture.paths)
				}
				if after, err := os.Stat(file); err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
					t.Error("未指定 --use 时不应写入 .env")
				}
			})
		})
	}
}

// status 是只读操作，业务层不使用 DryRun，输出和请求无法区分两种模式。
func TestStatusDryRunIsOptIn(t *testing.T) {
	for _, args := range [][]string{nil, {"--dry-run"}} {
		flags, set := newFlagSet("att status")
		if _, err := parseFlags(flags, args); err != nil || set.options().DryRun != (len(args) != 0) {
			t.Errorf("att status %v 只应在显式指定 --dry-run 时启用演练", args)
		}
	}
}
