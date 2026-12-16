package run

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/Drelf2018/req/cookie"
	"github.com/playwright-community/playwright-go"
)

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
