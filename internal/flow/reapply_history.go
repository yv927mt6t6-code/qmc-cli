package flow

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/config"
)

type MonthlyHistory struct {
	path string
}

type LocalApplication string

const (
	localMissing     LocalApplication = "本机无记录"
	localPending     LocalApplication = "提交中"
	localUnknown     LocalApplication = "结果待核实"
	localSubmitted   LocalApplication = "本机已提交"
	localRejected    LocalApplication = "明确失败"
	localUnavailable LocalApplication = "本机记录未核实"
)

func NewMonthlyHistory(cfg *config.Config) MonthlyHistory {
	org := strings.TrimSpace(cfg.OrgID)
	if strings.TrimSpace(cfg.Phone) == "" || org == "" || cfg.EnvFile == "" {
		return MonthlyHistory{}
	}
	filename := fmt.Sprintf("reapply-%x.sqlite", sha256.Sum256([]byte(org)))
	path, err := filepath.Abs(filepath.Join(filepath.Dir(cfg.ContactPath()), filename))
	if err != nil {
		return MonthlyHistory{}
	}
	return MonthlyHistory{path: path}
}

func historyKey(slot api.MissingSlot) string {
	if strings.TrimSpace(slot.NodeID) == "" ||
		(slot.Target.Shift != api.ReapplyOnDuty && slot.Target.Shift != api.ReapplyOffDuty) {
		return ""
	}
	key := fmt.Sprintf("%s:%d:%s", slot.Target.Date, slot.Target.Shift, slot.NodeID)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
}

func (history MonthlyHistory) open(mode string) (*sql.DB, error) {
	if history.path == "" {
		return nil, errors.New("账号或组织未核实")
	}
	if mode == "rwc" {
		mode = "rw"
		if err := os.MkdirAll(filepath.Dir(history.path), 0o700); err != nil {
			return nil, err
		}
		file, err := os.OpenFile(history.path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err == nil {
			if err := file.Close(); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := os.Lstat(history.path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("本机记录文件异常")
	}
	if mode == "rw" {
		if err := os.Chmod(history.path, 0o600); err != nil {
			return nil, err
		}
	}
	path := filepath.ToSlash(history.path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	location := url.URL{Scheme: "file", Path: path, RawQuery: "mode=" + mode + "&_pragma=busy_timeout(3000)"}
	return sql.Open("sqlite", location.String())
}

func (history MonthlyHistory) lookup(key string) LocalApplication {
	if key == "" {
		return localUnavailable
	}
	db, err := history.open("ro")
	if errors.Is(err, os.ErrNotExist) {
		return localMissing
	}
	if err != nil {
		return localUnavailable
	}
	defer db.Close()
	var state LocalApplication
	err = db.QueryRow("SELECT state FROM applications WHERE slot = ?", key).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return localMissing
	}
	if err == nil {
		switch state {
		case localPending, localSubmitted, localUnknown, localRejected:
			return state
		}
	}
	return localUnavailable
}

func (history MonthlyHistory) reserve(key string) (bool, error) {
	if key == "" {
		return false, errors.New("补卡节点未核实")
	}
	db, err := history.open("rwc")
	if err != nil {
		return false, err
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE IF NOT EXISTS applications (slot TEXT PRIMARY KEY NOT NULL, state TEXT NOT NULL)"); err != nil {
		return false, err
	}
	result, err := db.Exec("INSERT INTO applications (slot, state) VALUES (?, ?) ON CONFLICT(slot) DO NOTHING", key, localPending)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (history MonthlyHistory) finish(key string, state LocalApplication) error {
	db, err := history.open("rw")
	if err != nil {
		return err
	}
	defer db.Close()
	result, err := db.Exec("UPDATE applications SET state = ? WHERE slot = ? AND state = ?", state, key, localPending)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return errors.New("未找到本机申请占位记录")
	}
	return nil
}

// ReserveForTest 暴露给其他包的测试，避免在测试里重复防重逻辑。
func (history MonthlyHistory) ReserveForTest(key string) (bool, error) {
	return history.reserve(key)
}

// HistoryKeyForTest 暴露给其他包的测试，用假节点构造同样的本机记录键。
func HistoryKeyForTest(slot api.MissingSlot) string {
	return historyKey(slot)
}

// LocalSubmittedForTest 是测试可用的“本机已提交”业务结果。
const LocalSubmittedForTest = localSubmitted

// FinishForTest 暴露给其他包的测试，准备真实落库后的终态。
func (history MonthlyHistory) FinishForTest(key string, state LocalApplication) error {
	return history.finish(key, state)
}

// HistoryPathForTest 返回本机历史文件路径，供跨包测试确认隔离。
func (history MonthlyHistory) HistoryPathForTest() string {
	return history.path
}
