# 微博监控（托盘）

`weibo` 现在是一个托盘程序——没有窗口，也没有控制台，入口是菜单里的每一项。
原来的 cobra 命令行入口（`weibo run` / `weibo login`）已经移除；托盘入口直接放在
模块根目录，与 `run`、`config` 并列。

## 它做什么

托盘起来以后在后台启动监控：`run.Start` 完成初始化，随后在托盘里循环调用
`Runner.Run` 轮询微博；登录态的落库与保活由定时任务负责（见下文）。菜单：

```text
开机自启动（勾选框）
推送最新微博
────────────────
打开 ▸
  配置文件
  日志文件
  数据目录
  程序目录
────────────────
登录
重启
退出
```

- **登录**：打开一个有头浏览器，用户在里面完成登录，再新建一个空白窗口，程序把浏览器里
  的 Cookie 写进 `blogs.db`（`dbcookiejar` 自动建表）：监控在跑时直接写进它正在用的 jar，
  下一次请求就用上新登录态；没在跑时直接写库，等 `run.Start` 读回。如果监控还没启动或
  之前启动失败，还会再尝试启动一次。
- **开机自启动**：写 HKCU 的 Run 键，勾选状态从注册表读回来。
- **打开 ▸**：配置文件（`--config` 指定的文件）、日志文件、数据目录、程序目录，都用默认程序或资源管理器打开。
- **重启**：先把接替的那一份起起来，成功之后这一份才走开，命令行整条转交。

推送微博由 `req/template` 的工作流完成：配置项 `workflow` 指向工作流文件（相对路径按数据
目录解析），默认 `workflow.yml`；没有配置这个键时使用默认值。程序启动时若文件不存在，会把
内置的默认工作流写到数据目录；每次推送都会重新读取文件，改完不用重启。默认工作流把博文放进
`env.blog`，以 JSON 形式 POST 到 `http://127.0.0.1:8080/blog`，详见下文「推送工作流」。

### 头像

启动校验 Cookie 的那次 `GetMymlog` 返回里就带着博主头像：`Runner.start` 从列表中取第一条非空
的 `mblog.User.AvatarHd` 存进 `Runner.Avatar()`。`run.Start` 成功后，托盘立刻下载、缩到 256、
切 50% 圆角（也就是一个圆），设为托盘图标——不用等第一轮轮询。头像**不做持久化**：每次启动
都重新过一遍 Cookie 校验、重新取一次；下载失败只记日志，图标保持内置的那枚。

托盘先调用 `run.Start(ctx, cfg)` 完成初始化，然后在 `req.NewDelayTicker(...)` 的节奏里反复
调用 `Runner.Run(ctx)`；每轮返回的列表用来更新 `lastBlog`（手动推送最新微博）和菜单。监控
线程退出时调用 `Runner.Close`：停调度、把待写 Cookie 落库、关浏览器。

### Cookie 落库与保活

- 登录态存在 `blogs.db` 里（`dbcookiejar` 自动建表）。登录和保活刷新到的 Cookie 先记在内存
  jar 的待写队列，由 `@every 30s` 的定时任务落库；`Runner.Close` 时也会 flush 一次。
- 保活按配置项 `crontab` 触发（默认 `0 4/6 * * *`）：用库里的 Cookie 打开主页，等页面把
  `XSRF-TOKEN` 等 Cookie 写全后，把刷新后的 Cookie 写回 jar 并截图；截图上传到七牛并设置 3 天
  后删除。保活失败只记日志，不影响轮询；Cookie 过期后需要重新登录。
- 两个定时任务都经自定义的 `Recover` 中间件执行：优先调用任务的 `RunE()`，返回错误或 panic 时
  记入同一套日志——消息取任务名（`flush` / `keepalive_flush`），`error` 字段是底层原因。

### 资源转存

新博文入库前，会把 `Assets`（包括被回复博文）里的远程链接用
`qiniu.Bucket.FetchURL` 转存到七牛，但**不改变原链接**，数据库和通知里仍然使用原始地址。
转存是异步的，单个资源失败只记日志，不影响这条博文继续入库和通知。资源不设置过期删除；
3 天过期只用于 Cookie 保活截图。

### 推送工作流

推送由 `req/template` 工作流完成。程序启动时 `run.EnsureWorkflow` 会把内置的默认工作流写到
配置指定的路径（默认 `%LOCALAPPDATA%\weibo-tray\workflow.yml`），内容如下：

```yaml
name: 推送微博
env:
  url: http://127.0.0.1:8080/blog
jobs:
  notice:
    name: 推送微博
    steps:
      - name: 发送博文
        curl: '{{ env.url }} -X POST -H "Content-Type: application/json" -d {{ json env.blog | printf "%q" }}'
```

