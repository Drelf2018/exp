# fangtang

对方糖（Server酱³）推送服务的 Go 封装。用 SendKey 把标题与 Markdown 正文推送到微信、企业微信、钉钉、飞书、Bark 等十个通道，并在发送后按需轮询这条推送的投递状态。HTTP 请求与 JSON 解包由 `github.com/Drelf2018/req` 完成。

## 安装

```bash
go get github.com/Drelf2018/exp/fangtang
```

该子包是独立 module（`github.com/Drelf2018/exp/fangtang`），`go.mod` 声明 `go 1.18`。

## 快速开始

```go
package fangtang_test

import (
	"os"
	"testing"

	"github.com/Drelf2018/exp/fangtang"
)

func TestReadmeQuickStart(t *testing.T) {
	sendkey := os.Getenv("FANGTANG_SENDKEY")
	if sendkey == "" {
		t.Skip("set FANGTANG_SENDKEY to run the send example")
	}
	// SendKey 在方糖控制台获取；以 sctp 开头的密钥会走另一套域名
	ft := fangtang.FangTang(sendkey)

	ctx, err := ft.Send("部署完成", "**api** 服务已重启", fangtang.WeChat, fangtang.WeChatWorkBot)
	if err != nil {
		t.Fatal(err)
	}

	<-ctx.Done() // 第一次调用 Done 才启动状态轮询
	if err := ctx.Err(); err != nil {
		t.Fatal(err)
	}

	push := ctx.Value(fangtang.Key{}).(fangtang.PushResponse)
	t.Log(push.Data.Title)
}
```

完整测试见 [fangtang/fangtang_test.go](fangtang/fangtang_test.go)。

`Send` 只负责「发出去」：消息发送成功后立即返回一个 context，真正的投递状态要等 `Done()` 关闭后才可读取。

## 发送消息

### Send 与 SendWithContext

| 方法 | 说明 |
| --- | --- |
| `func (f FangTang) Send(title, desp string, channel ...Channel) (context.Context, error)` | 以 `context.Background()` 调用 `SendWithContext` |
| `func (f FangTang) SendWithContext(ctx context.Context, title, desp string, channel ...Channel) (context.Context, error)` | 携带父 context 发送，返回的 context 用于取推送结果 |

两者内部都调用 `PostSend`，把标题、正文和通道拼成 `Send` 请求体 POST 到方糖。`PostSend` 只设置 `SendKey`、`Title`、`Desp` 和 `Channel`，`Tags`、`Short`、`Noip`、`Openid` 保持零值。发送失败（网络错误、HTTP 状态不在 `2xx` 范围内、响应 `code != 0`、`data.errno != 0`）时返回 `nil` context 与非空 error。

```go
func TestReadmeSendWithContext(t *testing.T) {
	sendkey := os.Getenv("FANGTANG_SENDKEY")
	if sendkey == "" {
		t.Skip("set FANGTANG_SENDKEY to run the send example")
	}
	ctx, err := fangtang.FangTang(sendkey).SendWithContext(
		context.Background(),
		"构建结果",
		"分支 main 构建**成功**\n\n- 用时 42s\n- 产物已上传",
		fangtang.WeChat,
	)
	if err != nil {
		t.Fatal(err)
	}
	<-ctx.Done()
}
```

`desp` 支持 Markdown。源码注释标注 `title` 最大长度为 32 个字符。

### 通道 Channel

`Channel` 是 `string` 别名，已内置十个常量：

| 常量 | 值 | 含义 |
| --- | --- | --- |
| `Test` | `"0"` | 测试号 |
| `WeChatWorkBot` | `"1"` | 企业微信群机器人 |
| `DingTalkBot` | `"2"` | 钉钉群机器人 |
| `LarkBot` | `"3"` | 飞书群机器人 |
| `Bark` | `"8"` | Bark iOS |
| `WeChat` | `"9"` | 方糖服务号 |
| `PushDeer` | `"18"` | PushDeer |
| `WeChatWork` | `"66"` | 企业微信应用消息 |
| `Webhook` | `"88"` | 自定义 Webhook |
| `Android` | `"98"` | 官方 Android 版·β |

变参中的多个通道会用竖线 `|` 连接成一个 `channel` 字段：

```go
func TestReadmeChannel(t *testing.T) {
	sendkey := os.Getenv("FANGTANG_SENDKEY")
	if sendkey == "" {
		t.Skip("set FANGTANG_SENDKEY to run the channel example")
	}
	ft := fangtang.FangTang(sendkey)
	// 请求体中的 channel 为 "9|66"
	ctx, err := ft.Send("标题", "内容", fangtang.WeChat, fangtang.WeChatWork)
	if err != nil {
		t.Fatal(err)
	}
	<-ctx.Done()
}
```

