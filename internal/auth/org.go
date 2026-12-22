package auth

import (
	"fmt"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

// fetchOrgID 是个变量，测试里可以换成假的，省得真去撞密信接口。
var fetchOrgID = FetchOrgID

// FetchOrgID 用量子密信的「我所属的组织」接口取当前账号的组织 id。
//
// 这套接口走国密信封，认 CAS 票据不认考勤 token，
// 所以要有一张当次的票据（票据不落盘，现取现用）。
// 返回的是主组织（mainOrg）的 id —— 也就是 App 里「当前组织」那个值。
func FetchOrgID(cfg *config.Config, ticket string) (string, error) {
	if ticket == "" {
		return "", newNotLoggedInError("没有可用的 CAS 票据（需要先登录一次）")
	}
	client, err := api.NewSealClient(cfg.Phone, ticket, cfg.AppID, cfg.OrgID, loginTimeout)
	if err != nil {
		return "", err
	}
	list, err := client.FetchOrgInfo(map[string]any{"businessId": cfg.AppID, "phone": cfg.Phone})
	if err != nil {
		return "", fmt.Errorf("取组织信息失败: %w", err)
	}
	orgID := api.MainOrgID(list)
	if orgID == "" {
		return "", fmt.Errorf("组织列表里没有主组织")
	}
	return orgID, nil
}

// RefreshOrgID 取当前账号的组织 id，并写进 .env 的 QMC_ORG_ID。
// 登录时顺手做一次：之后要用组织 id 就从 .env 读，不用再连一次密信接口。
// 取不到或写盘失败都返回错误，但不影响已经换到的考勤 token。
func RefreshOrgID(cfg *config.Config, ticket string) (string, error) {
	orgID, err := fetchOrgID(cfg, ticket)
	if err != nil {
		return "", err
	}
	if err := config.SaveValue(cfg, "QMC_ORG_ID", orgID); err != nil {
		return orgID, fmt.Errorf("保存组织 id 失败: %w", err)
	}
	// SaveValue 只更新 .env 里的值，结构体字段要自己同步一份。
	cfg.OrgID = orgID
	return orgID, nil
}
