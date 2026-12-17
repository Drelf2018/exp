# hook

基于 logrus 的日志钩子集合。`New` 组装一个统一格式的 logger（logger 自身输出丢弃，全部靠钩子落地），包内提供控制台、按本地日期切分文件、钉钉机器人三个钩子，以及把日志事件渲染成钉钉 actionCard 的 `LoggerCard`。钉钉底层类型（`Bot`、`Msg`）来自 `github.com/Drelf2018/dingtalk`。

## 安装

```bash
go get github.com/Drelf2018/exp/hook
```

独立 module（`github.com/Drelf2018/exp/hook`），`go.mod` 声明 `go 1.18`，依赖 `logrus`、`nested-logrus-formatter`、`dingtalk`、`go-strip-markdown`。

## 快速开始

```go
package hook_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Drelf2018/exp/hook"
)

func TestReadmeQuickStart(t *testing.T) {
	// 先切到临时目录，避免 t.TempDir() 路径里的数字被 time.Format 当成日期占位符
	dir := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chdir(old); err != nil {
			t.Errorf("restore cwd: %v", err)
		}
	}()

	daily := hook.NewDailyFileHook(filepath.Join("2006-01-02", "app.log"))
	defer daily.Close()
	logger := hook.New(daily)

	logger.Info("服务启动")
	logger.WithField("port", 8080).Warn("端口被占用")

	b, err := os.ReadFile(filepath.Join(dir, time.Now().Format("2006-01-02"), "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "服务启动") {
		t.Fatalf("unexpected log file:\n%s", b)
	}
}
```

完整测试见 [hook/hook_test.go](hook/hook_test.go)。测试里先切到 `t.TempDir()`，实际项目把 layout 换成 `logs/2006-01-02/app.log` 即可。

两条日志都会追加写入 `logs/<日期>/app.log`。示例没有挂控制台钩子，所以不会打印到 stderr；需要控制台输出时自己加一个 `hook.ConsoleHook`（见下文「ConsoleHook」），每行形如 `时间 [LEVEL] [字段...] 消息`，例如（时间为运行时刻）：

```text
2026-11-08 00:15:03 [INFO] 服务启动
2026-11-08 00:15:03 [WARNING] [port:8080] 端口被占用
```

## New：组装 logger

```go
func New(hooks ...logrus.Hook) *logrus.Logger
```

返回普通的 `*logrus.Logger`，固定配置：

- `Out: io.Discard`：logrus 自身不输出字节，能看到的内容全部来自钩子；`Hooks` 已初始化，可以继续 `AddHook`。
- Formatter 为 nested-logrus-formatter：时间格式 `2006-01-02 15:04:05`、`NoColors: true`、`ShowFullLevel: true`（打印 `[WARNING]` 而非 `[WRN]`）、`CustomCallerFormatter` 返回空串。
- `ReportCaller: true`：每条 entry 带 `Caller`（卡片会用到 `Caller.File`），但行内不打印调用位置。
- `Level: logrus.TraceLevel`：所有等级都会进入钩子。

`hooks` 按参数顺序挂上。`New` **不自动挂** `ConsoleHook`：需要控制台输出时自己传一个，并放在其他钩子之后（原因见下一节）。Debug、Trace 是否打印也由传入的 `ConsoleHook` 等级决定。

## ConsoleHook：写 stderr

```go
type ConsoleHook []logrus.Level
```

`Levels()` 直接返回自身；`Fire` 用 `entry.Bytes()` 格式化 entry 后写入 `os.Stderr`。它绕过 `logger.Out`：`SetOutput` 改变不了控制台去向，而把 `Out` 换成非 Discard 目标会让同一条日志输出两遍。

`New` 不自动挂它，需要时自己传，并且**放在其他钩子之后**：没有控制台时（例如 `-H=windowsgui` 从资源管理器启动）`os.Stderr` 不可写，`Fire` 会返回错误；logrus 的 `LevelHooks.Fire` 遇到错误即中止，排在前面就会连累同一等级后面的文件、钉钉钩子。例如：

```go
logger := hook.New(
	daily,
	hook.ConsoleHook(logrus.AllLevels[:logrus.InfoLevel+1]),
)
```

这样 `Panic`～`Info` 会打印到 stderr，Debug、Trace 仍然只进文件钩子；想同时补上 Debug 与 Trace，把等级加在最后那个 `ConsoleHook` 里即可。

## DailyFileHook：按本地日期切文件

```go
type DailyFileHook struct {
	Layout string // 路径模板，例如 "logs/2006-01-02.log"
	// 其余字段未导出：互斥锁、文件句柄、文件日期、等级列表
}

func NewDailyFileHook(layout string, levels ...logrus.Level) *DailyFileHook
```

