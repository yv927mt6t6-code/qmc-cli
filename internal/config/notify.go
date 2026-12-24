package config

import (
	"fmt"
	"strings"
)

// 通知渠道的取值：NOTIFY_CHANNEL 只能填这几个之一。
// 渠道名在 config 里定义一处，internal/notify 按名字分发，别处不要另抄一份。
const (
	ChannelTelegram = "telegram"
	ChannelFeishu   = "feishu"
	ChannelDingTalk = "dingtalk"
)

// NotifyChannels 是全部可选的通知渠道，顺序固定（展示与报错都按它来）。
var NotifyChannels = []string{ChannelTelegram, ChannelFeishu, ChannelDingTalk}

// NormalizeNotifyChannel 把配置值规整成规范的渠道名；不合法时返回错误。
// 错误里不回显用户填的值：万一有人把 webhook 粘到了这一项里，别让它进日志。
func NormalizeNotifyChannel(value string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	if trimmed == "" {
		return DefaultNotifyChannel, nil
	}
	for _, name := range NotifyChannels {
		if trimmed == name {
			return name, nil
		}
	}
	return "", fmt.Errorf("NOTIFY_CHANNEL 只能是 %s 之一", strings.Join(NotifyChannels, " / "))
}
