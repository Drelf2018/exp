package hook_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Drelf2018/dingtalk"
	"github.com/Drelf2018/exp/hook"
	"github.com/sirupsen/logrus"
)

func chdirTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(old); err != nil {
			t.Errorf("restore cwd: %v", err)
		}
	})
	return dir
}

func TestReadmeQuickStart(t *testing.T) {
	dir := chdirTemp(t)
	daily := hook.NewDailyFileHook(filepath.Join("2006-01-02", "app.log"))
	defer daily.Close()
	logger := hook.New(daily)

	logger.Info("服务启动")
	logger.WithField("port", 8080).Warn("端口被占用")

	path := filepath.Join(dir, time.Now().Format("2006-01-02"), "app.log")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{"服务启动", "端口被占用", "port:8080"} {
		if !strings.Contains(got, want) {
			t.Fatalf("log file does not contain %q:\n%s", want, got)
		}
	}
}

func TestReadmeDingTalk(t *testing.T) {
	token := os.Getenv("DINGTALK_TOKEN")
	if token == "" {
		t.Skip("set DINGTALK_TOKEN to run the DingTalk example")
	}
	bot := &dingtalk.Bot{
		Name:     "deploy",
		Token:    token,
		Secret:   os.Getenv("DINGTALK_SECRET"),
		Keywords: []string{"部署"},
	}
	ding := hook.NewDingTalkHook(bot)
	logger := hook.New(ding)

	entry := logger.WithField(hook.DingTalkKey, "deploy")
	entry.Info("开始部署 v1.2.3")

	entry = entry.WithFields(hook.Banner("https://example.com/b.png")).
		WithFields(hook.Button("查看流水线", "https://example.com/ci/42")).
		WithFields(logrus.Fields{hook.HeaderKey: "构建成功"})
	entry.Info("v1.2.3 已发布")

	entry.Warn("请留意灰度比例")

	ding.WithError(logger)("部署失败", errors.New("exit status 1"))
}

// TestNewDoesNotAddConsoleHook 确认 New 不自动挂 ConsoleHook：没有控制台时它写 stderr 失败
// 会中止 logrus 同一等级的后续钩子，所以控制台输出由调用方自行决定是否添加、放在哪里。
func TestNewDoesNotAddConsoleHook(t *testing.T) {
	logger := hook.New()
	for level, hooks := range logger.Hooks {
		for _, h := range hooks {
			if _, ok := h.(hook.ConsoleHook); ok {
				t.Errorf("level %v: New should not add ConsoleHook", level)
			}
		}
	}
}

// TestConsoleHookLast 确认 ConsoleHook 放在其他钩子之后时，即使 stderr 不可写
// （-H=windowsgui 从资源管理器启动），文件钩子仍能收到 INFO 及以上日志。
func TestConsoleHookLast(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "closed-*")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = f
	defer func() { os.Stderr = old }()

	dir := chdirTemp(t)
	daily := hook.NewDailyFileHook(filepath.Join("2006-01-02", "app.log"))
	defer daily.Close()
	logger := hook.New(daily, hook.ConsoleHook(logrus.AllLevels[:logrus.InfoLevel+1]))
	logger.Info("info-msg")
	logger.Warn("warn-msg")
	logger.Error("error-msg")

	b, err := os.ReadFile(filepath.Join(dir, time.Now().Format("2006-01-02"), "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{"info-msg", "warn-msg", "error-msg"} {
		if !strings.Contains(got, want) {
			t.Errorf("daily file missing %q:\n%s", want, got)
		}
	}
}

