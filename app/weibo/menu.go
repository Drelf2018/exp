//go:build windows

package main

// 菜单，以及 systray.ClickedCh 对每一项要求的唯一形状：每一项一个 goroutine，读它自己的
// channel。systray 从不关闭 ClickedCh，一次找不到人的点击会被直接丢掉，所以没人读的菜单项
// 等于没有。

import (
	"context"
	"log/slog"
	"sync"

	"github.com/Drelf2018/exp/app/weibo/config"
	"github.com/Drelf2018/exp/app/weibo/run"
	"github.com/Drelf2018/systray"
)

// loginMu 保证同一时间只有一个登录窗口。菜单项可以反复点，正在登录时再点直接跳过。
var loginMu sync.Mutex

// onClick 每次点击都执行一次 handle。
func onClick(item *systray.MenuItem, handle func()) {
	go func() {
		for range item.ClickedCh {
			handle()
		}
	}()
}

// onFirstClick 只在第一次点击时执行 handle，之后的点击丢掉：重启与退出是一次性的，第二次
// 点重启不能再叫起第二份接替者。
func onFirstClick(item *systray.MenuItem, handle func()) {
	go func() {
		<-item.ClickedCh
		handle()
	}()
}

// addMenuItems 搭建菜单。systray 按调用顺序追加，所以下面的调用从上到下就是菜单画出来的
// 样子：
//
//	开机自启动（勾选框）
//	推送最新微博
//	────────────────
//	打开 ▸
//	  配置文件
//	  日志文件
//	  数据目录
//	  程序目录
//	────────────────
//	登录
//	重启
//	退出
func addMenuItems(ctx context.Context, opts *options, cfg *config.Options) {
	// 勾选框是菜单里唯一的状态，而且它是从注册表读出来画的，不是在内存里记着：
	// setAutostart 写完再读回，一次被拒绝的写入（策略、权限）会让勾留在原处，用户能看见
	// 它没生效。
	mStartup := systray.AddMenuItemCheckbox("开机自启动", "登录时自动运行本程序", autostartEnabled())
	onClick(mStartup, func() {
		if setAutostart(!autostartEnabled()) {
			mStartup.Check()
		} else {
			mStartup.Uncheck()
		}
	})

	// 推送最新微博
	mSend := systray.AddMenuItem("推送最新微博", "推送最新微博")
	onClick(mSend, func() {
		if lastBlog.Mid == "" {
			slog.Warn("推送微博失败", "error", "还没有拉取到微博")
			return
		}
		r := getRunner()
		if r == nil {
			slog.Warn("推送微博失败", "error", "监控未在运行")
			return
		}
		// 与自动推送走同一条链路：结果与响应记进业务日志；这里先在托盘日志留一条痕迹
		slog.Info("推送最新微博", "mid", lastBlog.Mid)
		r.PushWorkflow(ctx, lastBlog.ToBlog())
	})

	systray.AddSeparator()

	// 四件“打开……”收进一个二级菜单：它们都是“本程序的东西放在哪儿”，很少用，而托盘上
	// 每一项都占着一整行。子项的标题只写下半句——上一级已经说了“打开”。
	mOpen := systray.AddMenuItem("打开", "打开本程序的配置文件、日志、数据目录或者程序目录")

	// --config 指定的文件就在菜单里，省得用户去猜托盘程序把设置放在哪。
	mConfig := mOpen.AddSubMenuItem("配置文件", "用默认程序打开 --config 指定的配置文件")
	onClick(mConfig, func() {
		shellOpen(opts.config)
	})

	// 这个程序自己的东西：它的日志、它写东西的目录、它被解开的目录。
	mLog := mOpen.AddSubMenuItem("日志文件", "用默认程序打开运行日志")
	onClick(mLog, func() {
		shellOpen(logPath())
	})

	mData := mOpen.AddSubMenuItem("数据目录", "打开存日志的那个目录")
	onClick(mData, func() {
		shellOpen(appDataDir())
	})

	// 数据目录和程序目录是两个地方，不能混：数据目录在 %LOCALAPPDATA% 下，是本程序写东西的
	// 地方；程序目录是本 .exe 被解开的目录，属于把它放在那里的人（appdata.go）。
	mProgramDir := mOpen.AddSubMenuItem("程序目录", "打开本程序 exe 所在的那个目录")
	onClick(mProgramDir, func() {
		dir, err := programDir()
		if err != nil {
			slog.Warn("program dir", "error", err)
			return
		}
		shellOpen(dir)
	})

	// 登录：原命令行入口里的那套动作。保存完新的登录态后直接替换运行中的 CookieJar，
	// 让健康的轮询立刻换用新 Cookie；如果监控还没启动或之前启动失败，再尝试启动一次。
	mLogin := systray.AddMenuItem("登录", "打开有头浏览器扫码登录，并把登录态保存到本地")
	onClick(mLogin, func() {
		if !loginMu.TryLock() {
			slog.Warn("login: 已经有一个登录窗口在进行中")
			return
		}
		defer loginMu.Unlock()
		cookies, err := login()
		if err != nil {
			slog.Error("login", "error", err)
			if e := showError("登录失败：" + err.Error()); e != nil {
				slog.Error("show", "error", e)
			}
			return
		}
		// Cookie 写进 blogs.db：监控在跑就直接写进它正在用的 jar，没在跑就留库等 Start 读回。
		var saveErr error
		if r := getRunner(); r != nil {
			saveErr = r.SetLogin(cookies)
		} else {
			saveErr = run.StoreLogin(cfg.Database, cookies)
		}
		if saveErr != nil {
			slog.Error("login: 保存登录态失败", "error", saveErr)
			if e := showError("登录成功，但保存登录态失败：" + saveErr.Error()); e != nil {
				slog.Error("show", "error", e)
			}
			return
		}
		slog.Info("login: 登录态已写入数据库")
		// 正在跑时 start 是空操作；之前启动失败或还没启动，就借这次登录重试。
		start(ctx, cfg)
	})

	// 接替者在这一份还在时就起来，这一份只在它成功之后才退出：起不来的重启会把托盘留在
	// 原地说明情况，而不是留下一台没有托盘可用的机器。它带着这一份的命令行，所以 --config
	// 会跟着回来（args.go）。
	mRestart := systray.AddMenuItem("重启", "结束本程序并重新启动")
	onFirstClick(mRestart, func() {
		if err := startSuccessor(opts); err != nil {
			slog.Error("restart: cannot start the next copy", "error", err)
			return
		}
		systray.Quit()
	})

	onFirstClick(systray.AddMenuItem("退出", "退出程序"), systray.Quit)

	// 托盘菜单设置完，可以开始监控；启动失败只报错，托盘继续留着。
	start(ctx, cfg)
}
