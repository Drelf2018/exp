package hook_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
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
	logger := hook.New(logrus.InfoLevel, daily)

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
	logger := hook.New(logrus.InfoLevel, ding)

	entry := ding.Bind(logger)
	entry.Info("开始部署 v1.2.3")

	entry = entry.WithFields(hook.Banner("https://example.com/b.png")).
		WithFields(hook.Button("查看流水线", "https://example.com/ci/42")).
		WithFields(logrus.Fields{hook.HeaderKey: "构建成功"})
	entry.Info("v1.2.3 已发布")

	entry.WithFields(hook.Sync).Warn("请留意灰度比例")

	ding.WithError(logger)("部署失败", errors.New("exit status 1"))
}
func TestReadmeDailyLevels(t *testing.T) {
	dir := chdirTemp(t)
	daily := hook.NewDailyFileHook(filepath.Join("2006-01-02", "app.log"), logrus.InfoLevel, logrus.ErrorLevel)
	defer daily.Close()
	logger := hook.New(logrus.InfoLevel, daily)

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

func TestReadmeDingTalkBind(t *testing.T) {
	bot := &dingtalk.Bot{Name: "deploy", Keywords: []string{"部署"}}
	ding := hook.NewDingTalkHook(bot)
	logger := hook.New(logrus.InfoLevel, ding)
	entry := ding.Bind(logger)
	if got := entry.Data[hook.DingTalkKey]; got != "deploy" {
		t.Fatalf("dingtalk field = %v, want deploy", got)
	}
}

func TestReadmeCustomCard(t *testing.T) {
	ding := hook.NewDingTalkHook(&dingtalk.Bot{Name: "deploy"})
	ding.New = func(entry *logrus.Entry) (dingtalk.Msg, error) {
		card := hook.NewLoggerCard(entry)
		card.Text.Banner = "![](https://example.com/banner.png)\n"
		return card, nil
	}

	entry := logrus.NewEntry(logrus.New())
	entry.Level = logrus.InfoLevel
	msg, err := ding.New(entry)
	if err != nil {
		t.Fatal(err)
	}
	card, ok := msg.(*hook.LoggerCard)
	if !ok {
		t.Fatalf("msg type = %T, want *hook.LoggerCard", msg)
	}
	if card.Text.Banner != "![](https://example.com/banner.png)\n" {
		t.Fatalf("banner = %q", card.Text.Banner)
	}
}

func TestReadmeErrorWriter(t *testing.T) {
	ding := hook.NewDingTalkHook(&dingtalk.Bot{Name: "deploy"})
	if report := ding.Error(io.Discard); report == nil {
		t.Fatal("Error returned nil")
	}
}
func TestReadmeSync(t *testing.T) {
	if hook.Sync[hook.SyncKey] != true {
		t.Fatalf("Sync = %v", hook.Sync)
	}
}
