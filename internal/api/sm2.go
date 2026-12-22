package api

import (
	"math/big"
)

// SM2 推荐曲线（GM/T 0003 的 sm2p256v1）的参数。
// 这里只做群运算（标量乘），不实现 SM2 的加解密协议，
// 所以用 math/big 写就够，不必把整个椭圆曲线库拖进二进制。
var (
	sm2Prime = sm2Hex("fffffffeffffffffffffffffffffffffffffffff00000000ffffffffffffffff")
	sm2A     = new(big.Int).Sub(sm2Prime, big.NewInt(3))
	sm2B     = sm2Hex("28e9fa9e9d9f5e344d5a9e4bcf6509a7f39789f515ab8f92ddbcbd414d940e93")
	sm2Order = sm2Hex("fffffffeffffffffffffffffffffffff7203df6b21c6052b53bbf40939d54123")
	sm2GenX  = sm2Hex("32c4ae2c1f1981195f9904466a39c9948fe30bbff2660be1715a4589334c74c7")
	sm2GenY  = sm2Hex("bc3736a2f4f6779c59bdcee36b692153d0a9877cc62a474002df32e52139f0a0")
)

// sm2Hex 把 hex 常量解成整数。
func sm2Hex(text string) *big.Int {
	value, ok := new(big.Int).SetString(text, 16)
	if !ok {
		panic("SM2 参数写错了: " + text)
	}
	return value
}

// sm2Reduce 把整数对曲线模数取模。
func sm2Reduce(value *big.Int) *big.Int {
	return new(big.Int).Mod(value, sm2Prime)
}

// sm2IsOnCurve 检查一个仿射点是否在曲线上。
func sm2IsOnCurve(x, y *big.Int) bool {
	if x == nil || y == nil {
		return false
	}
	if x.Sign() < 0 || x.Cmp(sm2Prime) >= 0 || y.Sign() < 0 || y.Cmp(sm2Prime) >= 0 {
		return false
	}
	// y² = x³ + ax + b
	left := sm2Reduce(new(big.Int).Mul(y, y))
	right := sm2Reduce(new(big.Int).Mul(x, x))
	right = sm2Reduce(new(big.Int).Mul(right, x))
	right = sm2Reduce(right.Add(right, sm2Reduce(new(big.Int).Mul(sm2A, x))))
	right = sm2Reduce(right.Add(right, sm2B))
	return left.Cmp(right) == 0
}

// sm2ScalarBaseMult 算 [k]G —— 生成元上的标量乘。
func sm2ScalarBaseMult(k *big.Int) (*big.Int, *big.Int) {
	return sm2ScalarMult(sm2GenX, sm2GenY, k)
}

// sm2ScalarMult 算 [k]P —— 任意曲线点上的标量乘。
// 用雅可比坐标做倍点与加点（EFD 上的 dbl-2007-bl / add-2007-bl，
// 后者针对 a = -3 的曲线）。
func sm2ScalarMult(px, py, k *big.Int) (*big.Int, *big.Int) {
	if k == nil || k.Sign() <= 0 {
		return nil, nil
	}
	point := &sm2Point{x: new(big.Int), y: new(big.Int), z: new(big.Int)}
	base := &sm2Point{x: new(big.Int).Set(px), y: new(big.Int).Set(py), z: big.NewInt(1)}
	for _, bit := range k.Bytes() {
		for index := 7; index >= 0; index-- {
			point = sm2Double(point)
			if bit&(1<<uint(index)) != 0 {
				point = sm2Add(point, base)
			}
		}
	}
	return sm2Affine(point)
}

// sm2Point 是雅可比坐标下的点：仿射坐标是 (x/z², y/z³)。
// z = 0 表示无穷远点。
type sm2Point struct {
	x *big.Int
	y *big.Int
	z *big.Int
}