func TestReadmeDailyLevels(t *testing.T) {
	dir := chdirTemp(t)
	daily := hook.NewDailyFileHook(filepath.Join("2006-01-02", "app.log"), logrus.InfoLevel, logrus.ErrorLevel)
	defer daily.Close()
	logger := hook.New(daily)

	logger.Debug("debug")
	logger.Info("info")
	logger.Error("error")

	b, err := os.ReadFile(filepath.Join(dir, time.Now().Format("2006-01-02"), "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if strings.Contains(got, "debug") {
		t.Fatalf("debug should be filtered out:\n%s", got)
	}
	if !strings.Contains(got, "info") || !strings.Contains(got, "error") {
		t.Fatalf("missing info/error:\n%s", got)
	}
}

func TestReadmeDingTalkRoute(t *testing.T) {
	ding := hook.NewDingTalkHook(&dingtalk.Bot{Name: "deploy"})
	ding.New = func(*logrus.Entry) dingtalk.Msg {
		t.Fatal("日志指定了别的机器人，不应转发")
		return nil
	}
	entry := logrus.NewEntry(logrus.New())
	entry.Level = logrus.InfoLevel
	entry.Data[hook.DingTalkKey] = "alert"
	if err := ding.Fire(entry); err != nil {
		t.Fatal(err)
	}
}

func TestReadmeCustomCard(t *testing.T) {
	ding := hook.NewDingTalkHook(&dingtalk.Bot{Name: "deploy"})
	ding.New = func(entry *logrus.Entry) dingtalk.Msg {
		card := hook.NewLoggerCard(entry)
		card.Text.Banner = "![](https://example.com/banner.png)\n"
		return card
	}

	entry := logrus.NewEntry(logrus.New())
	entry.Level = logrus.InfoLevel
	msg := ding.New(entry)
	card, ok := msg.(*hook.LoggerCard)
	if !ok {
		t.Fatalf("msg type = %T, want *hook.LoggerCard", msg)
	}
	if card.Text.Banner != "![](https://example.com/banner.png)\n" {
		t.Fatalf("banner = %q", card.Text.Banner)
	}
}

func newCardEntry(level logrus.Level, message string, data logrus.Fields) *logrus.Entry {
	entry := logrus.NewEntry(logrus.New())
	entry.Level = level
	entry.Message = message
	entry.Time = time.Date(2026, 12, 4, 14, 53, 45, 0, time.Local)
	for k, v := range data {
		entry.Data[k] = v
	}
	return entry
}

// TestNewLoggerCardHeader 固定首行的取值优先级
func TestNewLoggerCardHeader(t *testing.T) {
	cases := []struct {
		name    string
		message string
		data    logrus.Fields
		caller  *runtime.Frame
		header  string
		content string
	}{
		{
			name:    "消息就是首行",
			message: "服务启动",
			header:  " [ERROR] 服务启动\n",
		},
		{
			name:    "错误正文",
			message: "部署失败",
			data:    logrus.Fields{logrus.ErrorKey: errors.New("exit status 1")},
			header:  " [ERROR] 部署失败\n",
			content: "exit status 1",
		},
		{
			name:    "标题压过消息",
			message: "部署失败",
			data:    logrus.Fields{hook.TitleKey: "构建", logrus.ErrorKey: errors.New("exit status 1")},
			header:  " [ERROR] 构建\n",
			content: "exit status 1",
		},
		{
			name:    "自定义首行",
			message: "v1.2.3 已发布",
			data:    logrus.Fields{hook.HeaderKey: "构建成功"},
			header:  " 构建成功\n",
		},
		{
			name:   "调用位置兜底",
			caller: &runtime.Frame{File: "/app/deploy.go", Line: 42},
			header: " [ERROR] deploy.go\n",
		},
		{
			name:   "仅等级",
			header: " [ERROR]\n",
		},
	}
	for _, c := range cases {
		entry := newCardEntry(logrus.ErrorLevel, c.message, c.data)
		entry.Caller = c.caller
		card := hook.NewLoggerCard(entry)
		if card.Title.Header != c.header {
			t.Errorf("%s: header = %q, want %q", c.name, card.Title.Header, c.header)
		}
		if c.content == "" {
			if card.Title.Content != "" {
				t.Errorf("%s: content = %q, want empty", c.name, card.Title.Content)
			}
			continue
		}
		if !strings.Contains(card.Title.Content, c.content) {
			t.Errorf("%s: content = %q, want containing %q", c.name, card.Title.Content, c.content)
		}
	}
}

// TestNewLoggerCardLayout 打印几种典型日志渲染出来的卡片
func TestNewLoggerCardLayout(t *testing.T) {
	cases := []struct {
		name  string
		entry *logrus.Entry
	}{
		{"普通信息", newCardEntry(logrus.InfoLevel, "服务启动", nil)},
		{"带字段", newCardEntry(logrus.WarnLevel, "端口被占用", logrus.Fields{"port": 8080})},
		{
			"错误",
			newCardEntry(logrus.ErrorLevel, "部署失败", logrus.Fields{
				logrus.ErrorKey: errors.New("exit status 1"),
			}),
		},
		{
			"错误 + 标题",
			newCardEntry(logrus.ErrorLevel, "部署失败", logrus.Fields{
				hook.TitleKey:   "构建 v1.2.3",
				logrus.ErrorKey: errors.New("exit status 1"),
			}),
		},
		{
			"头图 + 按钮",
			newCardEntry(logrus.InfoLevel, "v1.2.3 已发布", logrus.Fields{
				hook.BannerKey: "https://example.com/b.png",
				hook.ButtonKey: "查看流水线",
				hook.URLKey:    "https://example.com/ci/42",
			}),
		},
	}
	for _, c := range cases {
		card := hook.NewLoggerCard(c.entry)
		b, err := json.Marshal(card)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s\n  title: %q\n  text:  %q\n  json:  %s", c.name, card.Title.String(), card.Text.String(), b)
	}
}

func TestReadmeErrorWriter(t *testing.T) {
	ding := hook.NewDingTalkHook(&dingtalk.Bot{Name: "deploy"})
	if report := ding.Error(io.Discard); report == nil {
		t.Fatal("Error returned nil")
	}
}
func TestReadmeSkip(t *testing.T) {
	ding := hook.NewDingTalkHook(&dingtalk.Bot{Name: "deploy"})
	ding.New = func(*logrus.Entry) dingtalk.Msg {
		t.Fatal("带 Skip 标记的日志不应转发")
		return nil
	}
	entry := logrus.NewEntry(logrus.New())
	entry.Level = logrus.InfoLevel
	entry.Context = hook.WithSkip(context.Background())
	if err := ding.Fire(entry); err != nil {
		t.Fatal(err)
	}
}
