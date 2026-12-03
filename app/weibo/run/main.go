package run

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strconv"
	"time"

	"github.com/Drelf2018/exp/app/weibo/config"
	"github.com/Drelf2018/exp/hook"
	"github.com/Drelf2018/exp/model"
	"github.com/Drelf2018/exp/qiniu"
	"github.com/Drelf2018/req/method"
	"github.com/playwright-community/playwright-go"
	"github.com/robfig/cron/v3"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"

	sloglogrus "github.com/samber/slog-logrus/v2"
)

var (
	logger  *logrus.Logger
	entry   *logrus.Entry
	browser playwright.Browser
	// currentJar 是运行中的请求使用的 CookieJar。登录成功后由 ReloadState 直接替换，
	// 让健康的轮询不必重启就能用上新登录态。并发访问的保护之后再补。
	currentJar http.CookieJar
)

var throttler = NewErrorThrottler(3, 25*time.Second, 10*time.Minute)

// Runner 是已经完成启动、正在（或准备进入）轮询的监控实例。
//
// Start 负责所有可能失败的初始化；成功后由调用者反复调用 Run，每次拉取一轮。
// 这样托盘侧不需要再猜初始化什么时候会失败，也不需要退避重试。
type Runner struct {
	options *config.Options
	db      *gorm.DB
}

// Screenshot 访问主页并截图
func Screenshot(ctx context.Context, homepage string, state string) ([]byte, http.CookieJar, error) {
	logger.Debug("读取浏览器状态")
	b, err := os.ReadFile(state)
	if err != nil {
		return nil, nil, fmt.Errorf("读取浏览器状态失败: %w", err)
	}
	logger.Debug("反序列化浏览器状态")
	var storageState playwright.OptionalStorageState
	err = json.Unmarshal(b, &storageState)
	if err != nil {
		return nil, nil, fmt.Errorf("反序列化浏览器状态失败: %w", err)
	}
	logger.Debug("创建浏览器上下文")
	browserContext, err := browser.NewContext(playwright.BrowserNewContextOptions{StorageState: &storageState})
	if err != nil {
		return nil, nil, fmt.Errorf("创建浏览器上下文失败: %w", err)
	}
	defer browserContext.Close()
	// 新建页面
	logger.Debug("新建页面")
	page, err := browserContext.NewPage()
	if err != nil {
		return nil, nil, fmt.Errorf("新建页面失败: %w", err)
	}
	defer page.Close()
	// 访问微博主页实现 Cookie 刷新
	logger.Debug("访问微博主页")
	_, err = page.Goto(homepage)
	if err != nil {
		return nil, nil, fmt.Errorf("访问微博主页失败: %w", err)
	}
	// 轮询等待页面加载后获取 Cookie
	logger.Debug("轮询等待页面加载")
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, nil, fmt.Errorf("获取 Cookie 超时: %w", ctx.Err())
		case <-ticker.C:
			logger.Debug("开始获取 Cookie")
			pwCookies, err := browserContext.Cookies(homepage)
			if err != nil {
				return nil, nil, fmt.Errorf("获取 Cookie 失败: %w", err)
			}
			var hasToken bool
			cookies := make([]*http.Cookie, 0, len(pwCookies))
			for _, cookie := range pwCookies {
				logger.Debugln(cookie.Name, "=", cookie.Value)
				if cookie.Name == "XSRF-TOKEN" {
					hasToken = true
				}
				cookies = append(cookies, &http.Cookie{Name: cookie.Name, Value: cookie.Value})
			}
			// 缺少 XSRF-TOKEN
			if !hasToken {
				logger.Debug("缺少 XSRF-TOKEN")
				continue
			}
			// 保存状态
			storage, err := browserContext.StorageState()
			if err != nil {
				return nil, nil, fmt.Errorf("获取浏览器状态失败: %w", err)
			}
			b, err := json.Marshal(storage)
			if err != nil {
				return nil, nil, fmt.Errorf("序列化浏览器状态失败: %w", err)
			}
			err = os.WriteFile(state, b, 0o600)
			if err != nil {
				return nil, nil, fmt.Errorf("写入浏览器状态失败: %w", err)
			}
			logger.Debug("验证 Cookie")
			jar, err := cookiejar.New(nil)
			if err != nil {
				return nil, nil, fmt.Errorf("创建 CookieJar 失败: %w", err)
			}
			jar.SetCookies(session.BaseURL, cookies)
			logger.Debug("主页截图")
			img, err := page.Screenshot()
			if err != nil {
				return nil, jar, err
			}
			return img, jar, nil
		}
	}
}