不传通道时，请求体里不会出现 `channel` 字段（该字段带 `omitempty`）；只传一个时就是该常量的值本身。

### 自己构造 Send 以使用更多字段

`Send` 是导出的结构体，实现了 `req.API`，可以配合 `req.Result` 直接使用，从而设置 `SendWithContext` 没有暴露的字段。

| 字段 | 类型 | tag | 说明 |
| --- | --- | --- | --- |
| `SendKey` | `string` | 无 | 发送密钥，只用于拼接 URL，不进入请求体 |
| `Title` | `string` | `req:"body"` | 消息标题，源码注释标注最大长度 32 |
| `Desp` | `string` | `req:"body"` | 消息内容，支持 Markdown |
| `Tags` | `string` | `req:"body,omitempty"` | 标签，多个值用竖线分隔 |
| `Short` | `string` | `req:"body,omitempty"` | 消息卡片内容，源码注释标注最大长度 64，不指定时自动从 `desp` 截取生成 |
| `Noip` | `int` | `req:"body,omitempty"` | 为 1 时隐藏调用 IP，不填则显示 |
| `Channel` | `Channel` | `req:"body,omitempty"` | 指定本次推送使用的通道 |
| `Openid` | `string` | `req:"body,omitempty"` | 抄送消息的 openid |

`Send` 内嵌 `req.PostJSON`，请求方法为 POST；请求体 JSON 的键由 `req` 把字段名转成 snake_case 得到，最终是 `title`、`desp`、`tags`、`short`、`noip`、`channel`、`openid`。`Title`、`Desp` 没有 `omitempty`，即使为空字符串也会出现在请求体中。

```go
func TestReadmeRawAPI(t *testing.T) {
	sendkey := os.Getenv("FANGTANG_SENDKEY")
	if sendkey == "" {
		t.Skip("set FANGTANG_SENDKEY to run the raw API example")
	}
	api := &fangtang.Send{
		SendKey: sendkey,
		Title:   "磁盘告警",
		Desp:    "/data 使用率 **92%**",
		Tags:    "服务器|告警",
		Short:   "磁盘告警",
		Noip:    1,
		Channel: fangtang.WeChat,
	}
	resp, err := req.Result[fangtang.SendResponse](api)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println(resp.Data.PushID, resp.Data.ReadKey)
}
```

### URL 选择规则

`Send.RawURL()` 根据 SendKey 的前四个字节决定地址：

| 条件 | URL |
| --- | --- |
| SendKey 前四个字符是 `sctp` | `https://<sendkey>.push.ft07.com/send` |
| 其他 | `https://sctapi.ftqq.com/<sendkey>.send` |

判断是区分大小写的字符串比较，`SCTP...` 不会命中第一分支。

## 查询推送状态

### 惰性轮询：Send 返回的 context

`Send` / `SendWithContext` 返回的 context 是一个内部实现（`*pushCtx`），行为如下：

- 发送接口返回后立刻可用，此时还没有查询过状态。
- 第一次调用 `Done()` 才启动后台 goroutine；之后再调用 `Done()` 返回同一个 channel（内部用 `sync.Once` 保证只启动一次）。
- goroutine 内用 `context.WithTimeout(父ctx, 10*time.Second)` 限制总时长，并以 `time.NewTicker(time.Second)` 每秒查询一次，因此第一次查询发生在 1 秒后。
- 每轮调用 `req.ResultWithContext[PushResponse]` 请求 `Push` 接口，再调用 `PushResponse.Status()`；仅当查询无错误且 `PushStatus.ErrCode == 0` 时结束。否则继续轮询，直到 10 秒超时或父 context 结束。
- goroutine 结束时关闭 `Done()` 返回的 channel。

结束后：

```go
<-ctx.Done()
err := ctx.Err()                                // 成功为 nil，否则为轮询错误
push := ctx.Value(fangtang.Key{}).(fangtang.PushResponse)
```

几个容易忽略的点：

- `ctx.Value(fangtang.Key{})` 返回的是值类型 `PushResponse`（不是指针），断言写成 `.(fangtang.PushResponse)`。
- 不调用 `Done()` 就不会发任何状态查询，`Value` 返回零值 `PushResponse`，`Err()` 返回 `nil`。
- `Err()` 返回的是轮询结果，而不是父 context 的 `Err()`；父 context 被取消时，轮询会尽快结束并把该错误记下来。
- `Deadline()` 直接透传父 context，内部的 10 秒上限不体现在 `Deadline()` 上。
- 轮询用的 Push 请求只带 `PushID` 与 `ReadKey`，它们来自发送响应的 `data.pushid` / `data.readkey`。

