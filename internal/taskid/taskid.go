// Package taskid 给出本工具在系统里的统一标识。
//
// 标识只在这里定义一次，各平台的名字都由它派生：
// macOS 的 launchd 任务、Windows 的任务计划程序任务用完整标识；
// Linux 的 systemd unit 名与 crontab 块标记用去掉域名前缀的短名；
// 日志目录是用户主目录下的隐藏目录。
//
// 这个包只依赖标准库，是依赖图的最底层：config / log / schedule 都从它取名字，
// 免得同一个标识散落多处，改名时漏掉一处。
package taskid

const (
	// Label 是本工具的统一标识。
	Label = "com.qmc.auto-sign"

	// Short 是去掉域名前缀的短名：systemd unit 名与 crontab 块标记用它。
	Short = "qmc-auto-sign"

	// LogDirName 是默认日志目录名（用户主目录下的隐藏目录）。
	// 日志目录不再跟着定时任务标识走：日志属于 qmc CLI 本身，而不是
	// 某一次自动签到任务。写入前会用 os.MkdirAll 创建缺失目录。
	LogDirName = ".com.qmc.cli"
)
