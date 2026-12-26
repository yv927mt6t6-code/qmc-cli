package cli

import (
	"fmt"
	"os"
	"qmc-attendance/internal/config"
	"qmc-attendance/internal/log"
	"qmc-attendance/internal/mcp"
)

// RunMCPServe 以 MCP 服务的方式跑起来。
// 标准输出只能有协议消息，所以日志全部改到标准错误。
func RunMCPServe(cfg *config.Config, version string, options Options) int {
	log.SetOutput(os.Stderr)
	server := mcp.NewServer(cfg, "qmc", version, options.ReadOnly)
	if err := server.Serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "MCP 服务退出: %v\n", err)
		return 1
	}
	return 0
}
