package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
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
	store, err := contacts.OpenStore(cfg.ContactPath())
	if err != nil {
		reportContactsProblem(options, fmt.Sprintf("打开联系人数据失败：%v", err))
		return 1
	}
	defer store.Close()
	status, err := store.ReadSyncStatus(contactsIdentity(cfg).Account, cfg.OrgID)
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
	store, err := contacts.OpenStore(cfg.ContactPath())
	if err != nil {
		reportContactsProblem(options, fmt.Sprintf("打开联系人数据失败：%v", err))
		return 1
	}
	defer store.Close()
	diff, err := store.ReadLatestDiff(contactsIdentity(cfg).Account, cfg.OrgID)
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
	store, err := contacts.OpenStore(cfg.ContactPath())
	if err != nil {
		reportContactsProblem(options, fmt.Sprintf("打开联系人数据失败：%v", err))
		return 1
	}
	defer store.Close()
	status, statusErr := store.ReadSyncStatus(contactsIdentity(cfg).Account, cfg.OrgID)
	var counts contactsCounts
	if statusErr == nil {
		counts = contactsCounts{Contacts: status.Contacts, Departments: status.Departments, Members: status.Members}
	} else {
		counts = contactsCounts{}
	}
	diff, diffErr := store.ReadLatestDiff(contactsIdentity(cfg).Account, cfg.OrgID)
	contactCount, departmentCount, memberCount, countErr := store.Count()
	if countErr == nil {
		counts = contactsCounts{Contacts: contactCount, Departments: departmentCount, Members: memberCount}
	}
	phoneCount, phoneErr := cachedPhoneCount(cfg)
	if phoneErr != nil {
		reportContactsProblem(options, fmt.Sprintf("读取号码缓存失败：%v", phoneErr))
		return 1
	}
	lastComplete, ageText := statusLine(status)
	if !options.ContactsConfirmClear {
		if options.JSONOut {
			printJSON(map[string]any{
				"mode":            "cache_preview",
				"dataPath":        path,
				"contacts":        counts.Contacts,
				"departments":     counts.Departments,
				"members":         counts.Members,
				"cachedPhones":    phoneCount,
				"lastComplete":    lastComplete,
				"cacheAgeSeconds": status.CacheAgeSeconds,
				"willDelete":      true,
				"identityAccount": contactsIdentity(cfg).Account,
				"identityOrg":     cfg.OrgID,
				"diffBaseline":    diffErr == nil && diff.Baseline,
				"diffItems":       diff.Items,
			})
			return 0
		}
		fmt.Printf("预览：将删除当前账号的通讯录缓存（不碰其他账号、登录配置、考勤或调度）。\n")
		fmt.Printf("数据文件：%s\n", path)
		fmt.Printf("身份：账号摘要 %s、组织 %s\n", contactsIdentity(cfg).Account, cfg.OrgID)
		fmt.Printf("最近一次成功完整同步：%s（缓存年龄 %s）\n", lastComplete, ageText)
		fmt.Printf("影响范围：联系人 %d 人、部门 %d 个、人-部门关系 %d 条、号码 %d 个。\n",
			counts.Contacts, counts.Departments, counts.Members, phoneCount)
		if diffErr == nil {
			if diff.Baseline {
				fmt.Println("差异记录：首次同步已建基线，本轮删除后下次同步重新建基线。")
			} else {
				fmt.Printf("差异记录：将同时删除最近一次差异（%d 条明细）。\n", len(diff.Items))
			}
		} else {
			fmt.Println("差异记录：当前账号还没有差异记录。")
		}
		fmt.Println("确认执行：加 --confirm-clear 重新运行。")
		return 0
	}

	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			reportContactsProblem(options, "当前账号没有可清理的缓存文件。")
			return 1
		}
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

// cachedPhoneCount 只数当前账号库里的号码缓存。
func cachedPhoneCount(cfg *config.Config) (int, error) {
	reader, err := contacts.OpenReader(cfg.ContactPath())
	if err != nil {
		if errors.Is(err, contacts.ErrNoData) {
			return 0, nil
		}
		return 0, err
	}
	defer reader.Close()
	snapshot, err := reader.Load()
	if err != nil {
		return 0, err
	}
	count := 0
	for _, person := range snapshot.People {
		if strings.TrimSpace(person.PhoneNumber) != "" {
			count++
		}
	}
	return count, nil
}

// statusLine 把同步状态翻译成展示文本；未知就明说「未知」。
func statusLine(status contacts.SyncStatus) (string, string) {
	if !status.IsKnown() {
		return "未知", "未知"
	}
	return status.LastComplete.Local().Format("2006-01-02 15:04:05"),
		(time.Duration(status.CacheAgeSeconds) * time.Second).String()
}
