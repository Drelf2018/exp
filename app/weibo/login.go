//go:build windows

package main

// 登录：打开一个有头浏览器窗口，用户在这个浏览器里完成登录；准备就绪后新建一个空白窗口，
// 程序把此时的用户信息数据保存到本地文件。
//
// 行为与已经被移除的命令行入口里的登录动作一致，只是登录态写去哪里由调用者给，
// 不再依赖某个包级全局配置。
//
// login 只负责浏览器交互和落盘；调用者在成功后还要调用 run.ReloadState，把这份新登录态
// 装进运行中的 CookieJar，否则健康的轮询仍会继续用旧 jar。

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"

	"github.com/playwright-community/playwright-go"
)

// login 打开有头浏览器等待用户登录，然后把 storage state 写到 state。
func login(state string) error {
	// 初始化浏览器
	err := playwright.Install()
	if err != nil {
		return fmt.Errorf("安装 playwright 失败: %w", err)
	}
	pw, err := playwright.Run()
	if err != nil {
		return fmt.Errorf("启动 playwright 失败: %w", err)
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
		return fmt.Errorf("启动 Chromium 浏览器失败: %w", err)
	}
	defer browser.Close()

	// 新建上下文
	browserContext, err := browser.NewContext()
	if err != nil {
		return fmt.Errorf("获取浏览器上下文失败: %w", err)
	}
	defer browserContext.Close()

	// 新建页面
	page, err := browserContext.NewPage()
	if err != nil {
		return fmt.Errorf("新建页面失败: %w", err)
	}
	defer page.Close()

	// 访问微博主页登录
	if _, err = page.Goto("https://weibo.com"); err != nil {
		return fmt.Errorf("访问微博主页失败: %w", err)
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

	// 保存状态
	storage, err := browserContext.StorageState()
	if err != nil {
		return fmt.Errorf("获取浏览器状态失败: %w", err)
	}
	b, err := json.Marshal(storage)
	if err != nil {
		return fmt.Errorf("序列化浏览器状态失败: %w", err)
	}
	if err := os.WriteFile(state, b, 0o600); err != nil {
		return fmt.Errorf("写入浏览器状态失败: %w", err)
	}
	return nil
}
