package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
	"strings"
	"testing"
)

// fakeOAClient 是只读接口的假实现。
type fakeOAClient struct {
	count  int
	items  []api.OATaskRecord
	detail *api.OADetail
	flow   *api.OAActionRecords
	err    error

	listedKind  api.OAListKind
	listedPage  int
	listedSize  int
	listedTitle string
}

func (f *fakeOAClient) PendingCount(context.Context) (int, error) {
	return f.count, f.err
}

func (f *fakeOAClient) ListTasks(_ context.Context, kind api.OAListKind, page, size int, title string) ([]api.OATaskRecord, error) {
	f.listedKind, f.listedPage, f.listedSize, f.listedTitle = kind, page, size, title
	return f.items, f.err
}

func (f *fakeOAClient) FormDetail(context.Context, string, string) (*api.OADetail, error) {
	return f.detail, f.err
}

func (f *fakeOAClient) ActionRecords(context.Context, string) (*api.OAActionRecords, error) {
	return f.flow, f.err
}

// stubOA 把 token 获取与客户端换成假的。
func stubOA(t *testing.T, client *fakeOAClient) *fakeOAClient {
	t.Helper()
	previous := OpenOA
	OpenOA = func(context.Context, *config.Config) (OAReader, error) { return client, nil }
	t.Cleanup(func() { OpenOA = previous })
	return client
}

// 数量：文本与 JSON 都要对。
func TestRunOACount(t *testing.T) {
	stubOA(t, &fakeOAClient{count: 3})
	output := captureStdout(t, func() {
		if code := RunOA(&config.Config{}, Options{}, "count"); code != 0 {
			t.Fatalf("RunOA code = %d", code)
		}
	})
	if !strings.Contains(output, "3") {
		t.Errorf("输出里该有数量：%q", output)
	}

	stubOA(t, &fakeOAClient{count: 5})
	output = captureStdout(t, func() {
		if code := RunOA(&config.Config{}, Options{JSONOut: true}, "count"); code != 0 {
			t.Fatalf("RunOA code = %d", code)
		}
	})
	var parsed map[string]int
	if err := json.Unmarshal([]byte(output), &parsed); err != nil {
		t.Fatalf("JSON 输出不该解析失败：%v\n%s", err, output)
	}
	if parsed["pendingCount"] != 5 {
		t.Errorf("JSON 数量不对：%v", parsed)
	}
}

// 列表：口径、分页、标题筛选都要透传，输出里只放必要字段。
func TestRunOAList(t *testing.T) {
	client := stubOA(t, &fakeOAClient{items: []api.OATaskRecord{{
		Title:             "请假申请",
		LaunchTime:        "2026-12-30 09:12:00",
		InitiatorRealName: "张*",
		ApproveResultDesc: "审批中",
		FormModelCode:     "leave_sample",
		FormInstID:        "1234567890123456789",
		ProcessInstanceID: "9876543210987654321",
		Summary:           []api.OASummaryField{{Key: "请假类型", Value: "年假"}},
	}}})
	output := captureStdout(t, func() {
		options := Options{OAType: "mine", OAPage: 2, OASize: 10, OATitle: "请假"}
		if code := RunOA(&config.Config{}, options, "list"); code != 0 {
			t.Fatalf("RunOA code = %d", code)
		}
	})
	if client.listedKind != api.OAListCreatedByMe {
		t.Errorf("口径 = %q", client.listedKind)
	}
	if client.listedPage != 2 || client.listedSize != 10 || client.listedTitle != "请假" {
		t.Errorf("分页或筛选没透传：%d %d %q", client.listedPage, client.listedSize, client.listedTitle)
	}
	for _, want := range []string{"请假申请", "张*", "审批中", "1234567890123456789", "9876543210987654321", "请假类型", "leave_sample"} {
		if !strings.Contains(output, want) {
			t.Errorf("输出里该有 %q：%q", want, output)
		}
	}

	// 空列表也要有话说。
	stubOA(t, &fakeOAClient{items: nil})
	output = captureStdout(t, func() {
		if code := RunOA(&config.Config{}, Options{OAPage: 1, OASize: 30}, "list"); code != 0 {
			t.Fatalf("RunOA code = %d", code)
		}
	})
	if !strings.Contains(output, "没有符合条件") {
		t.Errorf("空列表该有提示：%q", output)
	}
}

