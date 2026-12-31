package schedule

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"qmc-attendance/internal/clock"
	"qmc-attendance/internal/config"
	"strings"
	"unicode/utf16"
)

// windowsBinary 返回 Windows 上的可执行文件路径。
func windowsBinary(projectDir string) string {
	return filepath.Join(projectDir, "qmc.exe")
}

// buildTaskXML 生成 Windows「任务计划程序」的任务定义（XML）。
//
// 触发器用两个 CalendarTrigger（每天各一次），登录方式用 S4U：
// 不管用户有没有登录都能跑，又不用把密码存进系统。
func buildTaskXML(projectDir, logDir string, triggers []clock.Clock, userID string) string {
	binary := windowsBinary(projectDir)
	arguments := fmt.Sprintf(`/c ""%s" att auto >> "%s" 2>> "%s""`,
		binary,
		filepath.Join(logDir, "cron.out.log"),
		filepath.Join(logDir, "cron.err.log"),
	)

	var builder strings.Builder
	builder.WriteString(`<?xml version="1.0" encoding="UTF-16"?>` + "\n")
	builder.WriteString(`<Task version="1.4" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">` + "\n")
	builder.WriteString("  <RegistrationInfo>\n")
	builder.WriteString("    <Description>量子密信命令行工具</Description>\n")
	builder.WriteString("    <URI>\\" + taskLabel + "</URI>\n")
	builder.WriteString("  </RegistrationInfo>\n")
	builder.WriteString("  <Triggers>\n")
	for _, item := range triggers {
		builder.WriteString("    <CalendarTrigger>\n")
		builder.WriteString(fmt.Sprintf("      <StartBoundary>2020-01-01T%02d:%02d:00</StartBoundary>\n", item.Hour, item.Minute))
		builder.WriteString("      <Enabled>true</Enabled>\n")
		builder.WriteString("      <ScheduleByDay>\n")
		builder.WriteString("        <DaysInterval>1</DaysInterval>\n")
		builder.WriteString("      </ScheduleByDay>\n")
		builder.WriteString("    </CalendarTrigger>\n")
	}
	builder.WriteString("  </Triggers>\n")
	builder.WriteString("  <Principals>\n")
	builder.WriteString("    <Principal id=\"Author\">\n")
	builder.WriteString("      <UserId>" + xmlEscape(userID) + "</UserId>\n")
	builder.WriteString("      <LogonType>S4U</LogonType>\n")
	builder.WriteString("      <RunLevel>LeastPrivilege</RunLevel>\n")
	builder.WriteString("    </Principal>\n")
	builder.WriteString("  </Principals>\n")
	builder.WriteString("  <Settings>\n")
	builder.WriteString("    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>\n")
	builder.WriteString("    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>\n")
	builder.WriteString("    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>\n")
	builder.WriteString("    <StartWhenAvailable>true</StartWhenAvailable>\n")
	builder.WriteString("    <Enabled>true</Enabled>\n")
	builder.WriteString("    <Hidden>false</Hidden>\n")
	builder.WriteString("    <ExecutionTimeLimit>PT1H</ExecutionTimeLimit>\n")
	builder.WriteString("    <Priority>7</Priority>\n")
	builder.WriteString("  </Settings>\n")
	builder.WriteString("  <Actions Context=\"Author\">\n")
	builder.WriteString("    <Exec>\n")
	builder.WriteString("      <Command>cmd.exe</Command>\n")
	builder.WriteString("      <Arguments>" + xmlEscape(arguments) + "</Arguments>\n")
	builder.WriteString("      <WorkingDirectory>" + xmlEscape(projectDir) + "</WorkingDirectory>\n")
	builder.WriteString("    </Exec>\n")
	builder.WriteString("  </Actions>\n")
	builder.WriteString("</Task>\n")
	return builder.String()
}

// parseTaskTriggers 从任务定义 XML 里读回触发时刻；读不出返回空。
func parseTaskTriggers(data []byte) []clock.Clock {
	content := string(data)
	var triggers []clock.Clock
	for {
		start := strings.Index(content, "<StartBoundary>")
		if start < 0 {
			break
		}
		content = content[start+len("<StartBoundary>"):]
		end := strings.Index(content, "</StartBoundary>")
		if end < 0 {
			break
		}
		value := content[:end]
		content = content[end+len("</StartBoundary>"):]
		// StartBoundary 形如 2020-01-01T08:15:00，只取时间部分。
		if index := strings.Index(value, "T"); index >= 0 {
			value = value[index+1:]
		}
		parsed, ok := clock.ParseClock(value)
		if !ok {
			continue
		}
		triggers = append(triggers, parsed)
	}
	return triggers
}