- 是否换文件只看 `IsSameDay(entry.Time, 当前文件日期)`，两边先换算到 `time.Local` 再比年月日；依据是日志事件时间，不是 `time.Now()`。
- 换文件时 `filePath := entry.Time.Format(d.Layout)`，所以 `Layout` 是完整路径模板而非文件名；随后 `os.MkdirAll(filepath.Dir(filePath), os.ModePerm)` 自动建目录，再以 `os.O_CREATE|os.O_WRONLY|os.O_APPEND`、权限 `os.ModePerm` 打开。
- 首次 `Fire` 时内部日期是零值，必然不同天，文件在第一条日志时创建；文件在切换日期或调用 `Close()` 时关闭。
- `levels` 为空表示全部等级；`Levels()` 直接返回传入切片；`Fire` 全程持锁，可被多个 logger 共享。
- `Close()` 关闭当前文件并把内部日期重置为零值；关闭后再次写入会重新打开。日志器本身不会自动关闭钩子，程序退出前应显式调用。`Layout` 始终是模板，不会被改写成实际路径。

```go
func TestReadmeDailyLevels(t *testing.T) {
	daily := hook.NewDailyFileHook("logs/2006-01-02/app.log", logrus.InfoLevel, logrus.ErrorLevel)
	defer daily.Close()
	logger := hook.New(daily)

	logger.Info("info")
	logger.Error("error")
}
```

`Layout` 整体按时间布局解释，路径里的普通数字也可能命中记号（目录名里的 `15` 会变成小时、`04` 会变成月份），目录名尽量避开纯数字。

## DingTalkHook：转发到钉钉群机器人

```go
type DingTalkHook struct {
	Bot *dingtalk.Bot                    // 钉钉机器人，Name/Token/Secret/Keywords 直接可用
	New func(*logrus.Entry) dingtalk.Msg // 自定义消息生成，为空时用 NewLoggerCard
}

func NewDingTalkHook(bot *dingtalk.Bot, levels ...logrus.Level) *DingTalkHook
```

`levels` 为空表示全部等级。`Fire` 只做三件事：判断这条日志要不要发、把日志转成消息、交给 `send` 异步发送。

### 转发规则：不写字段就是广播

`Fire` 先看 `entry.Context` 有没有 `hook.Skip` 标记，再看 `entry.Data[hook.DingTalkKey]`：

| 日志上的 `dingtalk` 字段 | 结果 |
| --- | --- |
| 没写 | 挂着的所有 `DingTalkHook` 都发（广播） |
| 等于自己的 `Bot.Name` | 只发给这个机器人 |
| 等于别的机器人名 | 谁都不发 |
| `entry.Context` 带 `hook.Skip` | 谁都不发 |

一个 logger 挂多个机器人时，想定向就带上字段：

```go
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
```

字段值按 `interface{}` 与 `Bot.Name` 字符串直接比较，写成数字之类不会匹配。想让某条日志谁也收不到，用 `hook.Skip`：

```go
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
```

`hook.Skip` 是现成的 `context.Context`；已经带着自己的 `ctx`（比如链路追踪）时用 `hook.WithSkip(ctx)` 包一层，别把原来的值丢掉。

### 异步发送与失败回灌

`Fire` 用 `go d.send(...)` 发送，不阻塞日志调用；代价是进程退出前没发完的消息会丢，包里也没提供 `Flush`。

发送失败时 `send` 写一条 `logger.WithContext(hook.Skip).Error(err)`。这条错误日志带着 `Skip` 标记回灌，`Fire` 见到标记就跳过，所以不会自己喂自己；标记放在 `entry.Context` 而不是 `entry.Data`，控制台和日志文件里不会多出 `dingtalk:...` 之类的字段。

### 默认消息与关键词

`New` 为空时用 `NewLoggerCard(entry)` 生成 actionCard，再处理关键词：卡片标题和正文都不含 `Keywords` 中任一关键词时，把 `Keywords[0]` 追加到 `Title` 的 `Footer`。追加落在 `CardLayout.Footer` 上，所以它出现在 JSON `title` 字符串末尾（紧接时间之后）；`Text.Footer` 在构造卡片时已复制，不受影响。

`Bot.ContainsAnyKeyword` 在 `Keywords` 为空时恒返回 true，此时什么都不会追加，也不会 panic。如果机器人在钉钉后台启用了“自定义关键词”安全设置，服务端会拒收这种不含关键词的消息，因此 `Keywords` 应与后台配置保持一致且非空。

### 自定义消息

```go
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
	if !ok || card.Text.Banner == "" {
		t.Fatalf("unexpected card: %#v", msg)
	}
}
```

`New` 必须返回非 nil 的 `dingtalk.Msg`（底层要调 `Type()`）；`Fire` 对 nil 做了兜底直接丢弃，但别依赖它。也可以返回别的实现，例如 `dingtalk.Markdown{...}`。

