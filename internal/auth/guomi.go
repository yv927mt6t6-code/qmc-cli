package auth

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"github.com/emmansun/gmsm/sm3"
	"github.com/emmansun/gmsm/sm4"
	"qmc-attendance/internal/api"
	"strings"
)

const guomiSalt = "lzrz706063779648"

// sm4ECBEncrypt 按 PKCS#7 填充做 SM4-ECB 加密。
func sm4ECBEncrypt(key, plain []byte) ([]byte, error) {
	if len(key) != 16 {
		return nil, fmt.Errorf("SM4 密钥必须是 16 字节")
	}
	cipher, err := sm4.NewCipher(key)
	if err != nil {
		return nil, err
	}
	padded := api.PKCS7Pad(plain, sm4.BlockSize)
	encrypted := make([]byte, len(padded))
	for start := 0; start < len(padded); start += sm4.BlockSize {
		cipher.Encrypt(encrypted[start:start+sm4.BlockSize], padded[start:start+sm4.BlockSize])
	}
	return encrypted, nil
}

// sm3Key 用「手机号 + 固定盐」派生 SM4 密钥的前 16 字节。
func sm3Key(phone string) []byte {
	sum := sm3.New()
	_, _ = sum.Write([]byte(phone + guomiSalt))
	digest := sum.Sum(nil)
	return digest[:16]
}

func deriveInnerCipher(password, challenge string) (string, error) {
	key, err := hex.DecodeString(challenge)
	if err != nil {
		return "", fmt.Errorf("挑战格式不对: %q", challenge)
	}
	if len(key) != 16 {
		return "", fmt.Errorf("挑战长度不对（需要 16 字节）: %q", challenge)
	}
	sum := md5.Sum([]byte(password))
	encrypted, err := sm4ECBEncrypt(key, []byte(hex.EncodeToString(sum[:])))
	if err != nil {
		return "", err
	}
	return upperHex(encrypted), nil
}

func buildPassword(phone, password, challenge string) (string, error) {
	if challenge == "" {
		return "", fmt.Errorf("缺少挑战，无法构造密码密文")
	}
	inner, err := deriveInnerCipher(password, challenge)
	if err != nil {
		return "", err
	}
	encrypted, err := sm4ECBEncrypt(sm3Key(phone), []byte(inner[:64]))
	if err != nil {
		return "", err
	}
	return upperHex(encrypted), nil
}

// upperHex 输出大写 hex。
func upperHex(data []byte) string {
	return strings.ToUpper(hex.EncodeToString(data))
}
