package auth

import (
	"fmt"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

// fetchOrg 是个变量，测试里可以换成假的，省得真去撞密信接口。
var fetchOrg = FetchOrg

// FetchOrg 用量子密信的「我所属的组织」接口取当前账号的主组织信息。
//
// 这套接口走国密信封，认 CAS 票据不认考勤 token，
// 所以要有一张当次的票据（票据不落盘，现取现用）。
// 返回的是主组织（mainOrg）的 id —— 也就是 App 里「当前组织」那个值。
func FetchOrg(cfg *config.Config, ticket string) (api.OrgInfo, error) {
	if ticket == "" {
		return api.OrgInfo{}, newNotLoggedInError("没有可用的 CAS 票据（需要先登录一次）")
	}
	client, err := api.NewSealClient(cfg.Phone, ticket, cfg.AppID, cfg.OrgID, loginTimeout)
	if err != nil {
		return api.OrgInfo{}, err
	}
	list, err := client.FetchOrgInfo(map[string]any{"businessId": cfg.AppID, "phone": cfg.Phone})
	if err != nil {
		return api.OrgInfo{}, fmt.Errorf("取组织信息失败: %w", err)
	}
	org, ok := api.MainOrg(list)
	if !ok || org.OrgID == "" {
		return api.OrgInfo{}, fmt.Errorf("组织列表里没有主组织")
	}
	return org, nil
}

// RefreshOrgInfo 取当前账号的组织信息，并写进 .env 的 QMC_ORG_ID 与 QMC_ORG_NAME。
// 登录时顺手做一次：之后要用组织 id 就从 .env 读，不用再连一次密信接口。
// 取不到或写盘失败都返回错误，但不影响已经换到的考勤 token。
func RefreshOrgInfo(cfg *config.Config, ticket string) (api.OrgInfo, error) {
	org, err := fetchOrg(cfg, ticket)
	if err != nil {
		return api.OrgInfo{}, err
	}
	values := map[string]string{"QMC_ORG_ID": org.OrgID}
	if org.OrgName != "" {
		values["QMC_ORG_NAME"] = org.OrgName
	}
	if err := config.UpdateFile(cfg, values); err != nil {
		return org, fmt.Errorf("保存组织信息失败: %w", err)
	}
	// UpdateFile 只更新 .env 里的值，结构体字段要自己同步一份。
	cfg.OrgID = org.OrgID
	cfg.OrgName = org.OrgName
	return org, nil
}