// xmlEscape 把 XML 文本里的特殊字符转义掉。
func xmlEscape(value string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return replacer.Replace(value)
}

// xmlUnescape 把任务定义 XML 文本还原成原始字符串，与 xmlEscape 对应。
// 只处理那五个实体；不认识的实体保持原样，匹配不到就按不归属处理。
func xmlUnescape(value string) string {
	replacer := strings.NewReplacer(
		"&amp;", "&",
		"&lt;", "<",
		"&gt;", ">",
		"&quot;", `"`,
		"&apos;", "'",
	)
	return replacer.Replace(value)
}

// schtasksBackend 用 Windows「任务计划程序」管定时任务。
type schtasksBackend struct {
	cfg *config.Config
	run commandRunner
}

// Name 返回后端名。
func (b *schtasksBackend) Name() string { return "任务计划程序" }

// runner 返回执行 schtasks 的函数；没注入时返回会报错的空实现。
func (b *schtasksBackend) runner() commandRunner {
	if b.run != nil {
		return b.run
	}
	return missingRunner("schtasks")
}

// Install 写好任务定义并注册到任务计划程序。
func (b *schtasksBackend) Install() int {
	project := b.cfg.ProjectDir
	if err := checkRuntimeDir(project, b.cfg.EnvFile); err != nil {
		fmt.Printf("%v\n", err)
		return 1
	}
	triggers := triggerTimes(b.cfg, b.readTriggers())
	document := buildTaskXML(project, b.cfg.LogDir, triggers, windowsUserID())
	path, err := writeTaskXML(document)
	if err != nil {
		fmt.Printf("写任务定义失败: %v\n", err)
		return 1
	}
	defer os.Remove(path)
	code, output := b.runner()("/Create", "/TN", taskLabel, "/XML", path, "/F")
	if code != 0 {
		fmt.Printf("注册任务失败: %s\n", output)
		return 1
	}
	fmt.Printf("已安装定时任务 → %s\n", taskLabel)
	printTriggers(triggers)
	fmt.Printf("  运行目录: %s\n", project)
	if b.removeLegacyTasks() > 0 {
		fmt.Println("有旧任务没清干净，可再跑一次 qmc schedule install 重试")
	}
	if err := SaveBinaryFingerprint(tempFingerprintPath(), fingerprintTarget(project)); err != nil {
		fmt.Printf("%v\n", err)
		return 1
	}
	return 0
}

// Uninstall 删除任务计划程序里的任务。
func (b *schtasksBackend) Uninstall() int {
	code, _ := b.runner()("/Query", "/TN", taskLabel)
	if code != 0 {
		// 当前任务不存在时也清确属本工具的旧任务；没清干净要报非零。
		if b.removeLegacyTasks() > 0 {
			fmt.Println("本来就没有安装")
			return 1
		}
		fmt.Println("本来就没有安装")
		return 0
	}
	failed := false
	if code, output := b.runner()("/Delete", "/TN", taskLabel, "/F"); code != 0 {
		fmt.Printf("删除任务失败: %s\n", output)
		return 1
	}
	if b.removeLegacyTasks() > 0 {
		failed = true
	}
	fmt.Printf("已移除 %s\n", taskLabel)
	_ = RemoveBinaryFingerprint(tempFingerprintPath())
	if failed {
		return 1
	}
	return 0
}

// removeLegacyTasks 删掉改名前留下的旧任务。
// 不清掉的话任务计划程序里会同时留着新旧两个任务，一天打两次卡。
// 任务名只是候选：删之前还要核对任务定义里的命令确实是本工具的 cmd 包装，
// 证据不足就保留并报告。读不出定义（权限、命令失败）也按不删处理。
func (b *schtasksBackend) removeLegacyTasks() int {
	failed := 0
	for _, name := range findLegacyTaskNames(b.queryTaskNames()) {
		code, output := b.runner()("/Query", "/TN", name, "/XML")
		if code != 0 || !legacyTaskActionClaimed(schtasksActionStrings(output)) {
			fmt.Printf("跳过疑似旧任务（读不出本工具命令，未删除）：%s\n", name)
			continue
		}
		if code, output := b.runner()("/Delete", "/TN", name, "/F"); code != 0 {
			fmt.Printf("删除旧任务 %s 失败: %s\n", name, output)
			failed++
			continue
		}
		fmt.Printf("已清理旧任务: %s\n", name)
	}
	return failed
}