// Start 完成所有可能失败的初始化；成功之后由调用者反复调用 Run。
//
// 失败时会把已经启动的浏览器和 Playwright 收掉，并把 cron 留到数据库就绪之后才启动，
// 避免一次失败的启动留下还在跑的后台任务。
func Start(ctx context.Context, options *config.Options) (_ *Runner, err error) {
	// 初始化日志
	level, err := logrus.ParseLevel(options.Logger.Level)
	if err != nil {
		return nil, fmt.Errorf("日志等级错误: %w", err)
	}
	ding := hook.NewDingTalkHook(options.DingTalk)
	logger = hook.New(level, hook.NewDailyFileHook(options.Logger.Filename), ding)
	entry = ding.Bind(logger)
	// 初始化浏览器
	logger.Debug("安装 playwright")
	err = playwright.Install(&playwright.RunOptions{
		Verbose: true,
		Logger:  slog.New(sloglogrus.Option{Logger: logger}.NewLogrusHandler()),
	})
	if err != nil {
		return nil, fmt.Errorf("安装 playwright 失败: %w", err)
	}
	logger.Debug("启动 playwright")
	pw, err := playwright.Run()
	if err != nil {
		return nil, fmt.Errorf("启动 playwright 失败: %w", err)
	}
	logger.Debug("启动 Chromium 浏览器")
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
		return nil, fmt.Errorf("启动浏览器失败: %w", err)
	}
	// 启动失败时把浏览器和 Playwright 收掉；成功时它们留给后续的 Run 一直使用。
	defer func() {
		if err == nil {
			return
		}
		if e := b.Close(); e != nil {
			logger.WithError(e).Warn("关闭浏览器失败")
		}
		if e := pw.Stop(); e != nil {
			logger.WithError(e).Warn("停止 playwright 失败")
		}
	}()
	browser = b
	logger.Debug("初始化 Cookie")
	_, currentJar, err = Screenshot(ctx, session.BaseURL.String(), options.State)
	if currentJar == nil {
		return nil, fmt.Errorf("获取 Cookie 失败: %w", err)
	}
	_, err = GetMymlog(ctx, options.Weibo, currentJar)
	if err != nil {
		return nil, fmt.Errorf("验证 Cookie 失败: %w", err)
	}
	logger.Debugln("开启 Cookie 保活:", options.Crontab)
	c := cron.New()
	_, err = c.AddFunc(options.Crontab, func() {
		img, c, err := Screenshot(ctx, session.BaseURL.String(), options.State)
		if c != nil {
			currentJar = c
		}
		if err != nil {
			if c == nil {
				entry.WithError(err).Error("微博保活失败")
			} else {
				entry.WithError(err).Error("微博截图失败")
			}
			return
		}
		objectName := time.Now().Format("weibo/2006_01_02_15_04_05.jpg")
		err = options.Qiniu.Upload(ctx, bytes.NewReader(img), objectName)
		if err != nil {
			entry.WithError(err).Error("截屏上传失败")
		} else {
			logger.Debugf("微博刷新成功 (https://yun.nana7mi.link/%s)", objectName)
			err = options.Qiniu.DeleteAfterDays(ctx, objectName, 3)
			if err != nil {
				entry.WithError(err).Error("定时删除失败")
			}
		}
	})
	if err != nil {
		return nil, fmt.Errorf("添加任务失败: %w", err)
	}
	// 初始化数据库
	logger.Debug("初始化数据库")
	db, err := options.Database.Open(&model.Blog{})
	if err != nil {
		return nil, fmt.Errorf("初始化数据库失败: %w", err)
	}
	// 数据库就绪后再启动保活，避免 Start 失败时留下一个还在跑的 cron。
	c.Start()
	return &Runner{options: options, db: db}, nil
}

