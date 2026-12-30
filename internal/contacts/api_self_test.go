package contacts

import "testing"

func TestFindSelfByPhoneIsExactAndUnique(t *testing.T) {
	people := []Contact{
		{ContactID: "1101", UserName: "张三", PhoneNumber: "13800000000"},
		{ContactID: "1102", UserName: "李四", PhoneNumber: "13800000001"},
	}
	self, ok := FindSelfByPhone(people, "13800000000")
	if !ok || self.UserID != "1101" || self.UserName != "张三" {
		t.Fatalf("应唯一命中：%+v %v", self, ok)
	}
	if _, ok := FindSelfByPhone(people, " 13800000000 "); !ok {
		t.Fatalf("号码两端空白应忽略")
	}
	if _, ok := FindSelfByPhone(people, "138"); ok {
		t.Fatalf("不认部分号码")
	}
	if _, ok := FindSelfByPhone(people, "138****0000"); ok {
		t.Fatalf("不认打码写法")
	}
	if _, ok := FindSelfByPhone(people, ""); ok {
		t.Fatalf("空号码不能猜")
	}
	duplicate := append(append([]Contact{}, people...), Contact{ContactID: "1103", PhoneNumber: "13800000000", UserName: "王五"})
	if _, ok := FindSelfByPhone(duplicate, "13800000000"); ok {
		t.Fatalf("多个候选不能猜")
	}
	if self, ok := FindSelfByPhone(people, "13800000001"); !ok || self.UserID != "1102" {
		t.Fatalf("应命中另一人：%+v %v", self, ok)
	}
}