// 列表的 JSON 输出：字段要够用但别多。
func TestRunOAListJSON(t *testing.T) {
	stubOA(t, &fakeOAClient{items: []api.OATaskRecord{{Title: "请假申请", FormInstID: "1234567890123456789"}}})
	output := captureStdout(t, func() {
		options := Options{JSONOut: true, OAPage: 1, OASize: 30}
		if code := RunOA(&config.Config{}, options, "list"); code != 0 {
			t.Fatalf("RunOA code = %d", code)
		}
	})
	var parsed struct {
		Kind  string             `json:"kind"`
		Page  int                `json:"page"`
		Count int                `json:"count"`
		Items []api.OATaskRecord `json:"items"`
	}
	if err := json.Unmarshal([]byte(output), &parsed); err != nil {
		t.Fatalf("JSON 输出不该解析失败：%v\n%s", err, output)
	}
	if parsed.Kind != "penDing" || parsed.Page != 1 || parsed.Count != 1 {
		t.Errorf("JSON 头部不对：%+v", parsed)
	}
	if parsed.Items[0].FormInstID != "1234567890123456789" {
		t.Errorf("JSON 里的表单实例 id 不对：%q", parsed.Items[0].FormInstID)
	}
	if strings.Contains(output, "initiatorId") {
		t.Errorf("JSON 里不该带发起人 id：%s", output)
	}
}

// 详情与流转。
func TestRunOADetailAndFlow(t *testing.T) {
	stubOA(t, &fakeOAClient{detail: &api.OADetail{
		FormInstID: "1234567890123456789",
		Title:      "请假申请",
		Fields:     []api.OAFormField{{Key: "leaveType", Label: "请假类型", Value: "年假"}},
	}})
	output := captureStdout(t, func() {
		options := Options{OAFormInstID: "1234567890123456789"}
		if code := RunOA(&config.Config{}, options, "detail"); code != 0 {
			t.Fatalf("RunOA code = %d", code)
		}
	})
	if !strings.Contains(output, "请假类型") || !strings.Contains(output, "年假") {
		t.Errorf("详情输出不对：%q", output)
	}

	stubOA(t, &fakeOAClient{flow: &api.OAActionRecords{
		ProcessCode: "qingjia_new",
		Nodes: []api.OANode{{
			NodeName: "部门经理审批", StatusDesc: "同意", ApprovalTime: "2026-12-30 10:00:00",
			Operators: []string{"李*"}, Opinion: "同意",
		}},
	}})
	output = captureStdout(t, func() {
		options := Options{OAProcessInstanceID: "9876543210987654321"}
		if code := RunOA(&config.Config{}, options, "flow"); code != 0 {
			t.Fatalf("RunOA code = %d", code)
		}
	})
	if !strings.Contains(output, "部门经理审批") || !strings.Contains(output, "李*") {
		t.Errorf("流转输出不对：%q", output)
	}
}

// 参数错误要在发请求之前就挡住。
func TestRunOARejectsBadArguments(t *testing.T) {
	client := &fakeOAClient{}
	stubOA(t, client)
	logins := 0
	OpenOA = func(context.Context, *config.Config) (OAReader, error) {
		logins++
		return client, nil
	}
	cases := []struct {
		action  string
		options Options
	}{
		{"list", Options{OAType: "乱写"}},
		{"list", Options{OAPage: 0, OASize: 30}},
		{"list", Options{OAPage: 1, OASize: api.OAMaxPageSize + 1}},
		{"list", Options{OAPage: api.OAMaxPage + 1, OASize: 30}},
		{"list", Options{OAPage: 1, OASize: 10, OATitle: "示例\n标题"}},
		{"list", Options{OAPage: 1, OASize: 10, OATitle: "--json"}},
		{"detail", Options{}},
		{"detail", Options{OAFormInstID: "--help"}},
		{"detail", Options{OAFormInstID: "123", OAFormKey: "../bad"}},
		{"flow", Options{}},
		{"flow", Options{OAProcessInstanceID: "bad\nid"}},
	}
	for _, item := range cases {
		if code := RunOA(&config.Config{}, item.options, item.action); code != 2 {
			t.Errorf("%s 参数错误该返回 2，实际 %d", item.action, code)
		}
	}
	if client.listedKind != "" || logins != 0 {
		t.Error("参数不对时不该鉴权或发请求")
	}
}

// 没登录时提示去登录，不说别的。
func TestRunOANotLoggedIn(t *testing.T) {
	previous := OpenOA
	OpenOA = func(context.Context, *config.Config) (OAReader, error) {
		return nil, auth.ErrNotLoggedIn
	}
	t.Cleanup(func() { OpenOA = previous })
	output := captureStderr(t, func() {
		if code := RunOA(&config.Config{}, Options{}, "count"); code != 1 {
			t.Fatalf("RunOA code = %d", code)
		}
	})
	if !strings.Contains(output, "未登录") {
		t.Errorf("该提示未登录：%q", output)
	}
}

