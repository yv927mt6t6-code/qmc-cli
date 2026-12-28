package schedule

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
)

// FingerprintSuffix 是安装时写入的二进制指纹文件名。
// 文件内容是目标二进制的 SHA-256；旧任务没有这个文件时仍按可执行文件检查。
const FingerprintSuffix = ".sha256"

// BinaryFingerprint 计算 SHA-256 文件指纹。
func BinaryFingerprint(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("读取二进制指纹失败: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// SaveBinaryFingerprint 把安装目标二进制的指纹写到任务配置旁边。
func SaveBinaryFingerprint(configPath, binaryPath string) error {
	sum, err := BinaryFingerprint(binaryPath)
	if err != nil {
		return err
	}
	return os.WriteFile(fingerprintPath(configPath), []byte(sum+"\n"), 0o600)
}

// InstalledBinaryFingerprint 读取安装时记录的指纹；没有记录返回空串。
func InstalledBinaryFingerprint(configPath string) string {
	data, err := os.ReadFile(fingerprintPath(configPath))
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(data))
	if len(text) != sha256.Size*2 || strings.ToLower(text) != text {
		return ""
	}
	for _, char := range text {
		if char < '0' || char > '9' && (char < 'a' || char > 'f') {
			return ""
		}
	}
	return text
}

// RemoveBinaryFingerprint 删除安装时记录的指纹；不存在不是错误。
func RemoveBinaryFingerprint(configPath string) error {
	err := os.Remove(configPath + FingerprintSuffix)
	if err == nil || os.IsNotExist(err) {
		return nil
	}
	return fmt.Errorf("移除二进制指纹失败: %w", err)
}

func fingerprintPath(configPath string) string {
	return configPath + FingerprintSuffix
}

// checkBinaryFingerprint 判断已装配置里的指纹是否仍匹配。
// record 为空表示旧任务没有指纹；false 表示目标二进制已变化。
func checkBinaryFingerprint(configPath, binaryPath string) (hasRecord bool, currentMatches bool) {
	record := InstalledBinaryFingerprint(configPath)
	if record == "" {
		return false, false
	}
	current, err := BinaryFingerprint(binaryPath)
	if err != nil {
		return true, false
	}
	return true, current == record
}

func fingerprintTarget(projectDir string) string {
	return runtimeBinary(projectDir)
}

var fingerprintTaskLabel = taskLabel
