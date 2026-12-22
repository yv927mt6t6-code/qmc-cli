package api

import (
	"encoding/hex"
	"math/big"
	"strings"
	"testing"
)

// TestSealEnvelopeFormat 检查信封的形状：大写 hex 的 DER，
// 结构是 SEQUENCE { x INTEGER, y INTEGER, C3 OCTET STRING(32), C2 OCTET STRING(16) }。
func TestSealEnvelopeFormat(t *testing.T) {
	session, err := NewSealSession()
	if err != nil {
		t.Fatalf("造会话失败: %v", err)
	}
	cipher := session.Cipher()
	if cipher != strings.ToUpper(cipher) {
		t.Fatalf("信封应当是大写 hex: %q", cipher)
	}
	raw, err := hex.DecodeString(cipher)
	if err != nil {
		t.Fatalf("信封不是合法 hex: %v", err)
	}
	items, err := parseDERSequence(raw)
	if err != nil {
		t.Fatalf("信封不是预期的 DER: %v", err)
	}
	if len(items) != 4 {
		t.Fatalf("信封里该有 4 段，实际 %d 段", len(items))
	}
	x, ok := items[0].(derIntValue)
	if !ok {
		t.Fatalf("第一段该是 INTEGER，实际 %T", items[0])
	}
	y, ok := items[1].(derIntValue)
	if !ok {
		t.Fatalf("第二段该是 INTEGER，实际 %T", items[1])
	}
	c3, ok := items[2].([]byte)
	if !ok || len(c3) != 32 {
		t.Fatalf("第三段该是 32 字节的 C3，实际 %v", items[2])
	}
	c2, ok := items[3].([]byte)
	if !ok || len(c2) != 16 {
		t.Fatalf("第四段该是 16 字节的 C2，实际 %v", items[3])
	}
	if !sm2IsOnCurve(x.value, y.value) {
		t.Fatal("信封里的曲线点不在 SM2 曲线上")
	}
}

// TestSealBodyRoundTrip 检查请求体加密与响应解密能对上。
func TestSealBodyRoundTrip(t *testing.T) {
	session, err := NewSealSession()
	if err != nil {
		t.Fatalf("造会话失败: %v", err)
	}
	plain := []byte(`{"businessId":"6610040000","phone":"13000000000"}`)
	encrypted, err := session.EncryptBody(plain)
	if err != nil {
		t.Fatalf("加密请求体失败: %v", err)
	}
	if len(encrypted)%32 != 0 {
		t.Fatalf("密文 hex 长度该是 32 的倍数，实际 %d", len(encrypted))
	}
	decrypted, err := session.DecryptBody(encrypted)
	if err != nil {
		t.Fatalf("解密失败: %v", err)
	}
	if string(decrypted) != string(plain) {
		t.Fatalf("解密结果不对：%q", string(decrypted))
	}
}

// TestSealSignFixedVector 把签名公式钉死：HMAC-SM3(会话密钥, 时间戳_登录名_小写票据 + 请求体)。
func TestSealSignFixedVector(t *testing.T) {
	session := sealSessionWithKey([]byte("0123456789abcdef"))
	sign := SealSign(session, 1700000000000, "13000000000", "ST-1-AbC", `{"businessId":"6610040000","phone":"13000000000"}`)
	const want = "973cd27fdcfc69fa55f2082eaa65a1d75608d11ba75275a59a376dda30179865"
	if sign != want {
		t.Fatalf("签名不对：\n实际 %s\n期望 %s", sign, want)
	}
}

// TestSealSignIgnoresTicketCase 检查票据在签名里要转小写。
func TestSealSignIgnoresTicketCase(t *testing.T) {
	session := sealSessionWithKey([]byte("0123456789abcdef"))
	upper := SealSign(session, 1700000000000, "13000000000", "ST-1-AbC", "{}")
	lower := SealSign(session, 1700000000000, "13000000000", "st-1-abc", "{}")
	if upper != lower {
		t.Fatalf("票据大小写不该影响签名：%s vs %s", upper, lower)
	}
}

// derIntValue 是解析出来的 DER INTEGER。
type derIntValue struct {
	value *big.Int
}

// parseDERSequence 解析信封里的 SEQUENCE，返回里面的各个片段。
func parseDERSequence(raw []byte) ([]any, error) {
	content, err := derContent(raw)
	if err != nil {
		return nil, err
	}
	var items []any
	for len(content) > 0 {
		if len(content) < 2 {
			return nil, errNotDER
		}
		tag := content[0]
		length := int(content[1])
		if len(content) < 2+length {
			return nil, errNotDER
		}
		body := content[2 : 2+length]
		switch tag {
		case 0x02:
			items = append(items, derIntValue{value: new(big.Int).SetBytes(body)})
		case 0x04:
			items = append(items, append([]byte{}, body...))
		default:
			return nil, errNotDER
		}
		content = content[2+length:]
	}
	return items, nil
}

// derContent 取 SEQUENCE 的内容。
func derContent(raw []byte) ([]byte, error) {
	if len(raw) < 2 || raw[0] != 0x30 {
		return nil, errNotDER
	}
	length := int(raw[1])
	if len(raw) < 2+length {
		return nil, errNotDER
	}
	return raw[2 : 2+length], nil
}

// errNotDER 表示不是预期的 DER 结构。
var errNotDER = errNotDERType{}

// errNotDERType 是 DER 解析失败的错误类型。
type errNotDERType struct{}

func (errNotDERType) Error() string { return "不是预期的 DER 结构" }
