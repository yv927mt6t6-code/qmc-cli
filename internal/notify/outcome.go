package notify

// Outcome 是一次通知发送的结果。
// 把「压根没发出去」与「发了但没成功」分开：渠道没配凭据时一个请求都没发，
// 不能记成发送失败；只有真的尝试过发送才算发送失败。
type Outcome int

const (
	// OutcomeSent 表示消息已发出并被渠道确认。
	OutcomeSent Outcome = iota
	// OutcomeNotConfigured 表示渠道的配置不可用（凭据没填或地址格式不对），
	// 本次一个请求都没发。具体缺哪一项由 CheckConfigured 给出。
	OutcomeNotConfigured
	// OutcomeFailed 表示尝试发送了但没成功。
	OutcomeFailed
)

// String 返回结果的中文说明，给日志与提示用。
func (o Outcome) String() string {
	switch o {
	case OutcomeSent:
		return "已发送"
	case OutcomeNotConfigured:
		return "未发送（配置不可用）"
	default:
		return "发送失败"
	}
}
