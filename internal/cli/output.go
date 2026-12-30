package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"qmc-attendance/internal/auth"
	"qmc-attendance/internal/config"
)

// printJSON 打印接口返回的 JSON。
func printJSON(value any) (err error) {
	defer func() {
		if err != nil {
			fmt.Fprintln(os.Stderr, "JSON 写出失败:", err)
		}
	}()
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	err = encoder.Encode(value)
	return err
}

// printCredentialProblem 说明凭据为什么不能用，并给出下一步动作。
// 一条凭据都没有时按「未登录」处理，告诉用户去跑 qmc login。
func printCredentialProblem(cfg *config.Config, reason string) {
	if !auth.HasToken(cfg) {
		printNotLoggedIn(cfg, "配置里还没有考勤 token。")
		return
	}
	fmt.Printf("token 检查：%s\n", reason)
	if !auth.HasCredential(cfg) {
		fmt.Println("没有可用的登录凭据（.env 里需要 QMC_PHONE 与 QMC_PASSWORD）。")
		fmt.Printf("配置文件：%s\n", cfg.EnvFile)
		fmt.Println("先登录一次：qmc login --user <你的手机号>")
	}
}

// printNotLoggedIn 提示还没登录，并给出登录命令。
// detail 说明为什么判定为「未登录」，为空时用默认说法。
// .env 的位置是固定的，把路径一并打出来，省得用户猜该往哪放。
func printNotLoggedIn(cfg *config.Config, detail string) {
	printNotLoggedInTo(os.Stdout, cfg, detail)
}

func printNotLoggedInTo(out io.Writer, cfg *config.Config, detail string) {
	if detail == "" {
		detail = "配置里还没有考勤 token。"
	}
	fmt.Fprintf(out, "未登录：%s\n", detail)
	fmt.Fprintf(out, "配置文件：%s\n", cfg.EnvFile)
	fmt.Fprintln(out, "先登录一次：qmc login --user <你的手机号>")
	fmt.Fprintln(out, "（密码建议用 --pass-stdin 从标准输入读，别写进命令行）")
}

// printFetchFailure 打印取状态失败的错误；一条凭据都没有时给登录指引。
func printFetchFailure(cfg *config.Config, err error) {
	if errors.Is(err, auth.ErrNotLoggedIn) {
		printNotLoggedIn(cfg, err.Error())
		return
	}
	fmt.Printf("失败: %v\n", err)
}
