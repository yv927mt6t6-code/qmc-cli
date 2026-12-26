package contacts

import "testing"

// 精确反查：给完整的手机号就命中唯一的那个人。
func TestLookupPhoneExactHit(t *testing.T) {
	snapshot, _ := loadFixture(t)
	people := snapshot.LookupPhone("13900000003")
	if len(people) != 1 {
		t.Fatalf("完整手机号该命中 1 人：%v", people)
	}
	if people[0].ContactID != "u-3" || people[0].UserName != "王五" {
		t.Fatalf("命中的该是王五：%+v", people[0])
	}
}

// 首尾空白不算号码的一部分：去掉之后照样全等命中。
func TestLookupPhoneTrimsSurroundingSpace(t *testing.T) {
	snapshot, _ := loadFixture(t)
	people := snapshot.LookupPhone("  13800000001\t")
	if len(people) != 1 || people[0].ContactID != "u-1" {
		t.Fatalf("去掉首尾空白后该命中张三：%v", people)
	}
}

// 精确性是这条功能的核心：片段、前缀、少一位、多一位都不能命中。
func TestLookupPhoneRejectsFragments(t *testing.T) {
	snapshot, _ := loadFixture(t)
	for _, needle := range []string{
		"1390000000",   // 少最后一位
		"139000000033", // 多一位
		"1390000",      // 只有前缀
		"3900000003",   // 只有后缀
		"139000000030", // 中间插一位
	} {
		if people := snapshot.LookupPhone(needle); len(people) != 0 {
			t.Errorf("%q 只是片段，不该命中：%v", needle, people)
		}
	}
}

// 库里没有这个号码：返回空列表，不报错。
func TestLookupPhoneMissReturnsEmpty(t *testing.T) {
	snapshot, _ := loadFixture(t)
	if people := snapshot.LookupPhone("13700000000"); len(people) != 0 {
		t.Fatalf("库外号码不该命中：%v", people)
	}
	if people := snapshot.LookupPhone("   "); len(people) != 0 {
		t.Fatalf("空白号码不该命中：%v", people)
	}
}

// 打码写法是同一个号码的展示形式，按全等接受；它不放宽成模糊匹配。
func TestLookupPhoneAcceptsMaskedFormOnly(t *testing.T) {
	snapshot, _ := loadFixture(t)
	people := snapshot.LookupPhone("139****0003")
	if len(people) != 1 || people[0].ContactID != "u-3" {
		t.Fatalf("打码写法该命中同一个人：%v", people)
	}
	if people := snapshot.LookupPhone("139****"); len(people) != 0 {
		t.Fatalf("半截打码不该命中：%v", people)
	}
}