- `env.blog` 是本次推送的博文（`*model.Blog`），执行时由包级 `run.Push` 放进上下文环境变量；
- 请求体用 `json` 模板函数序列化，再过一层 `printf "%q"` 转义——curl 文本要先经 shellwords
  分词，直接把 JSON 裸放进去会被吃掉双引号与反斜杠；
- 每次推送（包括菜单的「推送最新微博」）都会重新读取工作流文件，改完不用重启；文件被删掉时
  下次推送或启动会重新生成默认内容；
- 步骤只接受 `200 OK`，其他状态码或任何步骤失败都会作为「推送微博失败」记日志；
- 自动推送与菜单的「推送最新微博」走同一条 `Runner.PushWorkflow` 链路，成功后按步骤记
  「推送微博成功」：`id`/`name` 是任务 ID 与名称，`response` 是响应体原文（默认工作流只有一个
  步骤，即推送接口的返回）；一个响应都没有时只记一条不带 `response` 的成功日志；
- 菜单手动推送前会在托盘日志 `app.log` 记一条「推送最新微博」；还没拉取到微博或监控未运行时
  只在 `app.log` 记「推送微博失败」，不会发请求。

### 启动失败不会退出

`run.Start` 只负责可能失败的初始化；失败时托盘保留，记录日志并弹出错误框。用户可以直接点
“登录”或“重启”再试，不需要重启整个程序。数据库里还没有登录态时连浏览器都不开，只留一条
“还没有登录态，等待登录”等着。成功之后托盘开始驱动轮询。

## 数据放哪里

程序启动后挑选数据目录 `%LOCALAPPDATA%\weibo-tray`（目录名就是 `appID`）；`%LOCALAPPDATA%`
不可写时依次回退到 `%APPDATA%`、`%TEMP%`，最后是程序目录旁的 `weibo-tray-data`。每个候选
都真的建目录、写一个临时文件再删掉，第一个写得进去的胜出；一个都没有就弹错误框说明试过
哪里、为什么不行。

本程序读写的每一个文件都从这份数据目录出发，解析成绝对路径，不依赖进程工作目录。
`blogs.db` 里同时保存博文与登录 Cookie（`dbcookiejar` 自动建表），旧版的 `state.json` 已不再使用：

| 配置项 | 默认落地 |
|---|---|
| 配置文件本身 | `%LOCALAPPDATA%\weibo-tray\config.toml` |
| `Database` | `...\blogs.db` |
| `Workflow` | `...\workflow.yml` |
| `Logger` | `...\logs\2006-01-02.log` |
| 托盘自己的诊断日志 | `...\app.log` |

数据目录位置固定、按用户可写，所以 exe 放在哪里、是不是被开机自启动拉起来的都不影响。
`--config`（简写 `-c`）可以传绝对路径去用别处的配置文件；配置里的相对路径仍然相对数据
目录。要从旧的 `weibo/` 迁过来，把 `config.toml`、`blogs.db`、`logs/`
移进 `%LOCALAPPDATA%\weibo-tray` 即可；日志文件名改用顶层 `logger` 键（默认
`logs/2006-01-02.log`，如 `logger = 'logs/2006-01-02.log'`），旧配置里的 `push`、`state` 键与
`[Logger]` 段都不再读取；接口地址不同时改 `workflow.yml` 里的 `env.url` 即可。

## 构建

```powershell
go run ./genicon              # 生成 rsrc.syso（exe 的资源图标）
go build -ldflags=-H=windowsgui -o weibo-tray.exe .
```

或者直接跑 `build.bat`，它会把版本号一起填进去；产物是模块根目录的 `weibo-tray.exe`。

- `-H=windowsgui`：默认的控制台子系统会在托盘旁边多开一个控制台窗口。
- 托盘图标来自 `genicon/icon.svg`，由 `systray.ToICON` 按平台要的尺寸现画；exe 自身的
  资源图标由 `genicon` 生成，两者画的是同一份矢量。

## 与原来入口的关系

`run.Start` / `Runner.Run`、`config` 的 `Options`/`Default`/`Write` 直接复用，配置读取仍由
`config.Load` 完成。原来的 `cmd` 包已经删除，托盘入口直接位于模块根目录，仓库里只剩
这一个入口。

## 已知边界

- 只在 Windows 上：注册表、`ShellExecuteW`、`CreateProcess` 这几样是 Windows 的。托盘
  图标本身由 systray 跨平台提供，但开机自启动与“重启自己”没有跨平台的写法。
- 没有单实例保护：双击两次会有两个托盘。
- 轮询由托盘里的 `req.NewDelayTicker` 驱动；取消 context 会中断在途请求，轮询会在下一次迭代
  （最多约 10 秒）退出，随后 `Runner.Close` 收尾（停调度、flush Cookie、关浏览器）。
- 启动失败不会自动重试，托盘保留，等用户点“登录”或“重启”再试。
- 登录成功后 Cookie 直接写进 `blogs.db`，运行中的轮询下一次请求就用新登录态。
