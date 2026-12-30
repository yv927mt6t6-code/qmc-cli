package contacts

import (
	"errors"
	"time"
)

// ErrNoDiff 表示本地还没有任何差异记录。
var ErrNoDiff = errors.New("还没有同步差异记录")

// ErrNoSync 表示当前账号、当前组织还没有成功完整同步。
var ErrNoSync = errors.New("还没有成功完整同步")

// SyncStatus 是当前账号的同步缓存状态。
type SyncStatus struct {
	// LastComplete 是最近一次成功完整同步的时间；零值表示未知。
	LastComplete time.Time `json:"-"`
	// CacheAgeSeconds 是缓存距现在的秒数；LastComplete 未知时为 0。
	CacheAgeSeconds int64 `json:"cacheAgeSeconds"`
	// LastCompleteText 是给脚本看的 ISO 时间；未知时是空串。
	LastCompleteText string `json:"lastCompleteText"`
	// Contacts / Departments / Members 是上一轮的计数。
	Contacts    int `json:"contacts"`
	Departments int `json:"departments"`
	Members     int `json:"members"`
	// CachedPhones 是当前账号缓存的手机号数量。
	CachedPhones int `json:"cachedPhones"`
	// LastPruned 是上一轮清理的移出人员号码数量。
	LastPruned int `json:"lastPruned"`
	// Unknown 表示时间未知（没有同步过或老库里没有元数据）。
	Unknown bool `json:"unknown"`
}

// boolToInt 把布尔转成 SQLite 的 0/1。
func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// IsKnown 报告最近一次完整同步时间是否已知。
func (status SyncStatus) IsKnown() bool {
	return !status.LastComplete.IsZero()
}