### 发送与错误处理

`send(logger, msg)`（不导出）发送消息，失败时写一条带 `hook.Skip` 标记的 `logger.Error`——`Fire` 见到标记会跳过，所以不会回环，控制台也不会多出标记字段。`WithError(logger, fs...)` 返回一个“打错误日志”的函数：内部先放入 `dingtalk` 与 `logrus.ErrorKey`，再依次合并绑定的 `fs` 和调用时的 `fields`（后者覆盖同名键），最后 `entry.Error(title)`——`title` 成为卡片首行，`err` 的内容成为正文。

`Error(out, fields...)` 先造一个只写 `out`、不挂 ConsoleHook 的新 logger，把钩子 `d` 挂上去，再返回 `WithError` 的结果，适合命令行工具：

```go
func TestReadmeErrorWriter(t *testing.T) {
	ding := hook.NewDingTalkHook(&dingtalk.Bot{Name: "deploy"})
	report := ding.Error(io.Discard)
	if report == nil {
		t.Fatal("Error returned nil")
	}
}
```

`Banner(url)`、`Button(text, url)` 分别返回设置头图、跳转按钮的 `logrus.Fields`，直接 `WithFields` 即可。

## CardLayout 与 LoggerCard

```go
type CardLayout struct {
	Banner  string // 头图
	Header  string // 首行
	Content string // 内容
	Footer  string // 页脚
}

type LoggerCard struct {
	Title       CardLayout `json:"title"`
	Text        CardLayout `json:"text"`
	SingleTitle string     `json:"singleTitle,omitempty"`
	SingleURL   string     `json:"singleURL,omitempty"`
}
```

`CardLayout.String()` 按 Banner、Header、Content、Footer 顺序拼接；`CardLayout` 实现了 `json.Marshaler`，`MarshalJSON` 返回 `String()` 的 JSON 字符串，所以 `LoggerCard` 序列化后 `title`/`text` 都是字符串，对应钉钉 actionCard 的字段。`LoggerCard.Type()` 返回 `dingtalk.MsgActionCard`。

`NewLoggerCard(entry *logrus.Entry) *LoggerCard` 的生成规则：

1. 首行 header：entry 有 `header` 字段时直接用它（不再加等级前缀）；否则是 `[LEVEL]` 拼接按序第一个存在的：`title`、非空的 `entry.Message`、`Caller` 的文件名，都没有就只留 `[LEVEL]`。消息本身就是卡片标题，所以普通日志只有首行和时间；一旦指定 `header` 或 `title`，消息就不再出现在卡片里。
2. `Title.Header = " " + header + "\n"`；`Title.Footer` 是 `2006-01-02 15:04:05` 格式的时间；`Title.Content` 只有带 `error` 时才有，是去掉 markdown 的错误文本。
3. `Text.Header = "###" + Title.Header + "\n"`（即 `### [LEVEL] 消息\n\n`）；`Text.Footer = "###### " + 时间`；`Text.Content` 只有带 `error` 时才有，是未去 markdown 的错误原文。
4. `banner` 变成 `![](url)` 放进 `Text.Banner`（在 `Text.Header` 之前）；`button`/`url` 分别填 `SingleTitle`/`SingleURL`。

一条带 `header`、`banner`、`button`、`url` 的 Info 日志，实际序列化结果（时间取自运行时）：

```json
{
  "title": " 构建成功\n2026-12-04 14:53:45",
  "text": "![](https://example.com/b.png)\n### 构建成功\n\n###### 2026-12-04 14:53:45",
  "singleTitle": "查看构建",
  "singleURL": "https://example.com/ci/42"
}
```

注意 `v1.2.3 已发布` 没进卡片：`header` 压住了消息，而正文只留给 `error`。现在没有字段能让“自定义首行”和消息同时出现。

普通日志的卡片就是首行加时间；带 `error` 时正文才有内容，首行仍是 `[ERROR] 消息`（同时有 `title` 时是 `[ERROR] title`，有 `header` 时直接用它）。例如 `" [ERROR] 部署失败\nexit status 1\n2026-11-08 00:16:18"`。

## 完整示例

```go
package hook_test

import (
	"errors"
	"os"
	"testing"

	"github.com/Drelf2018/dingtalk"
	"github.com/Drelf2018/exp/hook"
)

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
```

完整测试见 [hook/hook_test.go](hook/hook_test.go) 的 `TestReadmeDingTalk`。

## API

### 常量与变量

| 符号 | 值 | 说明 |
| --- | --- | --- |
| `DingTalkKey` | `"dingtalk"` | 指定目标机器人名称的字段键，不写即广播 |
| `Skip` | `context.Context` | 所有机器人跳过这条日志的上下文，传给 `logger.WithContext` |
| `BannerKey` | `"banner"` | 卡片头图链接的字段键 |
| `HeaderKey` | `"header"` | 卡片首行文本的字段键 |
| `TitleKey` | `"title"` | 无 header 时用于拼首行的标题字段键 |
| `ButtonKey` | `"button"` | 跳转按钮文本的字段键 |
| `URLKey` | `"url"` | 跳转按钮链接的字段键 |

