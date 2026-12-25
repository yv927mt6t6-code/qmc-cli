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
	}, nil
}

func (r *phoneResolver) resolve(contactID string) (string, error) {
	detail, err := contacts.FetchUserDetail(sealedPosterFor(r.client), contactID, r.orgID, r.ownContactID)
	if err != nil {
		log.Verbose(fmt.Sprintf("user-detail 调用失败: %v", err))
		return "", err
	}
	log.Verbose(fmt.Sprintf("user-detail 返回: phone=%q phoneNumber=%q loginId=%q hidePhone=%q", detail.Phone, detail.PhoneNumber, detail.LoginID, detail.HidePhone))
	if detail.Phone != "" {
		return detail.Phone, nil
	}
	if detail.PhoneNumber != "" {
		return detail.PhoneNumber, nil
	}
	return "", nil
}

func (r *phoneResolver) close() {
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
