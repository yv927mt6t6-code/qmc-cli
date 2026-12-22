package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// stdinReader 是整个进程共用的标准输入读取器。
// 交互式提问可能连着问好几项（手机号、密码），
// 每次新建 reader 会把前一次读走后剩下的输入吞掉，共用一个才稳。
var stdinReader = bufio.NewReader(os.Stdin)

// isTerminal 报告标准输入是不是终端。
// 脚本、管道、cron 里都不是终端，这时不能干等用户敲字，调用方要自己绕开提问。
// 判断交给平台层的 ioctl：/dev/null 也是字符设备，光看文件类型会认错。
func isTerminal() bool {
	return isTerminalFile(os.Stdin)
}

// promptPassword 在终端上问一句密码，输入不回显。
// 不是终端时返回 ok=false，调用方自己决定怎么退回去。
func promptPassword(label string) (string, bool) {
	if !isTerminal() {
		return "", false
	}
	fmt.Print(label)
	restore, err := disableEcho(os.Stdin)
	if err != nil {
		// 关不掉回显就照常读，只是密码会显示在屏幕上。
		line := readLine()
		fmt.Println()
		return line, true
	}
	line := readLine()
	restore()
	fmt.Println()
	return line, true
}

// promptLine 在终端上问一句普通输入（手机号），输入会回显。
func promptLine(label string) (string, bool) {
	if !isTerminal() {
		return "", false
	}
	fmt.Print(label)
	line := readLine()
	fmt.Println()
	return line, true
}

// readLine 读一行，去掉行尾的换行符。
func readLine() string {
	line, err := stdinReader.ReadString('\n')
	if err != nil && line == "" {
		return ""
	}
	return strings.TrimRight(line, "\r\n")
}