### 函数

| 函数 | 说明 |
| --- | --- |
| `New(hooks ...logrus.Hook) *logrus.Logger` | 组装 logger：Out 丢弃、nested 格式、ReportCaller、Trace 级别，按顺序挂上 `hooks`（不自动挂 ConsoleHook） |
| `NewDailyFileHook(layout string, levels ...logrus.Level) *DailyFileHook` | 创建按本地日期切文件的钩子，levels 为空视为全部等级 |
| `NewDingTalkHook(bot *dingtalk.Bot, levels ...logrus.Level) *DingTalkHook` | 创建钉钉钩子，levels 为空视为全部等级 |
| `NewLoggerCard(entry *logrus.Entry) *LoggerCard` | 按日志事件生成钉钉 actionCard |
| `WithSkip(ctx context.Context) context.Context` | 给上下文加上“所有机器人跳过”的标记 |
| `Banner(url string) logrus.Fields` | 设置头图的字段集合 |
| `Button(text, url string) logrus.Fields` | 设置跳转按钮的字段集合 |
| `IsSameDay(t1, t2 time.Time) bool` | 判断两个时间在本地时区是否同一天 |

### 类型与方法

| 符号 | 说明 |
| --- | --- |
| `ConsoleHook []logrus.Level` | 控制台钩子，`Fire` 把 `entry.Bytes()` 写到 `os.Stderr`；需自行添加，建议放在其他钩子之后 |
| `DailyFileHook` | 按日切文件的钩子，导出字段只有 `Layout`；`Fire` 在日期变化时重开文件 |
| `(*DailyFileHook) Close() error` | 关闭当前日志文件并重置内部日期；之后写入会重新打开 |
| `DingTalkHook` | 钉钉钩子，导出字段 `Bot *dingtalk.Bot` 与 `New func(*logrus.Entry) dingtalk.Msg` |
| `SkipContextKey` | 上下文键类型，`WithSkip` 用它写入跳过标记 |
| `(*DingTalkHook) WithError(logger, fs ...logrus.Fields) func(title string, err error, fields ...logrus.Fields)` | 返回打印错误日志的函数 |
| `(*DingTalkHook) Error(out io.Writer, fields ...logrus.Fields) func(title string, err error, fields ...logrus.Fields)` | 用只写 `out` 的临时 logger 打印错误 |
| `CardLayout` | 卡片布局，字段 `Banner`/`Header`/`Content`/`Footer`；`String()` 顺序拼接，`MarshalJSON` 输出拼接后的 JSON 字符串 |
| `LoggerCard` | actionCard 消息，`Title`/`Text` 为 `CardLayout`，另有 `SingleTitle`/`SingleURL`；`Type()` 返回 `dingtalk.MsgActionCard` |

## 注意事项

- `TestReadmeDingTalk` 默认 `t.Skip`，需要真实 `Token`/`Secret`，只在手动设置环境变量时运行。
- 自己传 `hook.ConsoleHook(logrus.AllLevels[:level+1])` 时，`level` 超过 `TraceLevel`(6) 会切片越界 panic。
- ConsoleHook 固定写 `os.Stderr`，与 `logger.Out` 无关；改了 `Out` 会让日志出现两份。没有控制台时写 stderr 会返回错误，所以它要排在其它钩子之后。
- 钉钉开启了关键词校验时 `Bot.Keywords` 必须非空，否则卡片不会追加关键词，消息被服务端拒收。
- 每转发一条日志就发一次 HTTP 请求，量大时留意 `Bot.Limit`（每分钟限流）和 `Bot.Timeout`，或只用 `levels` 转发高等级日志。
- 钉钉消息是异步发送的（`go d.send`），进程退出（包括 `os.Exit` 和 `logrus.Fatal`）前没发完的消息会丢；包里没有 `Flush`，需要确定性的话自己包一层队列。
- 一个钩子的 `Fire` 返回错误会中止该等级后续钩子（logrus 的 `LevelHooks.Fire` 遇到错误即返回），错误打印在 stderr。
- `NewLoggerCard` 依赖 entry 的 `Time`、`Level`、`Caller`；`logger.WithFields(...)` 得到的 entry 还没写入过，直接传进去会拿到零值时间（`0001-01-01 00:00:00`）和 `[PANIC]` 首行。它主要给 `Fire` 里的 entry 用。
- 按日文件名由 `entry.Time.Format(Layout)` 直接得到，不会先转本地时区；logrus 写入的 `entry.Time` 本来就是本地时间，通常无差异。