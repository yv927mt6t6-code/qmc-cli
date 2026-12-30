package auth

import (
	"context"
	"errors"
	"os"
	"testing"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

// accountSwitch 清空与自动写入一致性：换账号后旧 id 不再出现，
// 新账号识别成功才写新值。
func TestLoginSelfWriterAccountSwitchClearsThenWrites(t *testing.T) {
	original := selfRecognizer
	t.Cleanup(func() { selfRecognizer = original })

	cfg := writeSelfEnv(t, "QMC_PHONE=13800000000\nQMC_PASSWORD=example\nQMC_ORG_ID=org-1\nQMC_OWN_CONTACT_ID=old-id\n")
	candidate := cfg.ForLogin("13900000000", "example")
	if candidate.OwnContactID != "" || candidate.OrgID != "" || candidate.Token != "" {
		t.Fatalf("换账号该清空身份字段：%+v", candidate)
	}
	selfRecognizer = func(context.Context, *config.Config, string, *api.SealClient) (contacts.OrgSelfUser, error) {
		return contacts.OrgSelfUser{}, ErrSelfUnknown
	}
	if _, err := LoginSelfWriter(t.Context(), &candidate, "ticket", false); !errorIsSelfUnknown(err) {
		t.Fatalf("身份字段被清空时该识别失败，不能猜：%v", err)
	}
	if value, _ := candidate.FileValue("QMC_OWN_CONTACT_ID"); value != "" {
		t.Fatalf("换账号后不该带出旧值，实际 %q", value)
	}
	selfRecognizer = func(context.Context, *config.Config, string, *api.SealClient) (contacts.OrgSelfUser, error) {
		return contacts.OrgSelfUser{UserID: "7007", UserName: "张三"}, nil
	}
	if _, err := LoginSelfWriter(t.Context(), &candidate, "ticket", false); err != nil {
		t.Fatalf("新账号首次写入：%v", err)
	}
	if value, _ := candidate.FileValue("QMC_OWN_CONTACT_ID"); value != "7007" {
		t.Fatalf("新账号该写新值，实际 %q", value)
	}
	if _, err := os.Stat(candidate.EnvFile); err != nil {
		t.Fatalf("配置不该丢：%v", err)
	}
}

func errorIsSelfUnknown(err error) bool { return errors.Is(err, ErrSelfUnknown) }
