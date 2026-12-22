package api

import (
	"crypto/hmac"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"

	"github.com/emmansun/gmsm/kdf"
	"github.com/emmansun/gmsm/sm3"
	"github.com/emmansun/gmsm/sm4"
)

// sealKeyLength 是会话密钥长度，同时也是 SM4 密钥长度。
const sealKeyLength = 16

// SealSession 是量子密信加密接口的一次会话：
// 随机会话密钥 M，加上用服务端 SM2 公钥封装出来的信封。
type SealSession struct {
	key    []byte
	cipher string
}

// NewSealSession 生成会话密钥，并用服务端 SM2 公钥封装成 X-Key-Cipher。
func NewSealSession() (*SealSession, error) {
	key := make([]byte, sealKeyLength)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("生成会话密钥失败: %w", err)
	}
	cipher, err := sealEnvelope(key)
	if err != nil {
		return nil, err
	}
	return &SealSession{key: key, cipher: cipher}, nil
}

// sealSessionWithKey 造一个只带密钥的会话，给单测用。
func sealSessionWithKey(key []byte) *SealSession {
	return &SealSession{key: key}
}

// Cipher 返回 X-Key-Cipher 头的值（大写 hex 的 DER）。
func (s *SealSession) Cipher() string {
	return s.cipher
}

// EncryptBody 用会话密钥做 SM4-ECB 加密，返回小写 hex。
func (s *SealSession) EncryptBody(plain []byte) (string, error) {
	block, err := sm4.NewCipher(s.key)
	if err != nil {
		return "", fmt.Errorf("SM4 密钥非法: %w", err)
	}
	padded := PKCS7Pad(plain, sm4.BlockSize)
	encrypted := make([]byte, len(padded))
	for start := 0; start < len(padded); start += sm4.BlockSize {
		block.Encrypt(encrypted[start:start+sm4.BlockSize], padded[start:start+sm4.BlockSize])
	}
	return hex.EncodeToString(encrypted), nil
}

// DecryptBody 解密响应体里 {"data":"<hex>"} 的那串 hex。
func (s *SealSession) DecryptBody(text string) ([]byte, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, fmt.Errorf("密文不是合法 hex: %w", err)
	}
	block, err := sm4.NewCipher(s.key)
	if err != nil {
		return nil, fmt.Errorf("SM4 密钥非法: %w", err)
	}
	if len(raw) == 0 || len(raw)%sm4.BlockSize != 0 {
		return nil, fmt.Errorf("密文长度不是 SM4 分组倍数")
	}
	plain := make([]byte, len(raw))
	// gmsm 的 SM4 分组实现一次只处理一个分组，得自己循环。
	for start := 0; start < len(raw); start += sm4.BlockSize {
		block.Decrypt(plain[start:start+sm4.BlockSize], raw[start:start+sm4.BlockSize])
	}
	return stripSealPadding(plain), nil
}

// SealSign 计算 Sign 头：HMAC-SM3(会话密钥, 时间戳_登录名_票据 + 请求体)。
// 票据在这里要小写 —— App 只在签名里把票据转小写，请求头里仍是原样。
func SealSign(session *SealSession, timestamp int64, loginID, ticket, body string) string {
	mac := hmac.New(sm3.New, session.key)
	fmt.Fprintf(mac, "%d_%s_%s", timestamp, loginID, strings.ToLower(ticket))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

// sealEnvelope 把会话密钥用服务端 SM2 公钥封装，返回 DER 的大写 hex。
//
// 结构（从 hmacsdk 的密文格式反推）：
//
//	SEQUENCE { x INTEGER, y INTEGER, C3 OCTET STRING(32), C2 OCTET STRING(16) }
//
// 其中 C1 = [k]G，C2 = 会话密钥 ⊕ KDF(共享点)，C3 = SM3(共享点 x ‖ 会话密钥 ‖ 共享点 y)。
func sealEnvelope(key []byte) (string, error) {
	pubX := new(big.Int).SetBytes(hexBytes(SealSM2PubKeyX))
	pubY := new(big.Int).SetBytes(hexBytes(SealSM2PubKeyY))
	if !sm2IsOnCurve(pubX, pubY) {
		return "", fmt.Errorf("内置的服务端 SM2 公钥不在曲线上")
	}
	k, err := rand.Int(rand.Reader, sm2Order)
	if err != nil {
		return "", fmt.Errorf("生成随机数失败: %w", err)
	}
	c1x, c1y := sm2ScalarBaseMult(k)
	sharedX, sharedY := sm2ScalarMult(pubX, pubY, k)
	sharedXBytes, sharedYBytes := fixed32(sharedX.Bytes()), fixed32(sharedY.Bytes())
	shared := append(sharedXBytes, sharedYBytes...)
	derived := kdf.Kdf(sm3.New, shared, sealKeyLength)
	c2 := xorBytes(key, derived)
	c3 := sm3.Sum(append(append(append([]byte{}, sharedXBytes...), key...), sharedYBytes...))
	der := derSequence(derInteger(c1x), derInteger(c1y), derOctetString(c3[:]), derOctetString(c2))
	return strings.ToUpper(hex.EncodeToString(der)), nil
}

// stripSealPadding 去掉 SM4 解密后的尾部填充。
// 服务端用 PKCS#7，个别响应是零填充，两种都认。
func stripSealPadding(data []byte) []byte {
	end := len(data)
	for end > 0 && data[end-1] == 0 {
		end--
	}
	if end == 0 {
		return data
	}
	padding := int(data[end-1])
	if padding > 0 && padding <= sm4.BlockSize && padding <= end {
		same := true
		for _, value := range data[end-padding : end] {
			if int(value) != padding {
				same = false
				break
			}
		}
		if same {
			return data[:end-padding]
		}
	}
	return data[:end]
}

// fixed32 把整数补成 32 字节大端。
func fixed32(raw []byte) []byte {
	out := make([]byte, 32)
	copy(out[32-len(raw):], raw)
	return out
}

// xorBytes 逐字节异等。
func xorBytes(left, right []byte) []byte {
	out := make([]byte, len(left))
	for i := range left {
		out[i] = left[i] ^ right[i]
	}
	return out
}

// hexBytes 把 hex 字符串解成字节。
func hexBytes(text string) []byte {
	raw, err := hex.DecodeString(text)
	if err != nil {
		return nil
	}
	return raw
}

// derInteger 编码 DER 的 INTEGER：高位为 1 时前面补一个 0x00。
func derInteger(value *big.Int) []byte {
	raw := value.Bytes()
	if len(raw) == 0 {
		raw = []byte{0}
	}
	if raw[0]&0x80 != 0 {
		raw = append([]byte{0}, raw...)
	}
	return append([]byte{0x02, byte(len(raw))}, raw...)
}

// derOctetString 编码 DER 的 OCTET STRING。
func derOctetString(raw []byte) []byte {
	return append([]byte{0x04, byte(len(raw))}, raw...)
}

// derSequence 把若干 DER 片段包进 SEQUENCE。
func derSequence(items ...[]byte) []byte {
	var content []byte
	for _, item := range items {
		content = append(content, item...)
	}
	return append([]byte{0x30, byte(len(content))}, content...)
}
