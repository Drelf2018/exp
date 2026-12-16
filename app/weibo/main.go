//go:build windows

// 微博监控的托盘入口：没有窗口，也没有控制台。菜单里的每一项都指向一个比菜单更长久的
// 东西——一个浏览器、一条注册表项、一个文件夹，或者这个进程自己。
//
// 托盘起来以后在后台启动监控，也就是原来 `weibo run` 做的事：保活登录态并轮询微博。
// 菜单里的“登录”对应原来登录命令的那套动作，登录成功之后如果监控还没启动或启动失败过，
// 会再启动一次。
//
// 原来的 cmd 包用 cobra 把命令行路由到 run / login 两个入口；那条命令行入口已经删掉，
// 托盘入口现在直接放在模块根目录。配置读取仍然是 config.Load。
package main

import (
	"context"
	_ "embed"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Drelf2018/exp/app/weibo/config"
	"github.com/Drelf2018/exp/app/weibo/run"
	"github.com/Drelf2018/req"
	"github.com/Drelf2018/systray"
	"golang.org/x/sys/windows"
)

// 程序有两个名字，不能混用。
//
// appName 给人读：托盘提示、错误框标题。
//
// appID 给机器读：%LOCALAPPDATA% 下的目录名、开机自启动的注册表值名。发布之后不能改，
// 一改，旧名字名下的一切就都被丢在原地了。
const (
	appName = "微博监控"
	appID   = "weibo-tray"
)

// Version 由链接器写入：-ldflags "-X main.Version=<tag>"，本地构建保持 dev。
var Version = "dev"

// 图标源是矢量图，用 go:embed 带进来而不是从磁盘读：交给 systray.ToICON 的是文档本身，
// 它再按显示器实际要的尺寸现画（Windows 上是 SM_CXSMICON）。
//
// 放在 genicon/ 下是因为 go:embed 出不了包目录：写 .exe 资源的那份工具要从自己的目录里
// embed 同一份图，所以源放在那里，这里跨目录 embed。
//
//go:embed genicon/icon.svg
var iconData []byte

// mu/running 保证同一时间只有一份监控在跑；start 与 serve 通过它交接。
var (
	mu      sync.Mutex
	running bool
	wg      sync.WaitGroup
)

// runnerMu/runner 记录正在跑的监控实例：登录成功后用它把新 Cookie 写进内存 jar，
// 监控线程退出时用它收尾。
var (
	runnerMu sync.Mutex
	runner   *run.Runner
)

// setRunner 记录（或清空）正在跑的监控实例。
func setRunner(r *run.Runner) {
	runnerMu.Lock()
	runner = r
	runnerMu.Unlock()
}

// getRunner 取正在跑的监控实例，没有在跑时返回 nil。
func getRunner() *run.Runner {
	runnerMu.Lock()
	defer runnerMu.Unlock()
	return runner
}

// start 在后台启动监控；已经在跑就什么也不做。
func start(ctx context.Context, cfg *config.Options) {
	mu.Lock()
	if running {
		mu.Unlock()
		return
	}
	running = true
	mu.Unlock()

	// 记录一份在跑的监控；退出时要等它收尾完（关浏览器、flush Cookie）才能结束进程。
	wg.Add(1)
	go func() {
		defer wg.Done()
		serve(ctx, cfg)
	}()
}

// serve 跑一次 Start，然后驱动不会返回的轮询。Start 失败只报错并回到托盘，不退出程序。
func serve(ctx context.Context, cfg *config.Options) {
	defer func() {
		mu.Lock()
		running = false
		mu.Unlock()
		slog.Info("run: 已停止")
	}()

	slog.Info("run: 启动")
	m, err := run.Start(ctx, cfg)
	if err != nil {
		if errors.Is(err, run.ErrNoLogin) {
			slog.Info("run: 还没有登录态，等待“登录”")
			return
		}
		slog.Error("run: 启动失败", "error", err)
		if e := showError("启动监控失败：" + err.Error()); e != nil {
			slog.Error("show", "error", e)
		}
		return
	}
	// 记录运行中的实例，登录成功后用它更新内存 jar；退出时关掉它。
	setRunner(m)
	defer func() {
		setRunner(nil)
		m.Close()
	}()
	// 轮询获取微博
	slog.Info("开始获取微博")
	var last time.Time
	now := time.Now()
	timer := req.NewDelayTicker(req.RandomDelayer{7 * time.Second, 10 * time.Second})
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			slog.Info("run: context 已取消")
			return
		case <-timer.C:
			last, now = now, time.Now()
			slog.Debug("获取微博 (+" + now.Sub(last).String() + ")")
			var nonTop *run.Mblog
			var avatar string
			for _, mblog := range m.Run(ctx) {
				if nonTop == nil && mblog.IsTop != 1 {
					nonTop = &mblog
				}
				if avatar == "" && mblog.User.AvatarHd != "" {
					avatar = mblog.User.AvatarHd
				}
				if nonTop != nil && avatar != "" {
					break
				}
			}
			if nonTop != nil {
				lastBlog = *nonTop
			}
			if avatar != "" {
				adoptAvatar(avatar)
			}
		}
	}
}