// schtasksActionStrings 从任务定义 XML 里抠出会执行的命令串。
// Command 是程序名，Arguments 里可能带本工具路径，两个都要看。
// XML 是 Unescape 后再匹配：任务定义里存的是转义过的文本。
func schtasksActionStrings(document string) []string {
	var items []string
	for _, tag := range []string{"Command", "Arguments"} {
		start := strings.Index(document, "<"+tag+">")
		if start < 0 {
			continue
		}
		start += len(tag) + 2
		end := strings.Index(document[start:], "</"+tag+">")
		if end < 0 {
			continue
		}
		items = append(items, xmlUnescape(document[start:start+end]))
	}
	return items
}

// queryTaskNames 列出任务计划程序里的任务名。
func (b *schtasksBackend) queryTaskNames() []string {
	code, output := b.runner()("/Query", "/FO", "CSV", "/NH")
	if code != 0 {
		return nil
	}
	return parseTaskNames(output)
}

// Status 打印安装状态。
func (b *schtasksBackend) Status() int {
	code, _ := b.runner()("/Query", "/TN", taskLabel)
	fmt.Printf("运行目录: %s\n", b.cfg.ProjectDir)
	fmt.Printf("定时任务配置: %s（%s）\n", taskLabel, installedText(code == 0))
	if code == 0 {
		fmt.Println("加载状态: 已注册")
	} else {
		fmt.Println("加载状态: 未注册")
	}
	// 任务计划程序后端不做运行中检测：口径与其它后端一致，读不到就显示未运行。
	printRunningStatus(0)
	printTriggers(triggerTimes(b.cfg, b.readTriggers()))
	if code == 0 {
		if hasRecord, matches := checkBinaryFingerprint(tempFingerprintPath(), fingerprintTarget(b.cfg.ProjectDir)); hasRecord && !matches {
			fmt.Println("二进制指纹不匹配：已升级，请重新安装：qmc schedule install")
			return 1
		}
	}
	return 0
}

// Print 打印定时任务的配置内容，不动系统。
func (b *schtasksBackend) Print() int {
	triggers := triggerTimes(b.cfg, b.readTriggers())
	fmt.Print(buildTaskXML(b.cfg.ProjectDir, b.cfg.LogDir, triggers, windowsUserID()))
	return 0
}

// readTriggers 读回已注册任务的触发时刻；读不到返回空。
func (b *schtasksBackend) readTriggers() []clock.Clock {
	code, output := b.runner()("/Query", "/TN", taskLabel, "/XML")
	if code != 0 {
		return nil
	}
	return parseTaskTriggers([]byte(output))
}

// writeTaskXML 把任务定义写成 UTF-16（带 BOM）的临时文件。
// schtasks /Create /XML 只认 UTF-16，编码不对会直接报错。
func writeTaskXML(document string) (string, error) {
	path := filepath.Join(os.TempDir(), taskLabel+".xml")
	encoded := utf16.Encode([]rune(document))
	var buffer bytes.Buffer
	buffer.Write([]byte{0xFF, 0xFE})
	for _, unit := range encoded {
		var raw [2]byte
		binary.LittleEndian.PutUint16(raw[:], unit)
		buffer.Write(raw[:])
	}
	if err := os.WriteFile(path, buffer.Bytes(), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func tempFingerprintPath() string {
	return filepath.Join(os.TempDir(), fingerprintTaskLabel+"-"+windowsBinary("")+FingerprintSuffix)
}

// windowsUserID 返回任务计划程序要用的账号名。
func windowsUserID() string {
	user := os.Getenv("USERNAME")
	if user == "" {
		user = os.Getenv("USER")
	}
	domain := os.Getenv("USERDOMAIN")
	if domain == "" || user == "" {
		return user
	}
	return domain + "\\" + user
}
