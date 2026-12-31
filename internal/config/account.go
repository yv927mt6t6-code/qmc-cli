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

func effectiveValues(file map[string]string) map[string]string {
	values := maps.Clone(file)
	if phone, set := os.LookupEnv("QMC_PHONE"); set && strings.TrimSpace(phone) != strings.TrimSpace(file["QMC_PHONE"]) {
		for _, key := range identityKeys {
			delete(values, key)
		}
	}
	for _, item := range os.Environ() {
		if key, value, found := splitEnviron(item); found {
			values[key] = value
		}
	}
	return values
}

func mergeIdentity(base, file, changes, updates map[string]string, remove []string) error {
	phone, switching := changes["QMC_PHONE"]
	switching = switching || slices.Contains(remove, "QMC_PHONE")
	for _, key := range identityKeys {
		_, changed := changes[key]
		if (changed || slices.Contains(remove, key)) && !switching && base["QMC_PHONE"] != file["QMC_PHONE"] {
			return errors.New("配置账号已变化，请重新操作")
		}
	}
	if switching && strings.TrimSpace(phone) != strings.TrimSpace(file["QMC_PHONE"]) {
		if _, explicit := updates["QMC_OA_TOKEN"]; !explicit {
			delete(changes, "QMC_OA_TOKEN")
		}
		for _, key := range identityKeys {
			delete(file, key)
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
	candidate := *c
	phone = strings.TrimSpace(phone)
	switching := phone != strings.TrimSpace(c.Phone)
	if switching || c.base != nil && phone != strings.TrimSpace(c.base["QMC_PHONE"]) {
		candidate = *c.Clone()
		candidate.OAToken = ""
		delete(candidate.base, "QMC_OA_TOKEN")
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
	password := c.Password
	if err := c.apply(updates, nil, true); err != nil {
		return err
	}
	if !savePassword {
		c.Password = password
	}
	return nil
}
