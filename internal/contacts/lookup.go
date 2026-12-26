package contacts

import "strings"

// LookupPhoneMissHint 是按手机号精确反查没命中时给调用方的提示。
// CLI 与 MCP 共用这一句，别处不要再另写一份。
const LookupPhoneMissHint = "未找到该手机号对应的联系人"

// LookupPhoneMatchKind 是精确反查的命中方式，写进 payload 的 matchKind，
// 让消费方一眼区分「精确反查」与「模糊搜索」。
const LookupPhoneMatchKind = "phone-exact"

// LookupPhone 按完整手机号精确反查联系人。
//
// 匹配规则只有全等：入参与库里的号码都先去掉首尾空白再比较，
// 不做包含匹配、不做前缀匹配、也不做去横杠之类的归一化。
// 号码的打码写法（138****0000）视为同一个号码的展示形式，
// 同样按全等比较 —— 它不会放宽成模糊匹配，片段仍然命不中。
// 库里没有手机号的联系人不会被反查到：反查只认本地已有的号码。
func (s *Snapshot) LookupPhone(phone string) []Person {
	needle := strings.TrimSpace(phone)
	result := []Person{}
	if needle == "" {
		return result
	}
	for _, person := range s.People {
		stored := strings.TrimSpace(person.PhoneNumber)
		if stored == "" {
			continue
		}
		if stored == needle || MaskPhone(stored) == needle {
			result = append(result, person)
		}
	}
	return result
}
