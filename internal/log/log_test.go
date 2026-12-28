package log

import (
	"io"
	"os"
	"path/filepath"
	"qmc-attendance/internal/taskid"
	"strings"
	"testing"
)

// logDir 是本轮测试用的日志目录。
var logDir string

// TestMain 把日志目录指到临时目录，跑完清掉，不留日志文件。
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "qmc-log-test")
	if err != nil {
		panic(err)
	}
	logDir = dir
	os.Setenv("QMC_LOG_DIR", dir)
	code := m.Run()
	resetLogFileState()
	os.RemoveAll(dir)
	os.Exit(code)
}

// captureStdout 抓一段标准输出。
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = writer
	fn()
	os.Stdout = original
	writer.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
	return string(data)
}

// readLogFile 读日志文件的内容。
func readLogFile(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(logDir, "sign.log"))
	if err != nil {
		t.Fatalf("读日志文件失败: %v", err)
	}
	return string(data)
}

// resetLogFileState 关闭旧文件，下次写入时重新读取 QMC_LOG_DIR。
func resetLogFileState() {
	logFileMu.Lock()
	defer logFileMu.Unlock()
	if logFile != nil {
		logFile.Close()
		logFile = nil
	}
	logFileInitialized = false
}

// 没设 QMC_LOG_DIR 时，日志要落在 taskid 定义的默认目录里。
func TestDefaultDirFollowsTaskID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := defaultDir()
	if filepath.Base(dir) != taskid.LogDirName {
		t.Errorf("默认日志目录 %q 该叫 %q", dir, taskid.LogDirName)
	}
	if filepath.Dir(dir) != home {
		t.Errorf("默认日志目录该在用户主目录下：%q", dir)
	}
}

// Info 要同时写屏幕和日志文件；日志目录不存在时要自动创建。
func TestInfoWritesToScreenAndFile(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "logs", "qmc")
	t.Setenv("QMC_LOG_DIR", missingDir)
	resetLogFileState()
	t.Cleanup(resetLogFileState)
	output := captureStdout(t, func() { Info("一条信息") })
	if _, err := os.Stat(missingDir); err != nil {
		t.Fatalf("首次写日志时该创建目录 %s: %v", missingDir, err)
	}
	if !strings.Contains(output, "一条信息") {
		t.Errorf("屏幕上该有这行：%q", output)
	}
	data, err := os.ReadFile(filepath.Join(missingDir, "sign.log"))
	if err != nil {
		t.Fatalf("读日志文件失败: %v", err)
	}
	if !strings.Contains(string(data), "一条信息") {
		t.Errorf("日志文件里该有这行：%q", string(data))
	}
}

// Verbose 默认不打扰屏幕，但日志文件里始终记着。
func TestVerboseOnlyPrintsWhenEnabled(t *testing.T) {
	original := VerboseEnabled
	defer func() { VerboseEnabled = original }()

	VerboseEnabled = false
	output := captureStdout(t, func() { Verbose("悄悄话") })
	if strings.Contains(output, "悄悄话") {
		t.Errorf("没开 --verbose 时不该打到屏幕：%q", output)
	}
	if !strings.Contains(readLogFile(t), "悄悄话") {
		t.Errorf("日志文件里该有这行：%q", readLogFile(t))
	}

	VerboseEnabled = true
	output = captureStdout(t, func() { Verbose("大声话") })
	if !strings.Contains(output, "大声话") {
		t.Errorf("开了 --verbose 就该打到屏幕：%q", output)
	}
}

// 日志是追加的，不能被后一行盖掉。
func TestLogAppends(t *testing.T) {
	// 单独运行本用例时，日志文件要等第一次写入才建出来，起点行数按 0 算。
	data, err := os.ReadFile(filepath.Join(logDir, "sign.log"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("读日志文件失败: %v", err)
	}
	before := strings.Count(string(data), "\n")
	captureStdout(t, func() {
		Info("第一行")
		Info("第二行")
	})
	after := strings.Count(readLogFile(t), "\n")
	if after-before != 2 {
		t.Errorf("日志该追加两行，实际追加 %d 行", after-before)
	}
}

// 每行都带时间戳，方便对着签到记录查。
func TestLogLineHasTimestamp(t *testing.T) {
	output := captureStdout(t, func() { Info("带时间的行") })
	fields := strings.Fields(output)
	if len(fields) < 2 {
		t.Fatalf("输出里该有日期和时间：%q", output)
	}
	if len(fields[0]) != 10 || fields[0][4] != '-' {
		t.Errorf("开头该是日期，实际 %q", fields[0])
	}
	if len(fields[1]) < 8 || fields[1][2] != ':' {
		t.Errorf("第二个字段该是时间，实际 %q", fields[1])
	}
}
