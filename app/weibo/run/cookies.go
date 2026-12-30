package run

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/Drelf2018/exp/dbcookiejar"
	"github.com/Drelf2018/exp/model"
	"github.com/glebarez/sqlite"
	"github.com/playwright-community/playwright-go"
	"gorm.io/gorm"
)

// ErrNoLogin 表示数据库里还没有登录态，需要先在托盘菜单里登录。
var ErrNoLogin = errors.New("还没有登录态，请先在托盘菜单里登录")

// storageState 把数据库读回的内存 CookieJar 转成 Playwright 的 StorageState，
// 让浏览器带着同一份登录态打开主页。
func storageState(jar http.CookieJar, u *url.URL) *playwright.OptionalStorageState {
	homepage := u.String()
	cookies := make([]playwright.OptionalCookie, 0, 32)
	for _, c := range jar.Cookies(u) {
		path := c.Path
		if path == "" {
			path = "/"
		}
		// 会话 Cookie 用 -1 表示不过期
		expires := float64(-1)
		if !c.Expires.IsZero() {
			expires = float64(c.Expires.Unix())
		}
		oc := playwright.OptionalCookie{
			Name:     c.Name,
			Value:    c.Value,
			Expires:  new(expires),
			HttpOnly: new(c.HttpOnly),
			Secure:   new(c.Secure),
		}
		// Playwright 要求 url 与 domain+path 二选一：两者同时给会报
		// "Cookie should have either url or path"。dbcookiejar.Cookies() 不保留
		// domain/path（Domain 为空），所以这里统一走 URL 分支、不再设 Path。
		if c.Domain == "" {
			oc.URL = new(homepage)
		} else {
			oc.Domain = new(c.Domain)
			oc.Path = new(path)
		}
		if ss := playwrightSameSite(c.SameSite); ss != nil {
			oc.SameSite = ss
		}
		cookies = append(cookies, oc)
	}
	return &playwright.OptionalStorageState{Cookies: cookies}
}

// playwrightSameSite 把 http.Cookie 的 SameSite 转成 Playwright 的枚举
func playwrightSameSite(s http.SameSite) *playwright.SameSiteAttribute {
	switch s {
	case http.SameSiteStrictMode:
		return playwright.SameSiteAttributeStrict
	case http.SameSiteLaxMode:
		return playwright.SameSiteAttributeLax
	case http.SameSiteNoneMode:
		return playwright.SameSiteAttributeNone
	}
	return nil
}

// httpCookies 把浏览器里的 Cookie 转成 http.Cookie，交给 dbcookiejar 落库
func httpCookies(pcs []playwright.Cookie) []*http.Cookie {
	cookies := make([]*http.Cookie, 0, len(pcs))
	for _, pc := range pcs {
		c := &http.Cookie{
			Name:     pc.Name,
			Value:    pc.Value,
			Domain:   pc.Domain,
			Path:     pc.Path,
			HttpOnly: pc.HttpOnly,
			Secure:   pc.Secure,
		}
		if pc.Expires > 0 {
			c.Expires = time.Unix(int64(pc.Expires), 0)
		}
		if pc.SameSite != nil {
			switch *pc.SameSite {
			case "Strict":
				c.SameSite = http.SameSiteStrictMode
			case "Lax":
				c.SameSite = http.SameSiteLaxMode
			case "None":
				c.SameSite = http.SameSiteNoneMode
			}
		}
		cookies = append(cookies, c)
	}
	return cookies
}

// openDB 打开数据库并迁移博文模型
func openDB(dsn string) (*gorm.DB, error) {
	db, err := gorm.Open(sqlite.Open(dsn))
	if err != nil {
		return nil, fmt.Errorf("初始化数据库失败: %w", err)
	}
	if err := db.AutoMigrate(&model.Blog{}); err != nil {
		return nil, fmt.Errorf("自动迁移模型失败: %w", err)
	}
	return db, nil
}

// loadJar 从数据库把 Cookie 读回内存 jar
func loadJar(db *gorm.DB) (*dbcookiejar.Jar, error) {
	jar, err := dbcookiejar.New(db)
	if err != nil {
		return nil, fmt.Errorf("初始化 CookieJar 失败: %w", err)
	}
	if err := jar.LoadAll(); err != nil {
		return nil, fmt.Errorf("读取 Cookie 失败: %w", err)
	}
	return jar, nil
}

// StoreLogin 在没有运行中的监控时把登录拿到的 Cookie 直接写进数据库
func StoreLogin(dsn string, pcs []playwright.Cookie) error {
	db, err := openDB(dsn)
	if err != nil {
		return err
	}
	jar, err := loadJar(db)
	if err != nil {
		return err
	}
	jar.SetCookies(session.BaseURL, httpCookies(pcs))
	if err := jar.Flush(); err != nil {
		return fmt.Errorf("保存登录态失败: %w", err)
	}
	return nil
}