带父 context 的例子：

```go
func TestReadmeParentContext(t *testing.T) {
	sendkey := os.Getenv("FANGTANG_SENDKEY")
	if sendkey == "" {
		t.Skip("set FANGTANG_SENDKEY to run the context example")
	}
	base, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ctx, err := fangtang.FangTang(sendkey).SendWithContext(base, "标题", "内容", fangtang.WeChat)
	if err != nil {
		t.Fatal(err)
	}
	<-ctx.Done()
	if err := ctx.Err(); err != nil {
		t.Fatal(err)
	}
}
```

### 手动查询：Push

`Push` 实现 `req.API`，固定 GET `https://sctapi.ftqq.com/push`，参数为 `id` 与 `readkey`：

```go
func TestReadmePushStatus(t *testing.T) {
	sendkey := os.Getenv("FANGTANG_SENDKEY")
	if sendkey == "" {
		t.Skip("set FANGTANG_SENDKEY to run the status example")
	}
	sendResp, err := fangtang.PostSend(context.Background(), sendkey, "标题", "内容")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := req.Result[fangtang.PushResponse](fangtang.Push{
		PushID:  sendResp.Data.PushID,
		ReadKey: sendResp.Data.ReadKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	status, err := resp.Status()
	if err != nil {
		t.Fatal(err)
	}
	if status.ErrCode != 0 {
		t.Fatalf("unexpected status: %+v", status)
	}
}
```

注意查询地址固定为 `sctapi.ftqq.com/push`；`Push` 只携带 `PushID` / `ReadKey`，没有 SendKey。SC3 文档只给出 `push.ft07.com` 的发送接口，未说明该查询端点是否同样适用于 sctp 发送返回的 pushid/readkey。

## 响应与错误

### SendResponse

对应发送接口的响应体：

| JSON 键 | Go 字段 | 说明 |
| --- | --- | --- |
| `code` | `Code int` | 0 表示成功 |
| `message` | `Message string` | 服务端消息 |
| `data.errno` | `Data.Errno int` | 推送阶段的错误码 |
| `data.error` | `Data.Error string` | 推送阶段的错误信息 |
| `data.pushid` | `Data.PushID`（内嵌 `Push`） | 推送 ID |
| `data.readkey` | `Data.ReadKey`（内嵌 `Push`） | 查询密钥 |

`Data` 内嵌了 `Push` 结构体，所以 `resp.Data.PushID` 与 `resp.Data.Push.PushID` 等价。

`SendResponse.Unwrap()` 在 `Code != 0` 时返回 `fmt.Errorf("fangtang: failed to send: %s (%d)", Message, Code)`。`req.ResultWithContext` 会自动调用 `Unwrap`，所以 `PostSend` 在这种情况下同时返回已解析的响应和这个 error，调用方仍可读取 `Message`、`Data` 排查原因。

### PushResponse

对应查询接口的响应体：

| JSON 键 | Go 字段 | 说明 |
| --- | --- | --- |
| `code` | `Code int` | 0 表示查询成功 |
| `message` | `Message string` | 服务端消息 |
| `data.id` | `Data.ID int` | 推送序号 |
| `data.uid` | `Data.UID string` | 用户标识 |
| `data.title` | `Data.Title string` | 标题 |
| `data.desp` | `Data.Desp string` | 正文 |
| `data.encoded` | `Data.Encoded any` | 原样保留的附加数据 |
| `data.readkey` | `Data.ReadKey string` | 查询密钥 |
| `data.wxstatus` | `Data.WXStatus json.RawMessage` | 通道投递状态，见下 |
| `data.ip` | `Data.IP string` | 调用方 IP |
| `data.created_at` | `Data.CreatedAt time.Time` | 创建时间 |
| `data.updated_at` | `Data.UpdatedAt time.Time` | 更新时间 |

`PushResponse.Unwrap()` 在 `Code != 0` 时返回 `fmt.Errorf("fangtang: failed to push: %s (%d)", Message, Code)`。

### Status()

`func (r PushResponse) Status() (PushStatus, error)` 解析 `data.wxstatus`：

```go
type PushStatus struct {
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
}
```

