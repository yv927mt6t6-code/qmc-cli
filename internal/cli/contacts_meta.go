package cli

import (
	"errors"
	"fmt"
	"time"

	"qmc-attendance/internal/config"
	"qmc-attendance/internal/contacts"
)

// contactsIdentity 从配置认当前账号与组织：账号只存摘要，组织存 id。
// 缺任何一边都不做写操作，只能查到「未知」。
func contactsIdentity(cfg *config.Config) contacts.Identity {
	return contacts.Identity{Account: cfg.AccountKey(), OrgID: cfg.OrgID}
}

// RunContactsStatus 查当前账号的同步缓存状态。
func RunContactsStatus(cfg *config.Config, options Options) int {
	info, err := contacts.InspectCache(cfg, time.Now())
	status := info.SyncStatus
	if err != nil {
		if errors.Is(err, contacts.ErrUnknownIdentity) {
			reportContactsProblem(options, "通讯录身份不明（缺账号或组织），先登录一次")
			return 1
		}
		reportContactsProblem(options, fmt.Sprintf("读取同步状态失败：%v", err))
		return 1
	}
	lastComplete, ageText := statusLine(status)
	if options.JSONOut {
		printJSON(map[string]any{
			"mode":             "status",
			"known":            status.IsKnown(),
			"lastComplete":     lastComplete,
			"cacheAgeSeconds":  status.CacheAgeSeconds,
			"contacts":         status.Contacts,
			"departments":      status.Departments,
			"members":          status.Members,
			"cachedPhones":     status.CachedPhones,
			"lastPrunedPhones": status.LastPruned,
		})
		return 0
	}
	fmt.Printf("最近一次成功完整同步：%s\n", lastComplete)
	fmt.Printf("缓存年龄：%s\n", ageText)
	fmt.Printf("缓存数量：联系人 %d 人、部门 %d 个、号码 %d 个（上次清理移出号码 %d 个）。\n",
		status.Contacts, status.Departments, status.CachedPhones, status.LastPruned)
	return 0
}

// RunContactsDiff 查最近一次完整同步与上一轮的差异。
func RunContactsDiff(cfg *config.Config, options Options) int {
	diff, err := contacts.LoadLatestDiff(cfg)
	if err != nil {
		if errors.Is(err, contacts.ErrUnknownIdentity) {
			reportContactsProblem(options, "通讯录身份不明（缺账号或组织），先登录一次")
			return 1
		}
		if errors.Is(err, contacts.ErrNoDiff) {
			reportContactsProblem(options, "还没有同步差异记录，先成功同步一次")
			return 1
		}
		reportContactsProblem(options, fmt.Sprintf("读取同步差异失败：%v", err))
		return 1
	}
	if options.JSONOut {
		printJSON(map[string]any{
			"mode":       "diff",
			"baseline":   diff.Baseline,
			"fromRunId":  diff.FromRunID,
			"toRunId":    diff.ToRunID,
			"finishedAt": diff.FinishedAt,
			"items":      diff.Items,
		})
		return 0
	}
	fmt.Println(diff.Text())
	return 0
}

// RunContactsCache 查看或清理当前账号缓存。默认预览：列影响范围但不删。
// 只有显式 --confirm-clear 才真删；其他账号、登录配置、考勤与调度一律不碰。
func RunContactsCache(cfg *config.Config, options Options) int {
	path := contacts.DataPath(cfg.ContactPath())
	if !options.ContactsConfirmClear {
		info, err := contacts.InspectCache(cfg, time.Now())
		if err != nil {
			reportContactsProblem(options, fmt.Sprintf("读取通讯录缓存失败：%v", err))
			return 1
		}
		lastComplete, ageText := statusLine(info.SyncStatus)
		if options.JSONOut {
			printJSON(map[string]any{
				"mode": "cache_preview", "dataPath": path,
				"contacts": info.Contacts, "departments": info.Departments, "members": info.Members,
				"cachedPhones": info.CachedPhones, "lastComplete": lastComplete, "cacheAgeSeconds": info.CacheAgeSeconds,
				"known": info.IsKnown(), "lastPrunedPhones": info.LastPruned,
				"willDelete": info.CanClear, "otherOrgs": info.OtherOrgCount, "identityAccount": cfg.AccountKey(), "identityOrg": cfg.OrgID,
				"runs": info.Runs, "snapshots": info.Snapshots, "diffs": info.Diffs, "diffBaseline": info.Baseline,
				"diffItems": []any{}, "diffItemCount": info.DiffItems,
			})
			return 0
		}
		fmt.Printf("预览：当前账号、当前组织的通讯录缓存，其他组织保留（共 %d 个组织）。\n数据文件：%s\n", info.OtherOrgCount, path)
		fmt.Printf("最近一次成功完整同步：%s（缓存年龄 %s）\n", lastComplete, ageText)
		fmt.Printf("影响范围：联系人 %d 人、部门 %d 个、人-部门关系 %d 条、号码 %d 个。\n", info.Contacts, info.Departments, info.Members, info.CachedPhones)
		fmt.Printf("同步 %d 轮、快照 %d 份、差异 %d 份（%d 条明细）。\n", info.Runs, info.Snapshots, info.Diffs, info.DiffItems)
		if info.CanClear {
			fmt.Println("确认执行：加 --confirm-clear 重新运行。")
		} else {
			fmt.Println("没有可确认归属的缓存，无法清理。")
		}
		return 0
	}
	if err := contacts.ClearCache(cfg); err != nil {
		reportContactsProblem(options, fmt.Sprintf("删除缓存失败：%v", err))
		return 1
	}
	if options.JSONOut {
		printJSON(map[string]any{
			"mode":     "cache_cleared",
			"dataPath": path,
			"deleted":  true,
			"identity": map[string]any{
				"account": contactsIdentity(cfg).Account,
				"org":     cfg.OrgID,
			},
		})
		return 0
	}
	fmt.Printf("已删除当前账号缓存：%s\n", path)
	fmt.Println("其他账号、登录配置、考勤与调度未受影响。")
	return 0
}

// statusLine 把同步状态翻译成展示文本；未知就明说「未知」。
func statusLine(status contacts.SyncStatus) (string, string) {
	if !status.IsKnown() {
		return "未知", "未知"
	}
	return status.LastComplete.Local().Format("2006-01-02 15:04:05"),
		(time.Duration(status.CacheAgeSeconds) * time.Second).String()
}
