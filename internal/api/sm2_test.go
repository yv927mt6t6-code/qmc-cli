package api

import (
	"math/big"
	"testing"

	"github.com/emmansun/gmsm/sm2/sm2ec"
)

// TestSm2ScalarMultMatchesLibrary 拿 gmsm 的实现给拍：
// 自己的标量乘必须和库里的逐位一致（gmsm 只在测试里出现，不进二进制）。
func TestSm2ScalarMultMatchesLibrary(t *testing.T) {
	curve := sm2ec.P256()
	pubX := new(big.Int).SetBytes(hexBytes(SealSM2PubKeyX))
	pubY := new(big.Int).SetBytes(hexBytes(SealSM2PubKeyY))
	//lint:ignore SA1019 用 gmsm 的 SM2 曲线独立检查公钥坐标，crypto/ecdh 不支持该曲线。
	if !curve.IsOnCurve(pubX, pubY) {
		t.Fatal("内置的服务端公钥不在曲线上")
	}
	for _, scalar := range []int64{1, 2, 3, 7, 65537, 1234567890123} {
		k := big.NewInt(scalar)
		//lint:ignore SA1019 对拍 SM2 基点乘法需要 gmsm 返回完整的横纵坐标。
		wantX, wantY := curve.ScalarBaseMult(k.Bytes())
		gotX, gotY := sm2ScalarBaseMult(k)
		if gotX.Cmp(wantX) != 0 || gotY.Cmp(wantY) != 0 {
			t.Fatalf("[%d]G 与库不一致：\n实际 (%x, %x)\n期望 (%x, %x)", scalar, gotX, gotY, wantX, wantY)
		}
		//lint:ignore SA1019 对拍 SM2 任意点乘法需要 gmsm 返回完整的横纵坐标。
		wantX, wantY = curve.ScalarMult(pubX, pubY, k.Bytes())
		gotX, gotY = sm2ScalarMult(pubX, pubY, k)
		if gotX.Cmp(wantX) != 0 || gotY.Cmp(wantY) != 0 {
			t.Fatalf("[%d]P 与库不一致：\n实际 (%x, %x)\n期望 (%x, %x)", scalar, gotX, gotY, wantX, wantY)
		}
	}
}

// TestSm2IsOnCurve 检查曲线上外的点都能被认出来。
func TestSm2IsOnCurve(t *testing.T) {
	if !sm2IsOnCurve(sm2GenX, sm2GenY) {
		t.Fatal("生成元应当在线上")
	}
	if sm2IsOnCurve(new(big.Int).Add(sm2GenX, big.NewInt(1)), sm2GenY) {
		t.Fatal("乱点不该被认成曲线上的点")
	}
	if sm2IsOnCurve(nil, nil) {
		t.Fatal("空点不该在线上")
	}
}

// TestSm2ConstantsAre256Bit 检查曲线常量没少写一位 hex
// （少一位会让值整体错位，曲线点就悄悄不对了）。
func TestSm2ConstantsAre256Bit(t *testing.T) {
	for name, value := range map[string]*big.Int{
		"素数": sm2Prime, "a": sm2A, "b": sm2B, "阶": sm2Order, "Gx": sm2GenX, "Gy": sm2GenY,
	} {
		if value.BitLen() > 256 {
			t.Fatalf("%s 超过 256 位: %d", name, value.BitLen())
		}
	}
	if sm2Prime.BitLen() != 256 {
		t.Fatalf("素数该是 256 位，实际 %d", sm2Prime.BitLen())
	}
	if sm2Order.BitLen() != 256 {
		t.Fatalf("阶该是 256 位，实际 %d", sm2Order.BitLen())
	}
	if sm2GenX.BitLen() != 254 || sm2GenY.BitLen() != 256 {
		t.Fatalf("生成元位数不对，实际 %d / %d", sm2GenX.BitLen(), sm2GenY.BitLen())
	}
	if sm2B.BitLen() != 254 {
		t.Fatalf("b 该是 254 位（0x28… 开头），实际 %d", sm2B.BitLen())
	}
}
