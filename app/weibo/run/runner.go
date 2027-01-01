package run

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/Drelf2018/exp/app/weibo/config"
	"github.com/Drelf2018/exp/hook"
	"github.com/Drelf2018/exp/model"
	"github.com/Drelf2018/req/cookie"
	"github.com/playwright-community/playwright-go"
	"github.com/sirupsen/logrus"

	cron "github.com/netresearch/go-cron"
	sloglogrus "github.com/samber/slog-logrus/v2"
)

// Runner 是已经完成启动、正在（或准备进入）轮询的监控实例。
//
// Start 负责所有可能失败的初始化；成功后由调用者反复调用 Run，每次拉取一轮，
// 退出时调用 Close 收尾。数据库、浏览器、Cookie jar 都挂在这里，不再有包级全局状态。
type Runner struct {
	CommentFetcher
	browser   playwright.Browser
	pw        *playwright.Playwright
	cron      *cron.Cron
	throttler *ErrorThrottler
	avatar    string // 启动校验 mymlog 时取到的博主头像
}

// Start 完成所有可能失败的初始化；成功之后由调用者反复调用 Run。
func Start(ctx context.Context, options *config.Options) (*Runner, error) {
	// 初始化日志
	hooks := []logrus.Hook{hook.NewDailyFileHook(options.Logger)}
	if options.DingTalk != nil {
		hooks = append(hooks, hook.NewDingTalkHook(options.DingTalk, logrus.ErrorLevel))
	}
	r := &Runner{
		CommentFetcher: CommentFetcher{
			options: options,
			logger:  hook.New(hooks...),
		},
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
	resp, err := GetMymlog(ctx, r.jar, r.options.Weibo)
	if err != nil {
		return fmt.Errorf("验证 Cookie 失败: %w", err)
	}
	for _, mblog := range resp.Data.List {
		if mblog.User.AvatarHd != "" {
			r.avatar = mblog.User.AvatarHd
			break
		}
	}
	r.keepArchive(&resp)
	// 用这次 mymlog 的前五条初始化评论刷新轮转
	r.initCommentTargets(resp.Data.List)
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

// screenshot 访问主页，把刷新后的 Cookie 写回 jar，然后截图。
func (r *Runner) screenshot(ctx context.Context, jar http.CookieJar) ([]byte, error) {
	r.logger.Debug("用数据库里的 Cookie 创建浏览器上下文")
	browserContext, err := r.browser.NewContext(playwright.BrowserNewContextOptions{
		StorageState: storageState(jar, session.BaseURL),
	})
	if err != nil {
		return nil, fmt.Errorf("创建浏览器上下文失败: %w", err)
	}
	defer browserContext.Close()
	// 新建页面
	r.logger.Debug("新建页面")
	page, err := browserContext.NewPage()
	if err != nil {
		return nil, fmt.Errorf("新建页面失败: %w", err)
	}
	defer page.Close()
	// 访问微博主页实现 Cookie 刷新
	r.logger.Debug("访问微博主页")
	_, err = page.Goto(session.BaseURL.String())
	if err != nil {
		return nil, fmt.Errorf("访问微博主页失败: %w", err)
	}
	// 轮询等待页面加载后获取 Cookie
	r.logger.Debug("轮询等待页面加载")
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("获取 Cookie 超时: %w", ctx.Err())
		case <-ticker.C:
			r.logger.Debug("开始获取 Cookie")
			pwCookies, err := browserContext.Cookies(session.BaseURL.String())
			if err != nil {
				return nil, fmt.Errorf("获取 Cookie 失败: %w", err)
			}
			var hasToken bool
			for _, c := range pwCookies {
				if c.Name == "XSRF-TOKEN" {
					hasToken = true
					break
				}
			}
			// 缺少 XSRF-TOKEN：页面还没把登录态写全，下一轮再看
			if !hasToken {
				r.logger.Debug("缺少 XSRF-TOKEN")
				continue
			}
			// 刷新后的 Cookie 写回数据库
			jar.SetCookies(session.BaseURL, httpCookies(pwCookies))
			r.logger.Debug("主页截图")
			b, err := page.Screenshot()
			if err != nil {
				return nil, fmt.Errorf("主页截图失败: %w", err)
			}
			return b, nil
		}
	}
}

// Refresh 实现 cookie.Refresher：访问主页刷新 Cookie，并把截图上传到七牛。
//
// 错误原样交给 KeepaliveCookieJar：它会在 Run 里 panic，由 go-cron 收回。
func (r *Runner) Refresh(ctx context.Context, jar http.CookieJar) error {
	img, err := r.screenshot(ctx, jar)
	if err != nil {
		return err
	}
	if r.options.Qiniu == nil {
		r.logger.Debug("未配置七牛，跳过截屏上传")
		return nil
	}
	objectName := time.Now().Format("weibo/2006_01_02_15_04_05.jpg")
	err = r.options.Qiniu.Upload(ctx, bytes.NewReader(img), objectName)
	if err != nil {
		return fmt.Errorf("截屏上传失败: %w", err)
	}
	r.logger.Debugf("微博刷新成功 (https://yun.nana7mi.link/%s)", objectName)
	err = r.options.Qiniu.DeleteAfterDays(ctx, objectName, 3)
	if err != nil {
		return fmt.Errorf("定时删除失败: %w", err)
	}
	return nil
}