它先把 `wxstatus` 当成 JSON 字符串解出，再把字符串内容当成 JSON 对象解成 `PushStatus`，即要求两层编码。任一步失败都会返回包装后的错误（`fangtang: failed to unmarshal raw wxstatus: ...` 或 `fangtang: failed to unmarshal wxstatus: ...`），原样返回零值 `PushStatus`。

```go
func TestReadmeStatus(t *testing.T) {
	var r fangtang.PushResponse
	r.Data.WXStatus = json.RawMessage(`"{\"errcode\":0,\"errmsg\":\"ok\"}"`)
	status, err := r.Status()
	if err != nil {
		t.Fatal(err)
	}
	if status.ErrCode != 0 || status.ErrMsg != "ok" {
		t.Fatalf("unexpected status: %+v", status)
	}
}
```

### SendWithContext 的错误来源

1. `PostSend` 返回的 error：网络/HTTP 错误，或 `SendResponse.Unwrap()` 的 `code != 0`。
2. 发送响应 `data.errno != 0`：`fmt.Errorf("fangtang: failed to get push: %s (%d)", Data.Error, Data.Errno)`。
3. 轮询阶段的错误不会从这里返回，而是留在返回 context 的 `Err()` 上。

## API

### 类型

| 符号 | 说明 |
| --- | --- |
| `FangTang` | `string` 别名，保存 SendKey，提供发送方法 |
| `Channel` | `string` 别名，推送通道 |
| `Send` | 发送请求体，内嵌 `req.PostJSON`，实现 `req.API` |
| `Push` | 查询推送状态的请求，实现 `req.API` |
| `SendResponse` | 发送接口响应体，实现 `req.Unwrap` |
| `PushResponse` | 查询接口响应体，实现 `req.Unwrap` |
| `PushStatus` | `wxstatus` 解出的通道状态 |
| `Key` | 空结构体，作为从 context 取 `PushResponse` 的键 |

### 常量

见上文"通道 Channel"表：`Test`、`WeChatWorkBot`、`DingTalkBot`、`LarkBot`、`Bark`、`WeChat`、`PushDeer`、`WeChatWork`、`Webhook`、`Android`。

### 函数

| 符号 | 说明 |
| --- | --- |
| `func PostSend(ctx context.Context, sendkey, title, desp string, channel ...Channel) (SendResponse, error)` | 同步发送消息并返回发送响应；通道变参用竖线连接 |

### 方法

| 符号 | 说明 |
| --- | --- |
| `func (f FangTang) Send(title, desp string, channel ...Channel) (context.Context, error)` | 发送消息，返回惰性状态 context |
| `func (f FangTang) SendWithContext(ctx context.Context, title, desp string, channel ...Channel) (context.Context, error)` | 同上，可携带父 context |
| `func (s Send) RawURL() string` | 按 SendKey 前缀返回发送地址 |
| `func (Push) Method() string` | 固定返回 `GET` |
| `func (p Push) RawURL() string` | 固定返回 `https://sctapi.ftqq.com/push` |
| `func (r PushResponse) Status() (PushStatus, error)` | 解析 `wxstatus` |
| `func (r PushResponse) Unwrap() error` | `Code != 0` 时转为 error |
| `func (r SendResponse) Unwrap() error` | `Code != 0` 时转为 error |

## 注意事项

- 这是第三方服务，必须先注册方糖账号并取得 SendKey，所有 API 都需要联网调用。
- SendKey 会直接出现在请求 URL 路径里（`https://sctapi.ftqq.com/<sendkey>.send` 或 `https://<sendkey>.push.ft07.com/send`），日志和错误信息中注意脱敏。
- `Channel` 的文档注释把 `Bark` 写成了 `BarkiOS`，但实际导出的常量名是 `Bark`，值 `"8"`。
- 轮询期间的查询地址固定走 `sctapi.ftqq.com/push`，与 SendKey 无关（`Push` 没有该字段）；对 sctp 发送返回的 pushid/readkey 是否可用，官方文档未作说明。
- `Status()` 依赖 `wxstatus` 的双层 JSON 编码；如果不是这种形式，`SendWithContext` 的轮询会一直重试到 10 秒超时，最终 `Err()` 是 context 超时错误而不是那次解析错误。
- 每个成功发送的 context 在第一次 `Done()` 时会启动一个 goroutine，最多持续约 10 秒；不需要状态就不要调用 `Done()`。
- 返回的 context 不能取消，也没有 `CancelFunc`；要提前结束请取消传给 `SendWithContext` 的父 context。
- `Send` 的 `Title` 与 `Desp` 无 `omitempty`，空值也会作为空字符串提交；其余可选字段为零值时不会出现在请求体中。