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

`isLongText` 的长文：mymlog 的 `text` / `text_raw` 只是摘要（带「...展开」），新博文入库 / 推送前会调
`/ajax/statuses/longtext` 的 `longTextContent` / `longTextContent_raw` 补全。转发的原帖若也是长文会递归补全。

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
调用 `Runner.Run(ctx)`。`Runner` 自己维护最近一轮 `mymlog` 的第一条非置顶博文（`LastBlog()`）。
菜单「推送最新微博」直接取 `LastBlog()` 并走工作流。监控线程退出时调用 `Runner.Close`：停调度、
把待写 Cookie 落库、关浏览器。

### Cookie 落库与保活

- 登录态存在 `blogs.db` 里（`dbcookiejar` 自动建表）。登录和保活刷新到的 Cookie 先记在内存
  jar 的待写队列，由 `@every 30s` 的定时任务落库；`Runner.Close` 时也会 flush 一次。
- 保活按配置项 `crontab` 触发（默认 `0 4/6 * * *`）：用库里的 Cookie 打开主页，等页面把
  `XSRF-TOKEN` 等 Cookie 写全后，把刷新后的 Cookie 写回 jar 并截图；截图上传到七牛并设置 3 天
  后删除。保活失败只记日志，不影响轮询；Cookie 过期后需要重新登录。
- 两个定时任务都经自定义的 `Recover` 中间件执行：实现了 `cron.ErrorJob` 的任务优先调用
  `RunE()`，返回错误或 panic 时记入同一套日志。错误实现了 `Name() string` 时以它作为日志的
  `msg`（`*ErrorWithMsg` 把提示文本作为名字），`error` 字段是底层原因；没有提示的错误和 panic
  记作 `msg=panic`。
  - 落库失败：`scheduleJobs` 用 `ErrorJob{Name: "定时写入", Job: r.jar}` 包了一层——`Jar.RunE`
    只返回普通 error，包上后日志消息为 `定时写入`；
  - 保活失败：`Refresh` 各步直接返回 `*ErrorWithMsg`，消息是具体步骤，如 `访问微博主页`、
    `新建页面`、`主页截图`、`刷新 Cookie 超时`、`获取 Cookie`、`创建浏览器上下文`、
    `截屏上传`、`定时删除`。

### 资源转存

新博文保存成功后，会把 `Assets`（包括被回复博文）里的远程链接用
`qiniu.Bucket.FetchURL` 转存到七牛，但**不改变原链接**，数据库和通知里仍然使用原始地址。
保存失败时不会转存也不会推送。`db.Create` 的 `BeforeCreate` 会避免重复保存已有 Reply，`AfterCreate`
则在新 Reply 嵌套保存后统一清空 `Reply`：Create 成功后只保留 `ReplyID`。随后用 `Blog.Chain(db)` 按
`ReplyID` 从数据库取回整条 Reply 链，再转存资源、推送。`Chain` 中途查库失败会带着已取到的部分链和 error 返回。
转存是异步的，单个资源失败只记日志，不影响这条博文通知。资源不设置过期删除，
3 天过期只用于 Cookie 保活截图。

### 评论

评论通过 `https://weibo.com/ajax/statuses/buildComments` 获取，写进同一张 `blogs` 表
（`Type = "comment"`，`BlogID` 指向所属博文，`Reply` 指向被回复的博文或评论）。

`Runner` 在内存里跟踪 `mymlog` 里博主自己发的前五条可评论微博（`TypeBlog` / `TypeRepost`，跳过 `TypeLike`）的评论刷新时间：

- 启动校验 Cookie 那次 `mymlog` 的前五条可评论 mid 是初值（统一取启动时刻）。之后每次 `mymlog`
  成功且列表非空时按新前五条增删——新 mid 加入（零值＝未刷新，奇数轮优先）、不在前五的删掉、
  其余保留原来的刷新时间，空列表／失败不动。最新微博 = 前五条里 **mid 数值最大** 的一条。
  成员变更要连续两次 `mymlog` 一致才应用（防列表抖动）。会记 `评论池初始化` / `评论池变化待确认` /
  `评论池更新`（added / removed）的 debug 日志。
- 每轮 `Runner.RefreshComments(ctx)`：偶数轮刷最新，奇数轮从其余四条里挑 `lastRefresh` 最早的
  （平手按 mid 升序）。每轮只刷一条博文，完成后（无论成败）把它的 `lastRefresh` 设为当前时间。
  `main.go` 的 mymlog 轮询循环里计数，每两轮（约 14–20 秒）`go m.RefreshComments(ctx)` 一次。微博
  拉取失败也照常轮转。用 goroutine 不拖慢 mymlog 节拍，上一轮还没结束就跳过这一轮。退出时不等待
  正在跑的评论轮（可能留下几条关闭数据库后的报错日志）。
- 每轮抓取：一级评论按 `flow=1`（时间倒序）全量翻页，对每条 `total_number > 0` 或内嵌
  `comments` 非空的一级评论，再按 `flow=1&is_mix=1&fetch_level=1` 扫子评论——**碰到已入库的
  评论就停**（时间倒序，后面只会更旧）。新评论按 `mid` 与这篇博文下已有的评论比较。
- 新评论的 `Reply`：一级评论→博文，子评论→ `reply_comment` 指向的评论，找不到退回原微博。
  配图进 `Assets`，`floor_number` 进 `Extra`。
- 只跟踪前五条。不在前五的博文不刷评论，新博文入库时也不再立即取评论，统一由轮次负责。
- **评论推送**：只有评论 / 回复的**作者是博主本人**（`comment.UID` 等于配置的博主 UID）的新评论才推，
  别人回复博主的评论不推。入库后 `Reply` 已被清空、只留 `ReplyID`（`BeforeCreate` / `AfterCreate`）。
  推送前用 `Chain` 沿 `ReplyID` 逐级回查（被回复的评论 → … → 根博文 → 转发的原帖）补齐 `Reply` 链，再直接走
  `CommentFetcher.PushDingTalk` + `PushWorkflow`（钉钉卡片与工作流 JSON 都带整条链）。

博文的 `Type` 用 `model.Type*` 常量：`ToBlog` 按类型分派——点赞项先构建原帖（`TypeBlog`，
原帖是转发则 `TypeRepost`），再包成一条 `TypeLike` 记录：作者是当前博主，`Plaintext` 是
mymlog 的「…赞过的微博」，`MID`/`Site`/`Version` 沿用原帖，`Reply` 指向原帖且原帖 `Title` 清空。
推送阶段不再额外包装。转发是 `repost`（`Reply` 指原帖）。
`Visibility` 取自 `mblog.visible.type`（0 公开 / 1 私密 / 3 指定分组 / 2、4 密友，认不出的留空），
评论继承所属博文的 `Visibility`。`mblog.RegionName` 和评论的
`source`（IP 属地）统一挪到 `Extra["location"]`。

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
        curl: '{{ env.url }} -X POST -H "Content-Type: application/json" -d {{ json env.blog | shellquote }}'
```

- `env.blog` 是本次推送的博文（`*model.Blog`），执行时由包级 `run.Push` 放进上下文环境变量；
- 请求体用 `json` 模板函数序列化，再用 `shellquote` 包成一个 shell 单词（单引号包裹，撇号
  写成 `'\''`）——curl 文本要先经 shellwords 分词，直接裸放会被吃掉双引号与反斜杠。
  `shellquote` 与 shellwords 的解析互为正反；不要再用 `printf "%q"`：它把 U+200B 这类
  不可打印字符写成 `\uXXXX`，shellwords 在双引号里会把反斜杠吃掉，变成字面的 `u200b`；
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