// 失败信息里不能带 token 或原始响应。
func TestRunOAFailureDoesNotLeakSecrets(t *testing.T) {
	const marker = "private-test-secret"
	previous := log.VerboseEnabled
	t.Cleanup(func() { log.VerboseEnabled = previous })
	for _, cause := range []error{nil, auth.ErrWrongPassword, auth.ErrNotLoggedIn, errors.New(marker)} {
		stubOA(t, &fakeOAClient{err: errors.New("Bearer " + marker)})
		if cause != nil {
			OpenOA = func(context.Context, *config.Config) (OAReader, error) {
				return nil, fmt.Errorf("ticket=%s: %w", marker, cause)
			}
		}
		for _, jsonOut := range []bool{false, true} {
			log.VerboseEnabled = jsonOut
			var code int
			var diagnostic string
			output := captureStdout(t, func() {
				diagnostic = captureStderr(t, func() {
					code = RunOA(&config.Config{}, Options{JSONOut: jsonOut}, "count")
				})
			})
			if code != 1 || output != "" || diagnostic == "" || strings.Contains(diagnostic, marker) {
				t.Error("认证和业务错误必须只写安全诊断到 stderr")
			}
		}
	}
}

func TestRunOAJSONWriteFailure(test *testing.T) {
	stubOA(test, &fakeOAClient{detail: &api.OADetail{Title: "示例"}, flow: &api.OAActionRecords{Nodes: []api.OANode{}}})
	closed, err := os.CreateTemp(test.TempDir(), "closed")
	if err != nil {
		test.Fatal(err)
	}
	closed.Close()
	previous := os.Stdout
	defer func() { os.Stdout = previous }()
	os.Stdout = closed
	options := Options{JSONOut: true, OAPage: 1, OASize: 30, OAFormInstID: "123", OAProcessInstanceID: "456"}
	for _, action := range []string{"count", "list", "detail", "flow"} {
		var code int
		diagnostic := captureStderr(test, func() { code = RunOA(&config.Config{}, options, action) })
		if code != 1 || !strings.Contains(diagnostic, "JSON 写出失败") {
			test.Errorf("%s: JSON 写出失败不能返回成功", action)
		}
	}
}

func TestRunOAEmptyCollections(test *testing.T) {
	stubOA(test, &fakeOAClient{flow: &api.OAActionRecords{}})
	options := Options{JSONOut: true, OAPage: 1, OASize: 30, OAProcessInstanceID: "123"}
	for action, key := range map[string]string{"list": "items", "flow": "nodes"} {
		var code int
		output := captureStdout(test, func() { code = RunOA(&config.Config{}, options, action) })
		var result map[string]json.RawMessage
		if code != 0 || json.Unmarshal([]byte(output), &result) != nil || string(result[key]) != "[]" {
			test.Errorf("%s 合法空集合应输出 []", action)
		}
	}
}

// 授权隔离：OA 查询不改考勤登录态，也不写 .env。
func TestRunOADoesNotTouchAttendanceStateOrEnvFile(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	original := "QMC_PHONE=13000000000\nQMC_PASSWORD=example-pass\nQMC_ATTENDANCE_TOKEN=attendance-token\n"
	if err := os.WriteFile(envFile, []byte(original), 0o600); err != nil {
		t.Fatalf("写 .env 失败: %v", err)
	}
	cfg, err := config.LoadFrom(envFile)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	stubOA(t, &fakeOAClient{count: 1})
	// 考勤的 token 入口一旦被调用就说明隔离没做到。
	previous := AuthEnsureToken
	AuthEnsureToken = func(*config.Config, bool) (string, error) {
		t.Error("OA 查询不该碰考勤 token")
		return "", nil
	}
	t.Cleanup(func() { AuthEnsureToken = previous })

	captureStdout(t, func() {
		if code := RunOA(cfg, Options{}, "count"); code != 0 {
			t.Fatalf("RunOA code = %d", code)
		}
	})
	if cfg.Token != "attendance-token" {
		t.Errorf("考勤 token 被改了：%q", cfg.Token)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("读 .env 失败: %v", err)
	}
	if string(data) != original {
		t.Errorf(".env 被改写了：%q", string(data))
	}
}
