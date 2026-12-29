package flow

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/geo"
	"qmc-attendance/internal/localguard"
	"strings"
)

var ErrConcurrentCheckin = errors.New("同一账号正在签到，本次未提交，请先查看签到状态")

func BeginCheckin(cfg *config.Config, dryRun bool) (func(), error) {
	if dryRun {
		return func() {}, nil
	}
	account := "phone:" + strings.TrimSpace(cfg.Phone)
	if strings.TrimSpace(cfg.Phone) == "" {
		account = "token:" + cfg.Token
	}
	return lockCheckin("request", account, cfg.AppID)
}

func attendanceIdentity(cfg *config.Config, state map[string]any) [3]string {
	info := api.UserInfoOf(state)
	account := geo.StringValue(info["userId"])
	if account == "" {
		account = geo.StringValue(info["phone"])
	}
	if account == "" {
		account = strings.TrimSpace(cfg.Phone)
	}
	if account == "" {
		account = cfg.Token
	}
	return [3]string{account, geo.StringValue(info["companyId"]), geo.StringValue(info["groupId"])}
}

func lockAttendance(cfg *config.Config, state map[string]any) (func(), error) {
	id := attendanceIdentity(cfg, state)
	return lockCheckin("attendance", id[0], id[1], id[2])
}

func lockCheckin(parts ...string) (func(), error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, errors.New("无法确定当前用户，未提交签到")
	}
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("qmc-%x", sha256.Sum256([]byte(home))))
	name := fmt.Sprintf("%x.lock", sha256.Sum256([]byte(strings.Join(parts, "\x00"))))
	file, err := localguard.Acquire(filepath.Join(dir, name), 0)
	if errors.Is(err, localguard.ErrBusy) {
		return nil, ErrConcurrentCheckin
	}
	if err != nil {
		return nil, errors.New("无法获取本机签到锁，未提交签到")
	}
	return func() { file.Close() }, nil
}
