package auth

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

func writeSelfEnv(t *testing.T, content string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写测试 .env：%v", err)
	}
	cfg, err := config.LoadFrom(path)
	if err != nil {
		t.Fatalf("读测试 .env：%v", err)
	}
	return cfg
}

func TestApplySelfRecognitionWritesOnceAndNeverGuesses(t *testing.T) {
	original := selfRecognizer
	t.Cleanup(func() { selfRecognizer = original })

	cfg := writeSelfEnv(t, "QMC_PHONE=13800000000\nQMC_PASSWORD=example\n")
	selfRecognizer = func(context.Context, *config.Config, string, *api.SealClient) (contacts.OrgSelfUser, error) {
		return contacts.OrgSelfUser{UserID: "1001", UserName: "张三"}, nil
	}
	recognition, err := ApplySelfRecognition(t.Context(), cfg, "ticket", false)
	if err != nil || recognition.ID != "1001" {
		t.Fatalf("首次识别：%+v %v", recognition, err)
	}
	if value, _ := cfg.FileValue("QMC_OWN_CONTACT_ID"); value != "1001" {
		t.Fatalf("首次应写入 1001，实际 %q", value)
	}
	info, statErr := os.Stat(cfg.EnvFile)
	if statErr != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf(".env 权限应为 600，实际 %v", statErr)
	}
	// 相同值不重复写。
	selfRecognizer = func(context.Context, *config.Config, string, *api.SealClient) (contacts.OrgSelfUser, error) {
		return contacts.OrgSelfUser{UserID: "1001"}, nil
	}
	before, _ := os.ReadFile(cfg.EnvFile)
	if _, err := ApplySelfRecognition(t.Context(), cfg, "ticket", false); err != nil {
		t.Fatalf("相同值不该报错：%v", err)
	}
	after, _ := os.ReadFile(cfg.EnvFile)
	if string(before) != string(after) {
		t.Fatalf("相同值不该重写文件")
	}
	// 不同值默认不覆盖，输出里有明确提示。
	selfRecognizer = func(context.Context, *config.Config, string, *api.SealClient) (contacts.OrgSelfUser, error) {
		return contacts.OrgSelfUser{UserID: "2002"}, nil
	}
	if _, err := ApplySelfRecognition(t.Context(), cfg, "ticket", false); err != nil {
		t.Fatalf("不同值默认保持原值，不该报错：%v", err)
	}
	if value, _ := cfg.FileValue("QMC_OWN_CONTACT_ID"); value != "1001" {
		t.Fatalf("不同值不该覆盖，实际 %q", value)
	}
	// 显式覆盖才换值。
	if _, err := ApplySelfRecognition(t.Context(), cfg, "ticket", true); err != nil {
		t.Fatalf("显式覆盖：%v", err)
	}
	if value, _ := cfg.FileValue("QMC_OWN_CONTACT_ID"); value != "2002" {
		t.Fatalf("显式覆盖后应为 2002，实际 %q", value)
	}
}

func TestApplySelfRecognitionNeverWritesWhenAmbiguous(t *testing.T) {
	original := selfRecognizer
	t.Cleanup(func() { selfRecognizer = original })
	selfRecognizer = func(context.Context, *config.Config, string, *api.SealClient) (contacts.OrgSelfUser, error) {
		return contacts.OrgSelfUser{}, ErrSelfUnknown
	}
	cfg := writeSelfEnv(t, "QMC_PHONE=13800000000\nQMC_OWN_CONTACT_ID=kept\n")
	before, _ := os.ReadFile(cfg.EnvFile)
	recognition, err := ApplySelfRecognition(t.Context(), cfg, "ticket", false)
	if !errors.Is(err, ErrSelfUnknown) || recognition.ID != "" {
		t.Fatalf("无法唯一识别时该返回 ErrSelfUnknown：%+v %v", recognition, err)
	}
	after, _ := os.ReadFile(cfg.EnvFile)
	if string(before) != string(after) {
		t.Fatalf("识别失败不该改文件")
	}
	if value, _ := cfg.FileValue("QMC_OWN_CONTACT_ID"); value != "kept" {
		t.Fatalf("旧的手工配置必须保留")
	}
}

func TestRecognizeSelfRequiresPhone(t *testing.T) {
	cfg := writeSelfEnv(t, "QMC_ATTENDANCE_TOKEN=example-token\n")
	if _, err := recognizeSelf(t.Context(), cfg, nil); !errors.Is(err, ErrSelfUnknown) {
		t.Fatalf("纯 token 场景不该认人：%v", err)
	}
}

func TestFindSelfByPhoneCases(t *testing.T) {
	people := []contacts.Contact{
		{ContactID: "1001", PhoneNumber: "13800000000", UserName: "张三"},
		{ContactID: "1002", PhoneNumber: "13800000001", UserName: "李四"},
	}
	self, ok := contacts.FindSelfByPhone(people, " 13800000000 ")
	if !ok || self.UserID != "1001" {
		t.Fatalf("应按号码唯一命中本人：%+v %v", self, ok)
	}
	if _, ok := contacts.FindSelfByPhone(people, "13800009999"); ok {
		t.Fatalf("找不到本人时不能猜")
	}
	people = append(people, contacts.Contact{ContactID: "1003", PhoneNumber: "13800000000", UserName: "王五"})
	if _, ok := contacts.FindSelfByPhone(people, "13800000000"); ok {
		t.Fatalf("多个候选不能猜")
	}
	if _, ok := contacts.FindSelfByPhone(people, ""); ok {
		t.Fatalf("空号码不能猜")
	}
}