// sm2Double 倍点（EFD dbl-2007-bl，a = -3）。
func sm2Double(point *sm2Point) *sm2Point {
	if point.z.Sign() == 0 {
		return point
	}
	xx := sm2Reduce(new(big.Int).Mul(point.x, point.x))
	yy := sm2Reduce(new(big.Int).Mul(point.y, point.y))
	yyyy := sm2Reduce(new(big.Int).Mul(yy, yy))
	zz := sm2Reduce(new(big.Int).Mul(point.z, point.z))
	sum := sm2Reduce(new(big.Int).Add(point.x, yy))
	s := sm2Reduce(new(big.Int).Mul(sum, sum))
	s = sm2Reduce(s.Sub(s, xx))
	s = sm2Reduce(s.Sub(s, yyyy))
	s = sm2Reduce(s.Lsh(s, 1))
	m := sm2Reduce(new(big.Int).Mul(xx, big.NewInt(3)))
	m = sm2Reduce(m.Add(m, sm2Reduce(new(big.Int).Mul(sm2A, sm2Reduce(new(big.Int).Mul(zz, zz))))))
	t := sm2Reduce(new(big.Int).Mul(m, m))
	t = sm2Reduce(t.Sub(t, sm2Reduce(new(big.Int).Lsh(s, 1))))
	x3 := new(big.Int).Set(t)
	y3 := sm2Reduce(new(big.Int).Mul(m, sm2Reduce(new(big.Int).Sub(s, t))))
	y3 = sm2Reduce(y3.Sub(y3, sm2Reduce(new(big.Int).Lsh(yyyy, 3))))
	yz := sm2Reduce(new(big.Int).Add(point.y, point.z))
	z3 := sm2Reduce(new(big.Int).Mul(yz, yz))
	z3 = sm2Reduce(z3.Sub(z3, yy))
	z3 = sm2Reduce(z3.Sub(z3, zz))
	return &sm2Point{x: x3, y: y3, z: z3}
}

// sm2Add 加点（EFD add-2007-bl，a = -3）。
func sm2Add(p1, p2 *sm2Point) *sm2Point {
	if p1.z.Sign() == 0 {
		return &sm2Point{x: new(big.Int).Set(p2.x), y: new(big.Int).Set(p2.y), z: new(big.Int).Set(p2.z)}
	}
	if p2.z.Sign() == 0 {
		return &sm2Point{x: new(big.Int).Set(p1.x), y: new(big.Int).Set(p1.y), z: new(big.Int).Set(p1.z)}
	}
	z1z1 := sm2Reduce(new(big.Int).Mul(p1.z, p1.z))
	z2z2 := sm2Reduce(new(big.Int).Mul(p2.z, p2.z))
	u1 := sm2Reduce(new(big.Int).Mul(p1.x, z2z2))
	u2 := sm2Reduce(new(big.Int).Mul(p2.x, z1z1))
	s1 := sm2Reduce(new(big.Int).Mul(p1.y, sm2Reduce(new(big.Int).Mul(p2.z, z2z2))))
	s2 := sm2Reduce(new(big.Int).Mul(p2.y, sm2Reduce(new(big.Int).Mul(p1.z, z1z1))))
	h := sm2Reduce(new(big.Int).Sub(u2, u1))
	r := sm2Reduce(new(big.Int).Sub(s2, s1))
	r = sm2Reduce(r.Lsh(r, 1))
	if h.Sign() == 0 {
		if r.Sign() == 0 {
			return sm2Double(p1)
		}
		// 互为反点，加出来是无穷远点。
		return &sm2Point{x: new(big.Int), y: new(big.Int), z: new(big.Int)}
	}
	i := sm2Reduce(new(big.Int).Lsh(h, 1))
	i = sm2Reduce(new(big.Int).Mul(i, i))
	j := sm2Reduce(new(big.Int).Mul(h, i))
	v := sm2Reduce(new(big.Int).Mul(u1, i))
	x3 := sm2Reduce(new(big.Int).Mul(r, r))
	x3 = sm2Reduce(x3.Sub(x3, j))
	x3 = sm2Reduce(x3.Sub(x3, sm2Reduce(new(big.Int).Lsh(v, 1))))
	y3 := sm2Reduce(new(big.Int).Mul(r, sm2Reduce(new(big.Int).Sub(v, x3))))
	y3 = sm2Reduce(y3.Sub(y3, sm2Reduce(new(big.Int).Lsh(sm2Reduce(new(big.Int).Mul(s1, j)), 1))))
	z3 := sm2Reduce(new(big.Int).Add(p1.z, p2.z))
	z3 = sm2Reduce(new(big.Int).Mul(z3, z3))
	z3 = sm2Reduce(z3.Sub(z3, z1z1))
	z3 = sm2Reduce(z3.Sub(z3, z2z2))
	z3 = sm2Reduce(new(big.Int).Mul(z3, h))
	return &sm2Point{x: x3, y: y3, z: z3}
}

// sm2Affine 把雅可比坐标换回仿射坐标。
func sm2Affine(point *sm2Point) (*big.Int, *big.Int) {
	if point.z.Sign() == 0 {
		return nil, nil
	}
	zInv := new(big.Int).ModInverse(point.z, sm2Prime)
	if zInv == nil {
		return nil, nil
	}
	zInv = sm2Reduce(zInv)
	zInv2 := sm2Reduce(new(big.Int).Mul(zInv, zInv))
	zInv3 := sm2Reduce(new(big.Int).Mul(zInv2, zInv))
	x := sm2Reduce(new(big.Int).Mul(point.x, zInv2))
	y := sm2Reduce(new(big.Int).Mul(point.y, zInv3))
	return x, y
}
