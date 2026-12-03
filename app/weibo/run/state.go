package run

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/playwright-community/playwright-go"
)

// ReloadState 从 state 文件重建 CookieJar 并替换运行中的那份。
//
// 托盘登录成功后调用它：登录写下的新 state.json 不必等到下一次 Cookie 保活或重启，
// 正在轮询的下一次 Runner.Run 就会用上新的登录态。
//
// 目前 currentJar 的读写还没有加锁，并发保护之后补。
func ReloadState(state string) error {
	jar, err := loadJar(state)
	if err != nil {
		return err
	}
	currentJar = jar
	return nil
}

// loadJar 从 Playwright 的 storage state 文件重建 http.CookieJar。
//
// 与 Screenshot 里从浏览器上下文取 Cookie 的做法不同，这里直接读文件；Cookies 按各自的
// domain/path 存放，所以发往 weibo.com 的请求仍然只会带上浏览器会带的那部分。
func loadJar(state string) (http.CookieJar, error) {
	b, err := os.ReadFile(state)
	if err != nil {
		return nil, fmt.Errorf("读取浏览器状态失败: %w", err)
	}
	var storage playwright.OptionalStorageState
	if err := json.Unmarshal(b, &storage); err != nil {
		return nil, fmt.Errorf("反序列化浏览器状态失败: %w", err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("创建 CookieJar 失败: %w", err)
	}
	for _, c := range storage.Cookies {
		path := "/"
		if c.Path != nil && *c.Path != "" {
			path = *c.Path
		}
		host := session.BaseURL.Host
		if c.Domain != nil && *c.Domain != "" {
			host = strings.TrimPrefix(*c.Domain, ".")
		}
		u := &url.URL{Scheme: "https", Host: host, Path: path}
		cookie := &http.Cookie{
			Name:  c.Name,
			Value: c.Value,
			Path:  path,
		}
		if c.Domain != nil {
			cookie.Domain = *c.Domain
		}
		if c.Expires != nil && *c.Expires > 0 {
			cookie.Expires = time.Unix(int64(*c.Expires), 0)
		}
		if c.HttpOnly != nil {
			cookie.HttpOnly = *c.HttpOnly
		}
		if c.Secure != nil {
			cookie.Secure = *c.Secure
		}
		if c.SameSite != nil {
			switch string(*c.SameSite) {
			case "Strict":
				cookie.SameSite = http.SameSiteStrictMode
			case "Lax":
				cookie.SameSite = http.SameSiteLaxMode
			case "None":
				cookie.SameSite = http.SameSiteNoneMode
			}
		}
		jar.SetCookies(u, []*http.Cookie{cookie})
	}
	return jar, nil
}
