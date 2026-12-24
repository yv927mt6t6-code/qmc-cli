package notify

import (
	"fmt"
	"strings"
)

// MessageLine 是结构化通知里的一行：label 是「🕐 签到时刻」这类前缀，
// value 是行尾的内容。Telegram 渲染成 HTML，飞书与钉钉渲染成纯文本。
type MessageLine struct {
	Label string
	Value string
}

// Message 是结构化的通知内容：一个标题 + 若干行（含今日记录的原始行）。
// 渲染方式由各渠道自己决定，业务代码不再关心 HTML。
type Message struct {
	Title string
	Lines []MessageLine
	Notes []string
}

// RenderTelegram 把结构化内容渲染成现有的 Telegram HTML。
func RenderTelegram(message Message) string {
	parts := []string{fmt.Sprintf("<b>%s</b>", escapeHTML(message.Title))}
	for _, line := range message.Lines {
		parts = append(parts, fmt.Sprintf("%s %s", line.Label, escapeHTML(line.Value)))
	}
	for _, note := range message.Notes {
		parts = append(parts, note)
	}
	return strings.Join(parts, "\n")
}

// RenderPlain 把结构化内容渲染成飞书与钉钉用的纯文本：没有标签，也没有 markdown。
func RenderPlain(message Message) string {
	parts := []string{message.Title}
	for _, line := range message.Lines {
		parts = append(parts, fmt.Sprintf("%s %s", line.Label, line.Value))
	}
	for _, note := range message.Notes {
		parts = append(parts, note)
	}
	return strings.Join(parts, "\n")
}
