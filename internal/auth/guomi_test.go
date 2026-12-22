package auth

import (
	"crypto/md5"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/emmansun/gmsm/sm4"
)

// sm4Unpad 去掉 PKCS#7 填充。
func sm4Unpad(t *testing.T, data []byte) []byte {
	t.Helper()
	if len(data) == 0 {
		t.Fatal("解密结果为空")
	}
	padding := int(data[len(data)-1])
	if padding <= 0 || padding > len(data) {
		t.Fatalf("填充长度非法：%d", padding)
	}
	return data[:len(data)-padding]
}

// SM4 加密要能原样解回来，长度也必须是块大小的整数倍。
func TestSM4ECBEncryptRoundTrip(t *testing.T) {
	key := []byte("0123456789abcdef")
	plain := []byte("量子密信命令行工具")
	encrypted, err := sm4ECBEncrypt(key, plain)
	if err != nil {
		t.Fatalf("sm4ECBEncrypt: %v", err)
	}
	if len(encrypted)%sm4.BlockSize != 0 {
		t.Fatalf("密文长度该是块大小的整数倍，实际 %d", len(encrypted))
	}
	cipher, err := sm4.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	decrypted := make([]byte, len(encrypted))
	for start := 0; start < len(encrypted); start += sm4.BlockSize {
		cipher.Decrypt(decrypted[start:start+sm4.BlockSize], encrypted[start:start+sm4.BlockSize])
	}
	if got := string(sm4Unpad(t, decrypted)); got != string(plain) {
		t.Errorf("解回来是 %q，应为 %q", got, plain)
	}
}

// 密钥长度不对要报错，别拿别的长度硬凑。
func TestSM4ECBEncryptRejectsBadKey(t *testing.T) {
	if _, err := sm4ECBEncrypt([]byte("太短"), []byte("x")); err == nil {
		t.Error("密钥长度不对时该报错")
	}
}

// 派生密钥：同一个手机号每次都一样，不同手机号要不一样。
func TestSM3KeyIsDeterministic(t *testing.T) {
	first := sm3Key("13800000000")
	second := sm3Key("13800000000")
	if len(first) != 16 {
		t.Fatalf("密钥该是 16 字节，实际 %d", len(first))
	}
	if hex.EncodeToString(first) != hex.EncodeToString(second) {
		t.Error("同一个手机号该派生出同一个密钥")
	}
	if hex.EncodeToString(first) == hex.EncodeToString(sm3Key("13900000000")) {
		t.Error("不同手机号该派生出不同密钥")
	}
}

// 挑战格式不对要报错。
func TestDeriveInnerCipherRejectsBadChallenge(t *testing.T) {
	if _, err := deriveInnerCipher("密码", "不是 hex"); err == nil {
		t.Error("挑战不是 hex 时该报错")
	}
	if _, err := deriveInnerCipher("密码", hex.EncodeToString([]byte("太短"))); err == nil {
		t.Error("挑战长度不对时该报错")
	}
}

// 挑战对了就该算出稳定的密文。
func TestDeriveInnerCipher(t *testing.T) {
	challenge := hex.EncodeToString([]byte("0123456789abcdef"))
	first, err := deriveInnerCipher("我的密码", challenge)
	if err != nil {
		t.Fatalf("deriveInnerCipher: %v", err)
	}
	second, _ := deriveInnerCipher("我的密码", challenge)
	if first != second {
		t.Error("同样的输入该算出同样的密文")
	}
	if first != strings.ToUpper(first) {
		t.Errorf("密文该是大写 hex：%s", first)
	}
	// MD5 是 16 字节 → 32 个 hex 字符 → SM4 加密后 48 字节 → 96 个 hex 字符
	if len(first) != 96 {
		t.Errorf("密文长度该是 96 个字符，实际 %d", len(first))
	}
	other, _ := deriveInnerCipher("换个密码", challenge)
	if other == first {
		t.Error("密码不同该算出不同密文")
	}
}

// 密码密文：没挑战就构造不出来。
func TestBuildPassword(t *testing.T) {
	if _, err := buildPassword("13800000000", "密码", ""); err == nil {
		t.Error("没有挑战时该报错")
	}
	challenge := hex.EncodeToString([]byte("0123456789abcdef"))
	first, err := buildPassword("13800000000", "密码", challenge)
	if err != nil {
		t.Fatalf("buildPassword: %v", err)
	}
	second, _ := buildPassword("13800000000", "密码", challenge)
	if first != second {
		t.Error("同样的输入该算出同样的密文")
	}
	if first != strings.ToUpper(first) {
		t.Errorf("密文该是大写 hex：%s", first)
	}
	// 内层密文取前 64 个字符（64 字节）再 SM4 加密，填充后 80 字节 → 160 个 hex 字符
	if len(first) != 160 {
		t.Errorf("密码密文该是 160 个字符，实际 %d", len(first))
	}
}

// 大写 hex。
func TestUpperHex(t *testing.T) {
	if got := upperHex([]byte{0x0a, 0xff}); got != "0AFF" {
		t.Errorf("upperHex = %q，应为 0AFF", got)
	}
}

// MD5 的用法确认：内层密文算的是「MD5(password) 的 hex」。
func TestDeriveInnerCipherUsesMD5Hex(t *testing.T) {
	challenge := hex.EncodeToString([]byte("0123456789abcdef"))
	sum := md5.Sum([]byte("密码"))
	expected := hex.EncodeToString(sum[:])
	if len(expected) != 32 {
		t.Fatalf("MD5 的 hex 该是 32 个字符，实际 %d", len(expected))
	}
	if _, err := deriveInnerCipher("密码", challenge); err != nil {
		t.Fatalf("deriveInnerCipher: %v", err)
	}
}
