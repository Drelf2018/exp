package hook

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Drelf2018/dingtalk"
	nested "github.com/antonfisher/nested-logrus-formatter"
	"github.com/sirupsen/logrus"
	stripmd "github.com/writeas/go-strip-markdown"
)

// SkipContextKey 所有机器人跳过这条日志的上下文键
type SkipContextKey struct{}

// WithSkip 创建所有机器人跳过这条日志的上下文
func WithSkip(ctx context.Context) context.Context {
	return context.WithValue(ctx, SkipContextKey{}, true)
}

// Skip 所有机器人跳过这条日志的上下文
var Skip = WithSkip(context.Background())

const (
	// DingTalkKey 指定发送消息机器人名称的键
	DingTalkKey string = "dingtalk"

	// BannerKey 设置日志消息头图的键，值为头图链接
	BannerKey string = "banner"

	// HeaderKey 设置日志消息头部的键
	HeaderKey string = "header"

	// TitleKey 设置日志消息标题的键
	TitleKey string = "title"

	// ButtonKey 设置日志消息跳转按钮文本的键
	ButtonKey string = "button"

	// URLKey 设置日志消息跳转按钮的键，值为跳转链接
	URLKey string = "url"
)

// Banner 设置日志消息头图
func Banner(url string) logrus.Fields {
	return logrus.Fields{BannerKey: url}
}

// Button 设置日志消息跳转按钮
func Button(text, url string) logrus.Fields {
	return logrus.Fields{ButtonKey: text, URLKey: url}
}

// CardLayout 日志卡片布局
type CardLayout struct {
	Banner  string // 头图
	Header  string // 首行
	Content string // 内容
	Footer  string // 页脚
}

func (d CardLayout) String() string {
	return d.Banner + d.Header + d.Content + d.Footer
}

func (d CardLayout) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.String())
}

var _ json.Marshaler = CardLayout{}

// LoggerCard 日志类型消息
type LoggerCard struct {
	Title       CardLayout `json:"title"`
	Text        CardLayout `json:"text"`
	SingleTitle string     `json:"singleTitle,omitempty"`
	SingleURL   string     `json:"singleURL,omitempty"`
}

func (LoggerCard) Type() dingtalk.MsgType {
	return dingtalk.MsgActionCard
}

var _ dingtalk.Msg = LoggerCard{}

// NewLoggerCard 新建日志类型消息
func NewLoggerCard(entry *logrus.Entry) *LoggerCard {
	header, exists := entry.Data[HeaderKey]
	if !exists {
		level := "[" + strings.ToUpper(entry.Level.String()) + "]"
		if value, ok := entry.Data[TitleKey]; ok {
			header = level + " " + fmt.Sprint(value)
		} else if entry.Message != "" {
			header = level + " " + entry.Message
		} else if entry.Caller != nil {
			header = level + " " + filepath.Base(entry.Caller.File)
		} else {
			header = level
		}
	}
	card := &LoggerCard{
		Title: CardLayout{
			Header: fmt.Sprintf(" %s\n", header),
			Footer: entry.Time.Format("2006-01-02 15:04:05"),
		},
	}
	card.Text.Header = "###" + card.Title.Header + "\n"
	card.Text.Footer = "###### " + card.Title.Footer
	if err, ok := entry.Data[logrus.ErrorKey]; ok {
		message := fmt.Sprint(err)
		if content := stripmd.Strip(message); content != "" {
			card.Title.Content = content + "\n"
		}
		card.Text.Content = message + "\n\n"
	}
	if banner, exists := entry.Data[BannerKey]; exists {
		card.Text.Banner = fmt.Sprintf("![](%s)\n\n", banner)
	}
	if button, exists := entry.Data[ButtonKey]; exists {
		card.SingleTitle = fmt.Sprint(button)
	}
	if url, exists := entry.Data[URLKey]; exists {
		card.SingleURL = fmt.Sprint(url)
	}
	return card
}

// DingTalkHook 钉钉机器人钩子
type DingTalkHook struct {
	// 钉钉机器人
	Bot *dingtalk.Bot

	// 根据日志事件生成钉钉消息，值为空时使用内置日志类型消息生成函数
	New func(*logrus.Entry) dingtalk.Msg

	// 日志等级，为空时视为全部等级
	levels []logrus.Level
}

func (d *DingTalkHook) Levels() []logrus.Level {
	if len(d.levels) != 0 {
		return d.levels
	}
	return logrus.AllLevels
}

// match 判断日志事件是否该由本机器人转发。
//
// 没写 DingTalkKey 视作广播，写了自己的名称才定向，写了别的名称就不转发。
// 转发失败产生的日志会携带 SkipContextKey 标记，所有机器人都不再转发，避免回环。
func (d *DingTalkHook) match(entry *logrus.Entry) bool {
	if entry.Context != nil && entry.Context.Value(SkipContextKey{}) != nil {
		return false
	}
	name, ok := entry.Data[DingTalkKey]
	return !ok || name == d.Bot.Name
}

// toMsg 将日志转成钉钉消息
func (d *DingTalkHook) toMsg(e *logrus.Entry) dingtalk.Msg {
	if d.New != nil {
		return d.New(e)
	}
	card := NewLoggerCard(e)
	if !d.Bot.ContainsAnyKeyword(card.Title.String()) && !d.Bot.ContainsAnyKeyword(card.Text.String()) {
		card.Title.Footer += d.Bot.Keywords[0]
	}
	return card
}

// send 发送钉钉消息，发送失败时会将错误写入日志
func (d *DingTalkHook) send(logger *logrus.Logger, msg dingtalk.Msg) {
	if msg == nil {
		return
	}
	if err := d.Bot.Send(msg); err != nil {
		logger.WithContext(Skip).Error(err)
	}
}

// Fire 触发日志转发，未指定机器人或指定的机器人与自身名称相同时转发
func (d *DingTalkHook) Fire(entry *logrus.Entry) error {
	if d.match(entry) {
		go d.send(entry.Logger, d.toMsg(entry))
	}
	return nil
}

var _ logrus.Hook = (*DingTalkHook)(nil)

// WithError 用于打印错误
func (d *DingTalkHook) WithError(logger *logrus.Logger, fs ...logrus.Fields) func(title string, err error, fields ...logrus.Fields) {
	return func(title string, err error, fields ...logrus.Fields) {
		entry := logger.WithFields(logrus.Fields{DingTalkKey: d.Bot.Name, logrus.ErrorKey: err})
		for _, field := range append(fs, fields...) {
			entry = entry.WithFields(field)
		}
		entry.Error(title)
	}
}

// Error 创建空白日志用于打印错误
func (d *DingTalkHook) Error(out io.Writer, fields ...logrus.Fields) func(title string, err error, fields ...logrus.Fields) {
	logger := &logrus.Logger{
		Out:   out,
		Hooks: make(logrus.LevelHooks),
		Formatter: &nested.Formatter{
			TimestampFormat:       "2006-01-02 15:04:05",
			NoColors:              true,
			ShowFullLevel:         true,
			CustomCallerFormatter: func(*runtime.Frame) string { return "" },
		},
		ReportCaller: true,
		Level:        logrus.TraceLevel,
	}
	logger.AddHook(d)
	return d.WithError(logger, fields...)
}

// NewDingTalkHook 创建钉钉机器人钩子，日志等级为空时视为全部等级
func NewDingTalkHook(bot *dingtalk.Bot, levels ...logrus.Level) *DingTalkHook {
	return &DingTalkHook{Bot: bot, levels: levels}
}
