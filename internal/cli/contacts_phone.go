package cli

import (
	"fmt"
	"time"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
	"qmc-attendance/internal/log"
)

// phoneResolver lazily logs in and calls user-detail for contacts whose phone
// number was not synced from the organization list. One login is reused for
// every lookup in the same run.
type phoneResolver struct {
	client       *api.SealClient
	orgID        string
	ownContactID string
	envFile      string
}

var newPhoneResolver = func(cfg *config.Config) (*phoneResolver, error) {
	ticket, _, err := loginForToken(cfg)
	if err != nil {
		return nil, err
	}
	client, err := api.NewSealClient(cfg.Phone, ticket, cfg.AppID, cfg.OrgID, loginTimeoutOf())
	if err != nil {
		return nil, err
	}
	return &phoneResolver{
		client:       client,
		orgID:        cfg.OrgID,
		ownContactID: cfg.OwnContactID,
		envFile:      cfg.EnvFile,
	}, nil
}

func (r *phoneResolver) resolve(contactID string) (string, error) {
	detail, err := contacts.FetchUserDetail(sealedPosterFor(r.client), contactID, r.orgID, r.ownContactID)
	if err != nil {
		log.Verbose(fmt.Sprintf("user-detail 调用失败: %v", err))
		return "", err
	}
	log.Verbose(fmt.Sprintf("user-detail 返回: phone=%q phoneNumber=%q loginId=%q hidePhone=%q", detail.Phone, detail.PhoneNumber, detail.LoginID, detail.HidePhone))
	return contacts.ResolvePhoneNumber(detail, contactID, r.envFile)
}

func (r *phoneResolver) close() {
}

// syncMissingPhones walks the local snapshot and resolves every contact whose
// phone number is still unknown. The shared contacts layer throttles each
// detail request so a bulk run stays gentle on the API.
func syncMissingPhones(cfg *config.Config) (int, int, error) {
	resolver, err := newPhoneResolver(cfg)
	if err != nil {
		return 0, 0, err
	}
	defer resolver.close()
	backfill, err := contacts.OpenPhoneBackfillSync(cfg, 2*time.Second, func(contactID string) (*contacts.UserDetail, error) {
		for attempt := 0; attempt < 3; attempt++ {
			if attempt > 0 {
				time.Sleep(5 * time.Second)
			}
			detail, err := contacts.FetchUserDetail(sealedPosterFor(resolver.client), contactID, resolver.orgID, resolver.ownContactID)
			if err == nil {
				return detail, nil
			}
			log.Verbose(fmt.Sprintf("user-detail 第 %d 次失败: %v", attempt+1, err))
		}
		return nil, fmt.Errorf("user-detail 重试 3 次后仍失败: contactId=%s", contactID)
	})
	if err != nil {
		return 0, 0, err
	}
	saved, failed, err := backfill()
	return saved, failed, err
}

func sealedPosterFor(client *api.SealClient) sealedPoster {
	return sealedPoster{client: client}
}

type sealedPoster struct {
	client *api.SealClient
}

func (p sealedPoster) PostSeal(path string, plain string) ([]byte, error) {
	return p.client.PostSeal(path, plain)
}

func loginTimeoutOf() time.Duration {
	return 20 * time.Second
}