// showError 把一句话放到人能看见的地方。没有控制台（-H=windowsgui），只进日志的启动失败
// 看起来就像什么也没发生。
func showError(text string) error {
	title, err := windows.UTF16PtrFromString(appName)
	if err != nil {
		return err
	}
	body, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return err
	}
	_, err = windows.MessageBox(0, body, title, windows.MB_OK|windows.MB_ICONERROR|windows.MB_TASKMODAL|windows.MB_SETFOREGROUND)
	return err
}

func main() {
	// 第一件事，让下面的一切——包括库报告的错误——都留下能事后翻看的记录。
	setupLogging()

	// 数据目录是这个程序唯一写东西的地方：配置、登录态、数据库、日志、浏览器都在里面。
	// 一个都建不出来就明说试过哪里、为什么不行，再退出——这个构建没有控制台，只进日志的
	// 失败看起来就像什么也没发生。
	if appDataDir() == "" {
		tried := strings.Join(appDataTried, "\n")
		slog.Error("no writable data directory", "tried", tried)
		if e := showError("无法创建数据目录，这些都写不进去：\n\n" + tried + "\n\n请检查安全软件是否拦截了本程序。"); e != nil {
			slog.Error("show", "error", e)
		}
		os.Exit(3)
	}
	slog.Info("data directory", "path", appDataDir())

	slog.Info("starting", "version", Version)

	// 命令行先读：这个构建不认识的开关是启动错误，托盘出现之前说更好。它排在日志之后，
	// 是为了让这句话也落进日志里。
	opts, err := parseOptions(os.Args[1:])
	if err != nil {
		slog.Error("command line", "error", err)
		if e := showError(err.Error()); e != nil {
			slog.Error("show", "error", e)
		}
		os.Exit(2)
	}

	// opts.args 里保留着命令行的原始写法，重启照旧整条转发。这里只把本进程用的路径补成
	// 数据目录下的绝对路径：--config 写相对路径时也落在数据目录里，错误框和菜单里出现的
	// 是一个完整、不依赖工作目录的路径。
	opts.config = resolvePath(opts.config)

	cfg, err := config.Load(opts.config)
	if err != nil {
		slog.Error("config", "path", opts.config, "error", err)
		if e := showError(err.Error()); e != nil {
			slog.Error("show", "error", e)
		}
		os.Exit(2)
	}
	slog.Info("config", "path", opts.config)

	// 配置里的相对路径一律按数据目录解析成绝对路径，交给 run 包之后它们读写的位置就由
	// 数据目录唯一决定，与进程工作目录无关。
	cfg.Database = resolvePath(string(cfg.Database))
	cfg.Logger.Filename = resolvePath(cfg.Logger.Filename)
	cfg.Workflow = resolvePath(cfg.Workflow)

	// 工作流文件不存在时把内置的默认工作流写过去，用户可以直接去数据目录里改。
	if created, err := run.EnsureWorkflow(cfg.Workflow); err != nil {
		slog.Warn("workflow: prepare failed", "path", cfg.Workflow, "error", err)
	} else if created {
		slog.Info("workflow: default created", "path", cfg.Workflow)
	}

	// 仅 Windows，且必须在任何窗口出现之前调用：不调的话，缩放过的显示器报出来的图标
	// 度量还是 16 像素，系统只好把结果拉伸。
	if err := systray.EnableDPIAwareness(); err != nil {
		slog.Warn("dpi awareness", "error", err)
	}

	icon, err := systray.ToICON(iconData)
	if err != nil {
		slog.Error("icon", "error", err)
		if e := showError("无法加载内置图标。"); e != nil {
			slog.Error("show", "error", e)
		}
		os.Exit(1)
	}

	ctx, cancel := context.WithCancel(context.Background())

	// 本程序没有自己的消息循环，所以用 Run 而不是 Register。
	// SetIcon/SetTooltip 必须等 Run 初始化完 systray 之后再调，不能放在它前面。
	systray.Run(func() {
		systray.SetIcon(icon)
		systray.SetTooltip(appName)
		addMenuItems(ctx, opts, cfg)
	}, func() {
		// 先取消上下文，再等监控线程把 Start 起来的资源收完，最后才让进程退出。
		cancel()
		wg.Wait()
	})

	slog.Info("the message loop ended")
}
