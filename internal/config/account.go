package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// identityKeys 是跟着账号走的凭据：换账号时它们都要清掉，
// 否则会拿着上一个账号的 token 去查。
var identityKeys = []string{"QMC_PASSWORD", "QMC_ATTENDANCE_TOKEN", "QMC_OA_TOKEN", "QMC_ORG_ID", "QMC_ORG_NAME", "QMC_OWN_CONTACT_ID"}

// identityReset returns the fields that cannot follow a change in ownership.
func identityReset(file, changes map[string]string, remove []string) []string {
	changed := func(k string) bool {
		v, ok := changes[k]
		return (ok || slices.Contains(remove, k)) && strings.TrimSpace(v) != strings.TrimSpace(file[k])
	}
	if changed("QMC_PHONE") || strings.TrimSpace(file["QMC_PHONE"]) == "" && changed("QMC_ATTENDANCE_TOKEN") {
		return identityKeys
	}
	if changed("QMC_ORG_ID") {
		return identityKeys[1:]
	}
	return nil
}

func effectiveValues(file map[string]string) map[string]string {
	values := maps.Clone(file)
	env := map[string]string{}
	for _, item := range os.Environ() {
		if key, value, found := splitEnviron(item); found {
			env[key] = value
		}
	}
	for _, k := range identityReset(file, env, nil) {
		delete(values, k)
	}
	maps.Copy(values, env)
	return values
}

func sameIdentity(base, file map[string]string) bool {
	if base["QMC_PHONE"] != file["QMC_PHONE"] {
		return false
	}
	for _, k := range identityKeys {
		if base[k] != file[k] {
			return false
		}
	}
	return true
}

func mergeIdentity(base, file, changes, updates map[string]string, remove []string) error {
	if !sameIdentity(base, file) {
		for _, k := range append(slices.Clone(identityKeys), "QMC_PHONE") {
			if _, ok := changes[k]; ok || slices.Contains(remove, k) {
				return errors.New("配置账号或凭据已变化，请重新操作")
			}
		}
	}
	for _, k := range identityReset(file, changes, remove) {
		delete(file, k)
		if _, explicit := updates[k]; !explicit && k != "QMC_ATTENDANCE_TOKEN" && k != "QMC_ORG_ID" {
			delete(changes, k)
		}
	}
	return nil
}

func (c *Config) Refresh() error {
	if c.EnvFile == "" || c.base == nil {
		return nil
	}
	fresh, err := LoadFrom(c.EnvFile)
	if err != nil {
		return err
	}
	if !maps.Equal(c.base, fresh.base) {
		fresh.ProjectDir = c.ProjectDir
		fresh.LogDir = c.LogDir
		*c = *fresh
	}
	return nil
}

func (c *Config) ForLogin(phone, password string) Config {
	candidate := *c.Clone()
	phone = strings.TrimSpace(phone)
	switching := phone != strings.TrimSpace(c.Phone)
	if switching || c.base != nil && phone != strings.TrimSpace(c.base["QMC_PHONE"]) {

		candidate.OAToken = ""
		// base 始终保留登录开始时的完整快照，供持锁比较。
		keys := []string{"QMC_OA_TOKEN"}
		if switching {
			candidate.Token, candidate.OwnContactID, candidate.OrgID, candidate.OrgName = "", "", "", ""
			keys = identityKeys
		}
		// 候选是独立副本：身份字段连同落盘意图一起清掉，
		// 后续写盘时不会把旧账号的 id 带回新账号。
		for _, values := range []map[string]string{candidate.pending, candidate.fileValues, candidate.values} {
			for _, key := range keys {
				delete(values, key)
			}
		}
	}
	candidate.Phone, candidate.Password = phone, password
	return candidate
}

func (c *Config) HasAccount() bool {
	return strings.TrimSpace(c.Phone) != "" || strings.TrimSpace(c.Token) != ""
}

// AccountKey 返回当前账号的摘要（手机号优先，其次 token），用作本地库的隔离键。
// 只保留哈希，不把手机号或 token 写进任何本地文件。
func (c *Config) AccountKey() string {
	identity := "phone:" + strings.TrimSpace(c.Phone)
	if strings.TrimSpace(c.Phone) == "" {
		identity = "token:" + c.Token
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
}

func (c *Config) ContactPath() string {
	phone := strings.TrimSpace(c.Phone)
	if phone == "" && c.Token == "" {
		return c.EnvFile
	}
	identity := "phone:" + phone
	if phone == "" {
		identity = "token:" + c.Token
	}
	return filepath.Join(filepath.Dir(c.EnvFile), "accounts", fmt.Sprintf("%x", sha256.Sum256([]byte(identity))), filepath.Base(c.EnvFile))
}

func (c *Config) SaveLogin(token string, savePassword bool) error {
	if token == "" {
		return errors.New("登录未返回有效凭据")
	}
	updates := map[string]string{"QMC_ATTENDANCE_TOKEN": token}
	if c.Phone != "" {
		updates["QMC_PHONE"] = c.Phone
	}
	if savePassword {
		updates["QMC_PASSWORD"] = c.Password
	}
	if c.OrgID != "" {
		updates["QMC_ORG_ID"] = c.OrgID
		updates["QMC_ORG_NAME"] = c.OrgName
	}
	if c.OwnContactID != "" {
		updates["QMC_OWN_CONTACT_ID"] = c.OwnContactID
	}
	var remove []string
	if c.OAToken == "" {
		remove = append(remove, "QMC_OA_TOKEN")
	}
	if c.OwnContactID == "" {
		remove = append(remove, "QMC_OWN_CONTACT_ID")
	}
	if !savePassword && c.Password != c.base["QMC_PASSWORD"] {
		remove = append(remove, "QMC_PASSWORD")
	}
	password := c.Password
	if err := c.apply(updates, remove, true); err != nil {
		return err
	}
	if !savePassword {
		c.Password = password
	}
	return nil
}

// CheckCurrent 重新读取本轮使用的配置，发现变动则停止，绝不悄悄换号。
func (c *Config) CheckCurrent() error {
	if c.EnvFile == "" || c.base == nil {
		return nil
	}
	fresh, err := LoadFrom(c.EnvFile)
	if err != nil || !sameIdentity(c.base, fresh.base) || fresh.AccountKey() != c.AccountKey() || fresh.OrgID != c.OrgID ||
		fresh.Token != c.Token || fresh.MorningDeadline != c.MorningDeadline || fresh.MorningSlotEndHour != c.MorningSlotEndHour || fresh.PlaceName != c.PlaceName {
		return errors.New("账号、组织或考勤配置已变化，请重新查询")
	}
	return nil
}