var _ cookie.Refresher = (*Runner)(nil)

// SetLogin 把登录拿到的 Cookie 写进监控正在用的 jar
func (r *Runner) SetLogin(pcs []playwright.Cookie) error {
	r.jar.SetCookies(session.BaseURL, httpCookies(pcs))
	if err := r.jar.Flush(); err != nil {
		return fmt.Errorf("保存登录态失败: %w", err)
	}
	return nil
}

// transferAssets 把博文及 Reply 链里的资源链接转存到七牛，不改变博客里的原链接。
// 单个资源失败只记日志，不影响这条博文通知。
func (r *Runner) transferAssets(ctx context.Context, blog *model.Blog) {
	if r.options.Qiniu == nil {
		return
	}
	for cur := blog; cur != nil; cur = cur.Reply {
		for _, asset := range cur.Assets {
			if asset == "" {
				continue
			}
			if _, err := r.options.Qiniu.FetchURL(ctx, asset, ""); err != nil {
				r.logger.WithError(err).Error("转存资源失败", "url", asset)
				continue
			}
			r.logger.Debug("资源已转存", "url", asset)
		}
	}
}

// archiveStart 是要保存的微博的发布时间下限（东八区 2027-01-01 00:00）。
var archiveStart = time.Date(2027, time.January, 1, 0, 0, 0, 0, time.FixedZone("UTC+8", 8*60*60))

// keepArchive 从 resp.Data.List 中原地移除 archiveStart 之前发布的微博。
// 时间解析失败的记录也移除并记日志，避免把不确定日期的微博写进下一年度的库。
func (r *Runner) keepArchive(resp *MymlogResponse) {
	resp.Data.List = slices.DeleteFunc(resp.Data.List, func(mblog Mblog) bool {
		published, err := time.Parse(time.RubyDate, mblog.CreatedAt)
		if err != nil {
			r.logger.WithError(err).WithField("mid", mblog.Mid).Error("解析发布时间失败")
			return true
		}
		return published.Before(archiveStart)
	})
}

// Run 运行一次
func (r *Runner) Run(ctx context.Context) []Mblog {
	r.logger.Debug("获取微博")
	resp, err := GetMymlog(ctx, r.jar, r.options.Weibo)
	if err != nil {
		if r.throttler.Record() {
			r.logger.WithError(err).Error("获取微博失败")
		}
		return nil
	}
	r.keepArchive(&resp)
	lastIdx := -1
	for i := range resp.Data.List {
		if resp.Data.List[i].IsTop != 1 {
			lastIdx = i
			break
		}
	}
	for i := range resp.Data.List {
		// 当前博文未保存则写入数据库，会比较编辑次数是否有差异，如果有差异会重新写入
		mblog := &resp.Data.List[i]
		result := r.db.Scopes(mblog.Match).Limit(1).Find(&model.Blog{})
		if result.Error != nil {
			r.logger.WithError(result.Error).Error("查询微博失败")
			continue
		}
		// 已经保存过则跳过
		if result.RowsAffected != 0 {
			continue
		}
		blog := mblog.ToBlog(ctx, r.jar, strconv.Itoa(r.options.Weibo))
		r.logger.Info(blog)
		// 先入库。只有保存成功才转存资源、推送，并更新托盘菜单的「最新微博」。
		if err := r.db.Create(blog).Error; err != nil {
			r.logger.WithError(err).Error("保存微博失败")
			continue
		}
		// Create 后 Reply 被清空，只留下 ReplyID。保存成功后按 ReplyID 从数据库取回整条链。
		chain, chainErr := blog.Chain(r.db)
		if chainErr != nil {
			// 链可能只查到一半，但博文本体还在，继续用已取到的部分。
			r.logger.WithError(chainErr).Error("查询关联博文失败")
		}
		blog = chain
		if i == lastIdx {
			r.setLastBlog(blog)
		}
		// 把资源转存到七牛，不改变原链接。
		go r.transferAssets(ctx, blog)
		// 通过钉钉和链接推送微博
		go r.PushDingTalk(ctx, blog)
		go r.PushWorkflow(ctx, blog)
	}
	// 评论刷新池只跟踪 mymlog 前五条。空列表不动，保留上一次的跟踪
	r.updateCommentTargets(resp.Data.List)
	// 最近一轮的非置顶博文由 Runner 自己维护。本轮新博文已在上面的 ToBlog 中建好并缓存
	r.updateLastBlog(ctx, resp.Data.List)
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
