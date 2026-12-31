package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/cli"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
)

const (
	oaMarker    = "private-oa-fixture"
	oaFormID    = "1234567890123456789"
	oaProcessID = "9876543210987654321"
	oaFormCode  = "leave_sample"
)

type oaFixture string

func (fixture oaFixture) PendingCount(context.Context) (int, error) {
	if fixture == "business" {
		count, err := api.ParseOACount(map[string]any{"success": false, "code": 403, "message": "token=" + oaMarker})
		return count, fmt.Errorf("ticket=%s: %w", oaMarker, err)
	}
	return 7, nil
}

func oaFixtureFields() map[string]any {
	return map[string]any{
		"reason": map[string]any{"fieldData": []any{strings.Repeat("长内容", 100) + "末尾", map[string]any{
			"value":  oaMarker,
			"userId": oaMarker, "token": oaMarker, "fileUrl": "https://example.invalid/" + oaMarker,
		}}},
		"unknown": oaMarker, "employeeId": oaMarker, "附件": oaMarker,
		"duration": map[string]any{"componentType": "upload", "value": oaMarker},
		"remark":   "Bearer " + oaMarker,
	}
}

func (oaFixture) ListTasks(_ context.Context, kind api.OAListKind, page, size int, title string) ([]api.OATaskRecord, error) {
	if kind != api.OAListCreatedByMe || page != 2 || size != 10 || title != "示例" {
		return nil, errors.New("列表传参错误")
	}
	return api.ParseOATaskRecords(map[string]any{"code": 200, "result": map[string]any{
		"records": []any{map[string]any{
			"title": "张三示例\n\x1b+8613800001111", "launchTime": "2026-01-01",
			"businessKey": json.Number(oaFormID), "procInstId": json.Number(oaProcessID), "formModelCode": oaFormCode,
			"initiatorRealName": "张三", "initiatorId": oaMarker, "content": oaFixtureFields(),
		}},
	}})
}

func (oaFixture) FormDetail(_ context.Context, formID, formKey string) (*api.OADetail, error) {
	if formID != oaFormID || formKey != oaFormCode {
		return nil, errors.New("表单传参错误")
	}
	return api.ParseOADetail(map[string]any{"success": true, "result": map[string]any{
		"formInstId": json.Number(oaFormID), "title": "示例\x1b+8613800001111",
		"formData": oaFixtureFields(),
		"assemblyList": []any{map[string]any{
			"colName": "reason", "props": map[string]any{"label": "理由\t11010119900101123X"},
		}},
	}})
}

func (oaFixture) ActionRecords(_ context.Context, processID string) (*api.OAActionRecords, error) {
	if processID != oaProcessID {
		return nil, errors.New("流程传参错误")
	}
	return api.ParseOAActionRecords(map[string]any{"success": true, "result": map[string]any{
		"nodeDtos": []any{map[string]any{
			"nodeName": "审批\x1b+8613800001111", "nodeStautsDesc": "同意",
			"opinion": "李四" + strings.Repeat("示例", 120) + "末尾", "remark": "https://example.invalid/" + oaMarker,
			"operatorList": []any{map[string]any{"realname": "李四", "userId": oaMarker}},
		}},
	}})
}

