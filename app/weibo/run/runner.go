package run

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/Drelf2018/exp/app/weibo/config"
	"github.com/Drelf2018/exp/dbcookiejar"
	"github.com/Drelf2018/exp/hook"
	"github.com/Drelf2018/exp/model"
	"github.com/Drelf2018/req/cookie"
	"github.com/playwright-community/playwright-go"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"

	cron "github.com/netresearch/go-cron"
	sloglogrus "github.com/samber/slog-logrus/v2"
)

// Runner 是已经完成启动、正在（或准备进入）轮询的监控实例。
//
// Start 负责所有可能失败的初始化；成功后由调用者反复调用 Run，每次拉取一轮，
// 退出时调用 Close 收尾。数据库、浏览器、Cookie jar 都挂在这里，不再有包级全局状态。
type Runner struct {
	options   *config.Options
	logger    *logrus.Logger
	browser   playwright.Browser
	pw        *playwright.Playwright
	db        *gorm.DB
	jar       *dbcookiejar.Jar
	cron      *cron.Cron
	throttler *ErrorThrottler
	avatar    string // 启动校验 mymlog 时取到的博主头像
}

// Start 完成所有可能失败的初始化；成功之后由调用者反复调用 Run。
func Start(ctx context.Context, options *config.Options) (*Runner, error) {
	// 初始化日志
	r := &Runner{
		options: options,
		logger: hook.New(
			hook.NewDailyFileHook(options.Logger),
			hook.NewDingTalkHook(options.DingTalk, logrus.ErrorLevel),
		),
		throttler: &ErrorThrottler{Threshold: 2, Window: 30 * time.Second, Cooldown: 10 * time.Minute},
	}
	// 启动失败时把已经拿到的资源收掉；成功时它们留给 Run 一直使用。
	if err := r.start(ctx); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

// start 做 Start 里所有可能失败的初始化；失败时由 Start 收尾已经拿到的资源。
func (r *Runner) start(ctx context.Context) (err error) {
	// 登录态存在 blogs.db 里，先把数据库和 Cookie 读回来
	// 验证通过之前不开浏览器，没有登录态时也不用白白拉起 Chromium
	r.logger.Debug("初始化数据库")
	if r.db, err = openDB(r.options.Database); err != nil {
		return err
	}
	if r.jar, err = loadJar(r.db); err != nil {
		return err
	}
	if len(r.jar.Cookies(session.BaseURL)) == 0 {
		return ErrNoLogin
	}
	// 验证 Cookie，顺便从返回的列表里取博主头像
	r.logger.Debug("验证 Cookie")
	resp, err := GetMymlog(ctx, r.options.Weibo, r.jar)
	if err != nil {
		return fmt.Errorf("验证 Cookie 失败: %w", err)
	}
	for _, mblog := range resp.Data.List {
		if mblog.User.AvatarHd != "" {
			r.avatar = mblog.User.AvatarHd
			break
		}
	}
	// 初始化浏览器，留给 Cookie 保活截图用
	if err = r.launchBrowser(); err != nil {
		return err
	}
	// 数据库和浏览器都就绪之后，再注册定时任务并启动调度器。
	if err = r.scheduleJobs(); err != nil {
		return err
	}
	return nil
}

// Avatar 返回启动校验 mymlog 时取到的博主头像地址；没有则为空。
func (r *Runner) Avatar() string {
	return r.avatar
}

// launchBrowser 安装并启动 Playwright，再拉一个 Chromium。
func (r *Runner) launchBrowser() error {
	r.logger.Debug("安装 playwright")
	err := playwright.Install(&playwright.RunOptions{
		Verbose: true,
		Logger:  slog.New(sloglogrus.Option{Logger: r.logger}.NewLogrusHandler()),
	})
	if err != nil {
		return fmt.Errorf("安装 playwright 失败: %w", err)
	}
	r.logger.Debug("启动 playwright")
	pw, err := playwright.Run()
	if err != nil {
		return fmt.Errorf("启动 playwright 失败: %w", err)
	}
	r.logger.Debug("启动 Chromium 浏览器")
	b, err := pw.Chromium.Launch(playwright.BrowserTypeLaunchOptions{
		Args: []string{
			"--no-sandbox",
			"--disable-dev-shm-usage",
			"--disable-features=AutomationControlled",
			"--disable-blink-features=AutomationControlled", // 移除自动化控制特征
			"--disable-features=IsolateOrigins,site-per-process",
			"--disable-features=BlockInsecurePrivateNetworkRequests",
			"--window-size=1920,1080", // 模拟有头窗口大小
			"--start-maximized",
		},
	})
	if err != nil {
		_ = pw.Stop()
		return fmt.Errorf("启动浏览器失败: %w", err)
	}
	r.pw = pw
	r.browser = b
	return nil
}

// scheduleJobs 注册两个定时任务：Cookie 落库与保活，然后启动调度器。
func (r *Runner) scheduleJobs() error {
	// 通过 Recover 中间件把定时任务返回的错误或者 panic 记成写进日志。
	r.cron = cron.New(cron.WithChain(Recover(r.logger)))
	// 至少每 30 秒把 Cookie 落库一次，避免每次 Set-Cookie 都写库
	r.logger.Debug("定时写入 Cookie")
	if _, err := r.cron.AddJob("@every 30s", r.jar); err != nil {
		return fmt.Errorf("定时写入 Cookie 失败: %w", err)
	}
	// Keepalive 到点调用 r.Refresh，访问主页、刷新 Cookie、上传截图
	r.logger.Debug("开启 Cookie 保活")
	if _, err := r.cron.AddJob(r.options.Crontab, &cookie.Keepalive{Jar: r.jar, Refresher: r}); err != nil {
		return fmt.Errorf("开启 Cookie 保活失败: %w", err)
	}
	r.cron.Start()
	return nil
}

// PushDingTalk 将微博推送至钉钉，优先发送卡片消息，如果失败则退避为发送链接
func (r *Runner) PushDingTalk(ctx context.Context, blog *model.Blog) {
	err := SendActionCard(ctx, r.options.DingTalk, blog)
	if err != nil {
		r.logger.WithError(err).Error("发送卡片失败")
		err = SendLink(ctx, r.options.DingTalk, blog)
		if err != nil {
			r.logger.WithError(err).Error("发送链接失败")
		}
	}
}

// PushWorkflow 将微博推送至工作流，会记录每个请求的响应
func (r *Runner) PushWorkflow(ctx context.Context, blog *model.Blog) {
	w, err := Push(ctx, r.options.Workflow, blog)
	if err != nil {
		r.logger.WithError(err).Error("推送微博失败")
		return
	}
	logged := false
	for id, job := range w.Jobs {
		for _, step := range job.Steps {
			if text, err := step.Text(); err == nil && text != "" {
				r.logger.WithFields(logrus.Fields{"id": id, "name": job.Name, "response": text}).Info("推送微博成功")
				logged = true
			}
		}
	}
	if !logged {
		r.logger.Info("推送微博成功")
	}
}

// Push 发送卡片（失败降级为链接），再按工作流推送博文。
//
// blog 指向 Run 在启动 goroutine 之前拷贝好的快照，这里可以放心读，不会和后续
// db.Create 对原博文的改写互相干扰。点赞博文会被换成带本博主信息的 wrapper，原博文挂到
// wrapper.Reply 上，所以这里的根节点（参数 blog）允许被重新指向。
func (r *Runner) Push(ctx context.Context, blog *model.Blog) {
	// 微博对于用户点赞的微博，会把原微博直接返回，不带有本博主的信息，
	// 这会导致读者理解成其他博主的动态，所以我们需要获取本博主信息，将点赞包装一层
	if blog.Type == "like" {
		wrapper := &model.Blog{
			UID:       strconv.Itoa(r.options.Weibo),
			URL:       blog.URL,
			Time:      blog.Time,
			Plaintext: blog.Title,
			Extra:     map[string]any{},
		}
		// 完善本博主信息，并且将其点赞的微博作为回复包装一层
		SetProfileInfo(ctx, wrapper, r.jar)
		wrapper.Reply, blog = blog, wrapper
	}
	r.PushDingTalk(ctx, blog)
	r.PushWorkflow(ctx, blog)
}

// SetLogin 把登录拿到的 Cookie 写进监控正在用的 jar
func (r *Runner) SetLogin(pcs []playwright.Cookie) error {
	r.jar.SetCookies(session.BaseURL, httpCookies(pcs))
	if err := r.jar.Flush(); err != nil {
		return fmt.Errorf("保存登录态失败: %w", err)
	}
	return nil
}

// Run 运行一次
func (r *Runner) Run(ctx context.Context) []Mblog {
	resp, err := GetMymlog(ctx, r.options.Weibo, r.jar)
	if err != nil {
		if r.throttler.Record() {
			r.logger.WithError(err).Error("获取微博失败")
		}
		return nil
	}
	for _, mblog := range resp.Data.List {
		blog := mblog.ToBlog()
		// 当前博文未保存则写入数据库，会比较编辑次数是否有差异，如果有差异会重新写入
		result := r.db.Scopes(blog.Match).Limit(1).Find(&model.Blog{})
		if result.Error != nil {
			r.logger.WithError(result.Error).Error("查询微博失败")
			continue
		}
		// 已经保存过则跳过
		if result.RowsAffected != 0 {
			continue
		}
		// 完善博主信息
		SetProfileInfo(ctx, blog, r.jar)
		// 把资源转存到七牛，不改变原链接。先快照链接，避免和 db.Create 的 BeforeCreate 竞争。
		go r.transferAssets(ctx, collectAssets(blog))
		// 通过钉钉和链接推送微博；先拷贝一份快照，避免与后面的 db.Create 并发改写 blog
		copyBlog := *blog
		go r.Push(ctx, &copyBlog)
		// 写入数据库
		r.logger.Info(blog)
		err := r.db.Create(blog).Error
		if err != nil {
			r.logger.WithError(err).Error("保存微博失败")
		}
	}
	return resp.Data.List
}

// Close 收尾：停调度、把待写 Cookie 落库、关浏览器和 Playwright。
func (r *Runner) Close() {
	if r == nil {
		return
	}
	if r.cron != nil {
		r.cron.Stop()
	}
	if r.jar != nil {
		if err := r.jar.Flush(); err != nil {
			r.logger.WithError(err).Error("保存 Cookie 失败")
		}
	}
	if r.db != nil {
		if sqlDB, err := r.db.DB(); err == nil {
			if err := sqlDB.Close(); err != nil {
				r.logger.WithError(err).Warn("关闭数据库失败")
			}
		}
	}
	if r.browser != nil {
		if err := r.browser.Close(); err != nil {
			r.logger.WithError(err).Warn("关闭浏览器失败")
		}
	}
	if r.pw != nil {
		if err := r.pw.Stop(); err != nil {
			r.logger.WithError(err).Warn("停止 playwright 失败")
		}
	}
}