// collectAssets 把博文及其回复里的资源链接复制成一份快照。
//
// 转存是异步的，而 db.Create 的 BeforeCreate 会修改 blog.Reply；先复制出链接，
// 让 goroutine 只读这份快照，避免和落库过程并发读写同一个 Blog。
func collectAssets(blog *model.Blog) []string {
	assets := append([]string(nil), blog.Assets...)
	if blog.Reply != nil {
		assets = append(assets, collectAssets(blog.Reply)...)
	}
	return assets
}

// transferAssets 把资源链接转存到七牛，不改变博客里的原链接。
// 单个资源失败只记日志，不影响这条博文继续入库和通知。
func transferAssets(ctx context.Context, bucket *qiniu.Bucket, assets []string) {
	if bucket == nil {
		return
	}
	for _, asset := range assets {
		if asset == "" {
			continue
		}
		if _, err := bucket.FetchURL(ctx, asset, ""); err != nil {
			entry.WithError(err).Error("转存资源失败", "url", asset)
			continue
		}
		logger.Debug("资源已转存", "url", asset)
	}
}

func notice(ctx context.Context, opts *config.Options, send model.Blog) {
	p := &send
	// 微博对于用户点赞的微博，会把原微博直接返回，不带有本博主的信息，
	// 这会导致读者理解成其他博主的动态，所以我们需要获取本博主信息，将点赞包装一层
	if send.Type == "like" {
		wrapper := &model.Blog{
			UID:       strconv.Itoa(opts.Weibo),
			URL:       send.URL,
			Time:      send.Time,
			Plaintext: send.Title,
			Extra:     map[string]any{},
		}
		// 完善本博主信息，并且将其点赞的微博作为回复包装一层
		SetProfileInfo(ctx, wrapper, currentJar)
		wrapper.Reply, p = p, wrapper
	}
	// 发送卡片失败则退避为发送链接
	err := SendActionCard(ctx, opts.DingTalk, p)
	if err != nil {
		entry.WithError(err).Error("发送卡片失败")
		err = SendLink(ctx, opts.DingTalk, p)
		if err != nil {
			entry.WithError(err).Error("发送链接失败")
		}
	}
	// 推送微博
	r, err := method.NewJSONReader(p)
	if err != nil {
		entry.WithError(err).Error("序列化微博失败")
	}
	resp, err := http.Post(opts.PushURL, "application/json", r)
	if err != nil {
		entry.WithError(err).Error("推送微博失败")
		return
	}
	resp.Body.Close()
}

// Run 运行一次。
func (m *Runner) Run(ctx context.Context, now time.Time) []Mblog {
	r, err := GetMymlog(ctx, m.options.Weibo, currentJar)
	if err != nil {
		if throttler.RecordError(now) {
			entry.WithError(err).Error("获取微博失败")
		} else {
			logger.WithError(err).Error("获取微博失败")
		}
		return nil
	}
	for _, mblog := range r.Data.List {
		blog := mblog.ToBlog()
		// 当前博文未保存则写入数据库，会比较编辑次数是否有差异，如果有差异会重新写入
		result := m.db.Scopes(blog.Match).Limit(1).Find(&model.Blog{})
		if result.Error != nil {
			entry.WithError(result.Error).Error("查询微博失败")
			continue
		}
		// 已经保存过则跳过
		if result.RowsAffected != 0 {
			continue
		}
		// 完善博主信息
		SetProfileInfo(ctx, blog, currentJar)
		// 把资源转存到七牛，不改变原链接。先快照链接，避免和 db.Create 的 BeforeCreate 竞争。
		go transferAssets(ctx, m.options.Qiniu, collectAssets(blog))
		// 通过钉钉和链接推送微博
		go notice(ctx, m.options, *blog)
		// 写入数据库
		logger.Info(blog)
		err := m.db.Create(blog).Error
		if err != nil {
			entry.WithError(err).Error("保存微博失败")
		}
	}
	return r.Data.List
}