func TestOAExecutable(test *testing.T) {
	if mode := os.Getenv("QMC_TEST_OA_FIXTURE"); mode != "" {
		cli.OpenOA = func(context.Context, *config.Config) (cli.OAReader, error) {
			log.Verbose("OA 桩授权")
			if mode == "auth" {
				return nil, errors.New("Bearer " + oaMarker)
			}
			return oaFixture(mode), nil
		}
		os.Args = append([]string{"qmc"}, os.Args[slices.Index(os.Args, "--")+1:]...)
		main()
		return
	}
	for _, scene := range []struct {
		mode string
		args []string
		want []string
	}{
		{"ok", []string{"count"}, []string{"7"}},
		{"ok", []string{"list", "--type", "mine", "--page=2", "--size", "10", "--title", "示例"}, []string{oaFormID, oaProcessID, oaFormCode, "张*", "138****1111", "末尾"}},
		{"ok", []string{"detail", "--form-inst-id", oaFormID, "--form-key", oaFormCode}, []string{oaFormID, "138****1111", "110101********123X", "末尾"}},
		{"ok", []string{"flow", "--process-instance-id", oaProcessID}, []string{"李*", "138****1111", "末尾"}},
		{"business", []string{"count"}, []string{"403"}},
		{"auth", []string{"count"}, []string{"失败"}},
	} {
		for _, asJSON := range []bool{false, true} {
			dir := test.TempDir()
			args := append([]string{"-test.run=^TestOAExecutable$", "--", "oa"}, scene.args...)
			if asJSON {
				args = append(args, "--json", "--verbose")
			}
			child := exec.Command(os.Args[0], args...)
			child.Env = []string{
				"HOME=" + dir, "USERPROFILE=" + dir, "XDG_CONFIG_HOME=" + dir, "QMC_ENV_FILE=" + filepath.Join(dir, ".env"),
				"QMC_LOG_DIR=" + dir, "QMC_TEST_OA_FIXTURE=" + scene.mode,
			}
			var stdout, stderr bytes.Buffer
			child.Stdout, child.Stderr = &stdout, &stderr
			runErr := child.Run()
			file, err := os.ReadFile(filepath.Join(dir, "sign.log"))
			if err != nil || strings.Count(string(file), "OA 桩授权") != 1 || strings.Contains(stderr.String(), "OA 桩授权") != asJSON {
				test.Fatalf("未正确分流日志或发生重复授权：%v", err)
			}
			output := stdout.String()
			if scene.mode == "ok" {
				if runErr != nil || asJSON && !json.Valid(stdout.Bytes()) || strings.Contains(output, "OA 桩授权") {
					test.Fatalf("命令 %s 输出异常：%v", scene.args[0], runErr)
				}
			} else {
				if output != "" || child.ProcessState.ExitCode() != 1 {
					test.Fatal("失败必须退出 1，stdout 必须为空")
				}
				output = stderr.String()
			}
			for _, expected := range scene.want {
				if !strings.Contains(output, expected) {
					test.Errorf("%s 没有正确传递或输出 %s", scene.args[0], expected)
				}
			}
			for _, forbidden := range []string{oaMarker, "张三", "李四", "13800001111", "19900101", "userId", "https://", "\x1b", `\u001b`, `\t`, `\n`} {
				if strings.Contains(stdout.String()+stderr.String()+string(file), forbidden) {
					test.Errorf("%s 的标准流或日志泄露敏感内容", scene.args[0])
				}
			}
		}
	}
}

func TestOAEnvironmentTokenRejectedBeforeRequest(test *testing.T) {
	emptyEnv(test)
	trap := &oaTrap{}
	original, verbose := http.DefaultTransport, log.VerboseEnabled
	test.Cleanup(func() { http.DefaultTransport, log.VerboseEnabled = original, verbose })
	http.DefaultTransport = trap
	test.Setenv("QMC_PHONE", "13000000000")
	test.Setenv("QMC_PASSWORD", "example")
	for _, claims := range []string{
		`{"userName":"13000000000","client_id":"kqdk_app","exp":4102444800}`,
		`{"userName":"13000000001","client_id":"oabg_app","exp":4102444800}`,
	} {
		test.Setenv("QMC_OA_TOKEN", "sample."+base64.RawURLEncoding.EncodeToString([]byte(claims))+"."+oaMarker)
		var code int
		output, diagnostic := captureBoth(test, func() { code = run([]string{"oa", "count", "--json", "--verbose"}) })
		if code != 1 || output != "" || !strings.Contains(diagnostic, "QMC_OA_TOKEN") || strings.Contains(diagnostic, oaMarker) || trap.calls != 0 {
			test.Error("错账号或考勤票据不应触发任何请求")
		}
	}
}
