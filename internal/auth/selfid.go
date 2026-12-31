package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
)

// ErrSelfUnknown 表示无法唯一认出本人联系人 id：
// 没有登录手机号、通讯录里找不到带该号码的人，或命中了多个候选。
// 这种情况下保持沉默，绝不猜一个 id 写进配置。
var ErrSelfUnknown = errors.New("无法唯一认出本人联系人 id，保持 QMC_OWN_CONTACT_ID 不变")

// SelfRecognition 是登录链认出本人后的结果；没认出时 ID 为空。
type SelfRecognition struct {
	// ID 是认出的本人联系人 id（org-users data[].userId）。
	ID string
	// Name 是该候选在通讯录里的名字，只用于提示，不写配置。
	Name string
}

// LoginSelfWriter 登录期间只修改候选对象，最终由 SaveLogin 一次提交：票据现取现用，不重拉通讯录。
// overwrite 只影响「已有不同值」这一种情况。
func LoginSelfWriter(ctx context.Context, cfg *config.Config, ticket string, overwrite bool) (SelfRecognition, error) {
	self, err := ResolveSelf(ctx, cfg, ticket)
	if err == nil && (strings.TrimSpace(cfg.OwnContactID) == "" || overwrite) {
		cfg.OwnContactID = strings.TrimSpace(self.ID)
	}
	return self, err
}

// ResolveSelf 在登录成功后认本人：用刚换到的票据再拉一次 org-users，
// 按登录手机号精确匹配。票据现取现用，这里的请求与通讯录同步走同一链路。
func ResolveSelf(ctx context.Context, cfg *config.Config, ticket string) (SelfRecognition, error) {
	if ticket == "" {
		return SelfRecognition{}, ErrSelfUnknown
	}
	client, err := api.NewSealClient(cfg.Phone, ticket, cfg.AppID, cfg.OrgID, loginTimeout)
	if err != nil {
		return SelfRecognition{}, err
	}
	self, err := selfRecognizer(ctx, cfg, ticket, client)
	if err != nil {
		return SelfRecognition{}, err
	}
	return SelfRecognition{ID: self.UserID, Name: self.UserName}, nil
}

// ApplySelfRecognition 把认出的本人 id 写回 .env 的 QMC_OWN_CONTACT_ID。
// 规则：已配置相同值不写；不同值先提示、不覆盖（除非 overwrite=true）；
// 认不出唯一本人时不写不猜。写入走 config 的统一落盘路径：
// .env 锁 + 账号一致性检查 + 权限保持 600，写失败不吞错。
func ApplySelfRecognition(ctx context.Context, cfg *config.Config, ticket string, overwrite bool) (SelfRecognition, error) {
	recognition, err := ResolveSelf(ctx, cfg, ticket)
	if err != nil {
		return SelfRecognition{}, err
	}
	current := strings.TrimSpace(cfg.OwnContactID)
	switch {
	case current == "":
		if err := config.UpdateFile(cfg, map[string]string{"QMC_OWN_CONTACT_ID": recognition.ID}); err != nil {
			return recognition, fmt.Errorf("保存本人联系人 id 失败: %w", err)
		}
		log.Info(fmt.Sprintf("已自动写入本人联系人 id（%s）到 QMC_OWN_CONTACT_ID", displaySelfID(recognition.ID)))
	case current == recognition.ID:
		log.Verbose("QMC_OWN_CONTACT_ID 与本次识别结果一致，不重复写入")
	case overwrite:
		if err := config.UpdateFile(cfg, map[string]string{"QMC_OWN_CONTACT_ID": recognition.ID}); err != nil {
			return recognition, fmt.Errorf("覆盖本人联系人 id 失败: %w", err)
		}
		log.Info(fmt.Sprintf("QMC_OWN_CONTACT_ID 已按显式覆盖要求更新（原值 %s）", displaySelfID(current)))
	default:
		log.Info(fmt.Sprintf("QMC_OWN_CONTACT_ID 已配置为 %s，与本次识别结果不同，未改动；确认无误可重新登录并显式覆盖", displaySelfID(current)))
	}
	return recognition, nil
}

// displaySelfID 是日志里的本人 id 打码形式：19 位纯数字只留首尾，
// 其余按位数打星，既可对账又不完整外泄。
func displaySelfID(id string) string {
	trimmed := strings.TrimSpace(id)
	digits := []rune(trimmed)
	if len(digits) <= 8 {
		return strings.Repeat("*", len(digits))
	}
	return string(digits[:4]) + strings.Repeat("*", len(digits)-8) + string(digits[len(digits)-4:])
}
