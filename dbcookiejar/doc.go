// Package dbcookiejar 是基于 GORM 的 http.CookieJar 实现。
//
// 它把 Cookie 交给标准库 cookiejar 做匹配，同时把完整记录排进待写队列，
// 由 Flush 按主键增量写入数据库，启动时用 Load 或 LoadAll 读回内存。
//
// Jar 实现了 http.CookieJar，可以直接挂到 http.Client 上：
//
//	jar, err := dbcookiejar.New(db)
//	if err != nil {
//		return err
//	}
//	defer jar.Flush()
//
//	if err := jar.LoadAll(); err != nil {
//		return err
//	}
//	client := &http.Client{Jar: jar}
//
// 它同时实现了 go-cron 的 ErrorJob 和 NamedJob，可以直接作为定时任务：
//
//	c := cron.New()
//	if _, err = c.AddJob("*/5 * * * *", jar); err != nil {
//		return err
//	}
//	c.Start()
package dbcookiejar
