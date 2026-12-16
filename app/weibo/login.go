//go:build windows

package main

// 登录：打开一个有头浏览器窗口，用户在这个浏览器里完成登录；准备就绪后新建一个空白窗口，
// 程序把浏览器此刻保存的 Cookie 取出来，交给调用者写进数据库。
//
// 登录态存在 blogs.db 里（Runner.SetLogin / run.StoreLogin），不再落 state.json。

import (
	"fmt"
	"sync"

	"github.com/playwright-community/playwright-go"
)

// login 打开有头浏览器等待用户登录，返回登录后浏览器里保存的 Cookie。
func login() ([]playwright.Cookie, error) {
	// 初始化浏览器
	err := playwright.Install()
	if err != nil {
		return nil, fmt.Errorf("安装 playwright 失败: %w", err)
	}
	pw, err := playwright.Run()
	if err != nil {
		return nil, fmt.Errorf("启动 playwright 失败: %w", err)
	}
	defer pw.Stop()

	browser, err := pw.Chromium.Launch(playwright.BrowserTypeLaunchOptions{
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
		Headless: playwright.Bool(false),
	})
	if err != nil {
		return nil, fmt.Errorf("启动 Chromium 浏览器失败: %w", err)
	}
	defer browser.Close()

	// 新建上下文
	browserContext, err := browser.NewContext()
	if err != nil {
		return nil, fmt.Errorf("获取浏览器上下文失败: %w", err)
	}
	defer browserContext.Close()

	// 新建页面
	page, err := browserContext.NewPage()
	if err != nil {
		return nil, fmt.Errorf("新建页面失败: %w", err)
	}
	defer page.Close()

	// 访问微博主页登录
	if _, err = page.Goto("https://weibo.com"); err != nil {
		return nil, fmt.Errorf("访问微博主页失败: %w", err)
	}

	// 等待登录：用户准备就绪后新建一个空白窗口，就认为登录完成。
	disconnected := make(chan struct{})
	var once sync.Once
	browserContext.OnPage(func(p playwright.Page) {
		if p.URL() == "chrome://newtab/" {
			// 每开一个新页面都会走这里，而 close 只能关一次。
			once.Do(func() { close(disconnected) })
		}
	})
	<-disconnected

	// 取出登录后的 Cookie，交给调用者写进数据库
	cookies, err := browserContext.Cookies("https://weibo.com/")
	if err != nil {
		return nil, fmt.Errorf("获取浏览器 Cookie 失败: %w", err)
	}
	return cookies, nil
}
