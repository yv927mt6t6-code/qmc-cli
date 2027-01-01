package log

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"qmc-attendance/internal/taskid"
	"sync"
	"time"
)

// VerboseEnabled 由 --verbose 控制。
var VerboseEnabled bool

// output 是日志的输出位置，默认（nil）表示标准输出。
// MCP 服务模式下要改成标准错误：标准输出只能有协议消息。
var output io.Writer

// SetOutput 改日志的输出位置。
func SetOutput(writer io.Writer) {
	output = writer
}

// Current 返回当前设置的日志输出位置；没设置过时返回 nil。
// 调用方临时改输出位置后，用它把原来的目标恢复回去。
func Current() io.Writer {
	return output
}

// writer 返回当前该写到哪：没设置过就写标准输出。
func writer() io.Writer {
	if output != nil {
		return output
	}
	return os.Stdout
}

var (
	logFileMu          sync.Mutex
	logFile            *os.File
	logFileInitialized bool
)

// timestampedLog 构造带时间戳的日志行。
func timestampedLog(message string) string {
	return time.Now().Format("2006-01-02 15:04:05") + " " + message
}

// Info 把一行同时写到标准输出和日志文件。
func Info(message string) {
	line := timestampedLog(message)
	fmt.Fprintln(writer(), line)
	appendLog(line)
}

// Verbose 只在 --verbose 时输出到标准输出，日志文件里始终记录。
func Verbose(message string) {
	line := timestampedLog(message)
	appendLog(line)
	if VerboseEnabled {
		fmt.Fprintln(writer(), line)
	}
}

// appendLog 追加一行到日志文件；日志写失败不影响主流程。
func appendLog(line string) {
	logFileMu.Lock()
	defer logFileMu.Unlock()
	openLogFileLocked()
	if logFile == nil {
		return
	}
	_, _ = logFile.WriteString(line)
	_, _ = logFile.WriteString("\n")
}

// openLogFileLocked 在首次写入时读取 QMC_LOG_DIR。调用方持有 logFileMu。
func openLogFileLocked() {
	if logFileInitialized {
		return
	}
	logFileInitialized = true
	dir := os.Getenv("QMC_LOG_DIR")
	if dir == "" {
		dir = defaultDir()
		if dir == "" {
			return
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	file, err := os.OpenFile(filepath.Join(dir, "sign.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return
	}
	logFile = file
}

// defaultDir 返回默认日志目录：用户主目录下的隐藏目录，
// 名字由 internal/taskid 统一定义。
func defaultDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, taskid.LogDirName)
}
