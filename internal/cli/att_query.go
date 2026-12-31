package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"qmc-attendance/internal/api"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
)

// AttQueryReader 是考勤侧三个只读查询用到的接口。
type AttQueryReader interface {
	FetchReapplyLimits(ctx context.Context) (api.ReapplyLimits, error)
	FetchApplications(ctx context.Context, day string) ([]api.AttApplication, error)
	FetchReminderConfig(ctx context.Context) (api.ReminderConfig, error)
}

// OpenAttQuery 取登录态并造考勤客户端；测试里换成假实现。
var OpenAttQuery = func(cfg *config.Config, probe bool) (AttQueryReader, error) {
	token, err := auth.ExistingToken(cfg, probe)
	if err != nil {
		return nil, err
	}
	return clientFor(cfg, token), nil
}

// RunAttQuery 分发考勤侧的只读查询。
//
// 这一层只做「查」：不提交、不审批、不打卡，也不碰任何写接口。
func RunAttQuery(cfg *config.Config, options Options, action string) int {
	switch action {
	case "reapply-limits":
		return runReapplyLimits(cfg, options)
	case "applications":
		return runApplications(cfg, options)
	case "reminder-config":
		return runReminderConfig(cfg, options)
	default:
		fmt.Fprintln(os.Stderr, "未知的 qmc att 只读查询子命令")
		return 2
	}
}

// attQueryClient 取客户端；未登录与鉴权失败都在这里分流。
func attQueryClient(cfg *config.Config, options Options) (AttQueryReader, int, bool) {
	client, err := OpenAttQuery(cfg, !options.NoProbe)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrNotLoggedIn):
			printNotLoggedInTo(os.Stderr, cfg, "")
		case errors.Is(err, auth.ErrWrongPassword):
			fmt.Fprintf(os.Stderr, "%s。别连续重试，可能会锁账号。\n", auth.ErrWrongPassword)
		default:
			fmt.Fprintln(os.Stderr, "考勤身份验证失败，请清理旧凭据并运行 qmc login")
		}
		return nil, 1, false
	}
	return client, 0, true
}

// attQueryProblem 打印查询失败的原因：统一写标准错误，标准输出只留结果。
// 错误文案由 api 层受控给出，这里不加工、不回显服务端原文。
func attQueryProblem(err error) int {
	switch {
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(os.Stderr, "查询已取消")
	case errors.Is(err, context.DeadlineExceeded):
		fmt.Fprintln(os.Stderr, "查询超时")
	default:
		fmt.Fprintf(os.Stderr, "查询失败：%v\n", err)
	}
	return 1
}
