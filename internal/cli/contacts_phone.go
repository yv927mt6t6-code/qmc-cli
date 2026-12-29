package cli

import (
	"fmt"
	"time"

	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"qmc-attendance/internal/log"
)

var newPhoneResolver contacts.DetailFactory = auth.NewContactDetails

func (view contactsView) fillPhones(people []contacts.Person) bool {
	if view.options.ShowPhone {
		if err := contacts.FillMissingPhones(view.cfg, people, newPhoneResolver); err != nil {
			reportContactsProblem(view.options, "准备手机号查询失败，请检查登录凭据")
			return false
		}
	}
	return true
}

// syncMissingPhones walks the local snapshot and resolves every contact whose
// phone number is still unknown. The shared contacts layer throttles each
// detail request so a bulk run stays gentle on the API.
func syncMissingPhones(cfg *config.Config) (int, int, error) {
	snapshot := cfg.Clone()
	backfill, err := contacts.PreparePhoneBackfill(snapshot, 2*time.Second, func() (contacts.FetchUserDetailFunc, error) {
		resolver, err := newPhoneResolver(snapshot)
		if err != nil {
			return nil, err
		}
		return func(contactID string) (*contacts.UserDetail, error) {
			return fetchDetailWithRetry(resolver, contactID)
		}, nil
	})
	if err != nil {
		return 0, 0, err
	}
	return backfill()
}

func fetchDetailWithRetry(fetch contacts.FetchUserDetailFunc, contactID string) (*contacts.UserDetail, error) {
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(5 * time.Second)
		}
		detail, err := fetch(contactID)
		if err == nil {
			return detail, nil
		}
		log.Verbose(fmt.Sprintf("user-detail 第 %d 次失败", attempt+1))
	}
	return nil, fmt.Errorf("user-detail 重试 3 次后仍失败")
}
