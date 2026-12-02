package dbcookiejar

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/netresearch/go-cron"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Jar 在数据库中读写 Cookie。
//
// 初始化时如果表不存在会自动创建并迁移，已有数据要用 Load 按站点读回内存。
//
// 调用 Cookies 时，会直接从内存 CookieJar 快速读取。
//
// 调用 SetCookies 时，会把 Cookie 交给内存 CookieJar，同时把完整记录排进待写队列，并把 MaxAge 折算成 Expires。
//
// 调用 Flush 时，才按主键把队列里的记录写入或删除，避免每次 Set-Cookie 都写库。
type Jar struct {
	mem http.CookieJar // 内存 CookieJar

	base *gorm.DB // 已经绑定好表名或模型的查询句柄，初始化结束后只读

	pending   map[cookieKey]*Cookie // 待落库的记录，nil 表示删除
	pendingMu sync.Mutex            // 保护 pending

	flushMu sync.Mutex // 保护 Flush 的并发调用
}

// SetCookies 交给内存 CookieJar 处理，丢弃跨域的 Cookie，再把剩下的按主键排进待写队列。
//
// MaxAge 是相对当前时间的，会被折算成绝对的 Expires，原值不入库。
// 否则每次 Load 重放都会把它重新算成「现在 + MaxAge」，等于永不过期。
func (j *Jar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.mem.SetCookies(u, cookies)

	now := time.Now()
	host := strings.ToLower(u.Hostname())

	j.pendingMu.Lock()
	defer j.pendingMu.Unlock()
	if j.pending == nil {
		j.pending = make(map[cookieKey]*Cookie, 64)
	}

	for _, c := range cookies {
		key, row, ok := prepare(host, u.Path, c, now)
		if !ok {
			continue
		}
		j.pending[key] = row
	}
}

// Cookies 直接从内存 CookieJar 快速读取
func (j *Jar) Cookies(u *url.URL) []*http.Cookie {
	return j.mem.Cookies(u)
}

var _ http.CookieJar = (*Jar)(nil)

// domainChain 返回某个主机可能匹配的域名后缀链。
//
//	domainChain("a.example.com") → ["a.example.com", "example.com"]
func domainChain(host string) []string {
	parts := strings.Split(host, ".")
	if len(parts) < 2 {
		return []string{host}
	}
	chain := make([]string, 0, len(parts)-1)
	for i := 0; i < len(parts)-1; i++ {
		chain = append(chain, strings.Join(parts[i:], "."))
	}
	return chain
}

// loadRows 按 domain 分组重放，host-only 的 Cookie 必须放回它自己的主机
func (j *Jar) loadRows(rows []*Cookie) {
	grouped := make(map[string][]*http.Cookie, 8)
	for _, r := range rows {
		if r.Domain == "" {
			continue
		}
		grouped[r.Domain] = append(grouped[r.Domain], r.Cookie())
	}
	for domain, cookies := range grouped {
		j.mem.SetCookies(&url.URL{Scheme: "https", Host: domain, Path: "/"}, cookies)
	}
}

// Load 把某个站点的 Cookie 从数据库读回内存 CookieJar，通常在启动时调用
func (j *Jar) Load(u *url.URL) error {
	var rows []*Cookie
	domains := domainChain(strings.ToLower(u.Hostname()))
	tx := j.base.Where("domain IN ?", domains).Find(&rows)
	if tx.Error != nil {
		return tx.Error
	}
	j.loadRows(rows)
	return nil
}

// LoadAll 把数据库里所有站点的 Cookie 读回内存 CookieJar，通常在启动时调用
func (j *Jar) LoadAll() error {
	var rows []*Cookie
	tx := j.base.Find(&rows)
	if tx.Error != nil {
		return tx.Error
	}
	j.loadRows(rows)
	return nil
}

// Flush 把待写队列落库
func (j *Jar) Flush() error {
	j.flushMu.Lock()
	defer j.flushMu.Unlock()

	j.pendingMu.Lock()
	pending := j.pending
	j.pending = make(map[cookieKey]*Cookie, len(pending))
	j.pendingMu.Unlock()

	if len(pending) == 0 {
		return nil
	}

	var (
		deletes []*Cookie
		rows    []*Cookie
	)
	for k, c := range pending {
		if c != nil {
			rows = append(rows, c)
		} else {
			deletes = append(deletes, &Cookie{Domain: k.domain, Path: k.path, Name: k.name})
		}
	}

	// sqlite 单条语句最多 32766 个变量，行有 10 列，一批 500 行足够安全
	const batchSize = 500

	err := j.base.Transaction(func(tx *gorm.DB) error {
		for start := 0; start < len(deletes); start += batchSize {
			batch := deletes[start:min(start+batchSize, len(deletes))]
			if err := tx.Delete(&batch).Error; err != nil {
				return err
			}
		}
		for start := 0; start < len(rows); start += batchSize {
			batch := rows[start:min(start+batchSize, len(rows))]
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&batch).Error; err != nil {
				return err
			}
		}
		return nil
	})

	// 把没写成功的记录放回队列，但不覆盖期间 SetCookies 写入的新值
	if err != nil {
		j.pendingMu.Lock()
		for k, c := range pending {
			if _, ok := j.pending[k]; !ok {
				j.pending[k] = c
			}
		}
		j.pendingMu.Unlock()
	}
	return err
}

// Run 用来运行 cron 定时任务
func (j *Jar) Run() {
	if err := j.Flush(); err != nil {
		panic(err)
	}
}

// RunE 用来运行 cron 定时任务
func (j *Jar) RunE() error {
	return j.Flush()
}

var _ cron.ErrorJob = (*Jar)(nil)

// Name 会获取内存 CookieJar 的名称并添加前缀，否则返回固定名称
func (j *Jar) Name() string {
	if namer, ok := j.mem.(interface{ Name() string }); ok {
		return "flush_" + namer.Name()
	}
	return "flush"
}

var _ cron.NamedJob = (*Jar)(nil)

// option 用于在 New 里配置 Jar
type option func(*Jar) error

// WithTableName 指定落库使用的表名
func WithTableName(name string) option {
	return func(j *Jar) error {
		if name != "" {
			j.base = j.base.Table(name)
		}
		return nil
	}
}

// WithJar 指定内存层的 http.CookieJar
func WithJar(jar http.CookieJar) option {
	return func(j *Jar) error {
		j.mem = jar
		return nil
	}
}

// New 新建一个自带内存 CookieJar 的 Jar，并自动建表。
//
// 如果不提供内存 CookieJar，会默认使用 cookiejar.New(nil) 生成。
func New(db *gorm.DB, opts ...option) (*Jar, error) {
	// 先用模型兜底，想换表名的 Option 直接在这个句柄上改
	j := &Jar{
		base:    db.Model(&Cookie{}),
		pending: make(map[cookieKey]*Cookie, 64),
	}

	for _, o := range opts {
		err := o(j)
		if err != nil {
			return nil, err
		}
	}

	if j.mem == nil {
		jar, err := cookiejar.New(nil)
		if err != nil {
			return nil, err
		}
		j.mem = jar
	}

	if err := j.base.AutoMigrate(&Cookie{}); err != nil {
		return nil, err
	}
	j.base = j.base.Session(&gorm.Session{})

	return j, nil
}
