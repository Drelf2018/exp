package dbcookiejar

import (
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// newTestDB 开一个独立的内存数据库给单个测试用。
//
// sqlite 的 :memory: 每个连接都是一个独立的库，所以要把连接池收到 1，
// 否则 gorm 换连接时测试会随机看不到自己刚写的数据。
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatalf("打开 sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("取出 *sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// newTestJar 在独立的内存数据库上新开一个 Jar。
func newTestJar(t *testing.T, opts ...option) (*Jar, *gorm.DB) {
	t.Helper()

	db := newTestDB(t)
	jar, err := New(db, opts...)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}
	return jar, db
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()

	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("解析 URL %q: %v", raw, err)
	}
	return u
}

// assertCookies 比较 Cookie 的 name=value 集合。
//
// 标准库的 Cookies 不返回 Path、Domain 这些属性，所以这里只比 name=value；
// Path、Secure、Domain 这些属性要靠不同 URL 查询的结果来间接验证。
func assertCookies(t *testing.T, got []*http.Cookie, want map[string]string) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("Cookie = %v, 期望 %v", cookiePairs(got), want)
	}
	for _, c := range got {
		w, ok := want[c.Name]
		if !ok {
			t.Fatalf("多出了 Cookie %q: %v", c.Name, cookiePairs(got))
		}
		if c.Value != w {
			t.Fatalf("Cookie %q = %q, 期望 %q", c.Name, c.Value, w)
		}
	}
}

func cookiePairs(cookies []*http.Cookie) []string {
	out := make([]string, 0, len(cookies))
	for _, c := range cookies {
		out = append(out, c.Name+"="+c.Value)
	}
	return out
}

// insertRows 直接把落库记录写进数据库，模拟上次进程退出前落下的数据。
func insertRows(t *testing.T, db *gorm.DB, rows ...*Cookie) {
	t.Helper()

	if len(rows) == 0 {
		return
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("写入 Cookie 行: %v", err)
	}
}

// readRows 按主键读出库里的所有记录。
func readRows(t *testing.T, jar *Jar) map[cookieKey]*Cookie {
	t.Helper()

	var rows []*Cookie
	if err := jar.base.Find(&rows).Error; err != nil {
		t.Fatalf("读取 Cookie 记录: %v", err)
	}
	out := make(map[cookieKey]*Cookie, len(rows))
	for _, r := range rows {
		out[cookieKey{domain: r.Domain, path: r.Path, name: r.Name}] = r
	}
	return out
}

// TestSetCookiesPendingKey 待写记录要用 Cookie 自己的 Path，并且带上完整三元组
func TestSetCookiesPendingKey(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	d := &Jar{mem: jar}

	u := &url.URL{Scheme: "https", Host: "a.example.com", Path: "/"}
	d.SetCookies(u, []*http.Cookie{{Name: "a", Value: "1", Path: "/api"}})

	want := cookieKey{domain: "a.example.com", path: "/api", name: "a"}
	got, ok := d.pending[want]
	if !ok {
		t.Fatalf("pending 里没有 %+v，实际是 %+v", want, d.pending)
	}
	if got == nil || got.Value != "1" {
		t.Errorf("pending 里没带上完整 Cookie: %+v", got)
	}
	if _, ok := d.pending[cookieKey{domain: "a.example.com", path: "/", name: "a"}]; ok {
		t.Errorf("不该用请求的 / 作为键")
	}

	// Path 为空时按 RFC 6265 推导，落库记录也要用推导后的值
	d.SetCookies(u, []*http.Cookie{{Name: "b", Value: "2"}})
	got, ok = d.pending[cookieKey{domain: "a.example.com", path: "/", name: "b"}]
	if !ok {
		t.Fatalf("Path 为空时没推导出默认路径，实际是 %+v", d.pending)
	}
	if got.Path != "/" {
		t.Errorf("落库的 Path = %q, 期望推导后的 /", got.Path)
	}
}

// TestSetCookiesRejectsForeignDomain 域不匹配的 Cookie 既不该留在内存 Jar，也不该排进待写队列
func TestSetCookiesRejectsForeignDomain(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	d := &Jar{mem: jar}

	u := &url.URL{Scheme: "https", Host: "a.example.com", Path: "/"}
	d.SetCookies(u, []*http.Cookie{{Name: "evil", Value: "1", Domain: ".evil.com", Path: "/"}})

	if got := d.Cookies(u); len(got) != 0 {
		t.Errorf("外来域的 Cookie 不应该进 Jar: %+v", got)
	}
	if len(d.pending) != 0 {
		t.Errorf("外来域的 Cookie 也不该进待写队列: %+v", d.pending)
	}
}

// TestSetCookiesNormalizesMaxAge MaxAge 是相对时间，入队时要折算成绝对的 Expires
func TestSetCookiesNormalizesMaxAge(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	d := &Jar{mem: jar}

	before := time.Now()
	u := &url.URL{Scheme: "https", Host: "a.example.com", Path: "/"}
	d.SetCookies(u, []*http.Cookie{{Name: "k", Value: "v", Path: "/", MaxAge: 3600}})

	c, ok := d.pending[cookieKey{domain: "a.example.com", path: "/", name: "k"}]
	if !ok || c == nil {
		t.Fatalf("pending 里没有记录: %+v", d.pending)
	}
	if diff := c.Expires.Sub(before); diff < 3599*time.Second || diff > 3601*time.Second {
		t.Errorf("Expires - now = %v, 期望约 1 小时", diff)
	}
}

// TestSetCookiesMarksDeletion MaxAge < 0 和已经过期的 Cookie 都要排成删除标记
func TestSetCookiesMarksDeletion(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	d := &Jar{mem: jar}

	u := &url.URL{Scheme: "https", Host: "a.example.com", Path: "/"}
	d.SetCookies(u, []*http.Cookie{
		{Name: "maxage", Value: "1", Path: "/", MaxAge: -1},
		{Name: "expired", Value: "2", Path: "/", Expires: time.Now().Add(-time.Hour)},
	})

	for _, name := range []string{"maxage", "expired"} {
		c, ok := d.pending[cookieKey{domain: "a.example.com", path: "/", name: name}]
		if !ok {
			t.Errorf("pending 里没有 %q 的删除标记", name)
			continue
		}
		if c != nil {
			t.Errorf("%q 应该是删除标记，实际是 %+v", name, c)
		}
	}
}

// TestSetCookiesMaxAgeBeatsExpires 按 RFC 6265 §5.3，有 Max-Age 就不看 Expires
func TestSetCookiesMaxAgeBeatsExpires(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	d := &Jar{mem: jar}

	before := time.Now()
	u := &url.URL{Scheme: "https", Host: "a.example.com", Path: "/"}
	d.SetCookies(u, []*http.Cookie{{
		Name:    "k",
		Value:   "v",
		Path:    "/",
		MaxAge:  600,
		Expires: before.Add(-time.Hour),
	}})

	c, ok := d.pending[cookieKey{domain: "a.example.com", path: "/", name: "k"}]
	if !ok {
		t.Fatalf("pending 里没有记录: %+v", d.pending)
	}
	if c == nil {
		t.Fatal("Max-Age 优先于 Expires，不该被当成删除标记")
	}
	if got := len(jar.Cookies(u)); got != 1 {
		t.Errorf("内存 Jar 里的 Cookie 数 = %d, 期望 1", got)
	}
	if diff := c.Expires.Sub(before); diff < 599*time.Second || diff > 601*time.Second {
		t.Errorf("Expires - now = %v, 期望约 600 秒", diff)
	}
}

// TestDomainChain 域名后缀链要覆盖主机自己和各级上级域名
func TestDomainChain(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"a.example.com", []string{"a.example.com", "example.com"}},
		{"example.com", []string{"example.com"}},
		{"localhost", []string{"localhost"}},
	}
	for _, c := range cases {
		got := domainChain(c.in)
		if len(got) != len(c.want) {
			t.Fatalf("domainChain(%q) = %v, 期望 %v", c.in, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("domainChain(%q)[%d] = %q, 期望 %q", c.in, i, got[i], c.want[i])
			}
		}
	}
}

// TestLoadEmpty 表里没有数据时 Load 不报错，Jar 保持为空
func TestLoadEmpty(t *testing.T) {
	jar, _ := newTestJar(t)

	u := mustURL(t, "https://a.example.com/")
	if err := jar.Load(u); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar.Cookies(u), nil)
}

// TestLoadOnlyDomainChain 只加载目标主机和它的上级域名，兄弟子域和外站的行不能带进来
func TestLoadOnlyDomainChain(t *testing.T) {
	jar, db := newTestJar(t)
	insertRows(t, db,
		&Cookie{Domain: "a.example.com", Path: "/", Name: "host-a", Value: "1"},
		&Cookie{Domain: "example.com", Path: "/", Name: "domain", Value: "2"},
		&Cookie{Domain: "b.example.com", Path: "/", Name: "host-b", Value: "3"},
		&Cookie{Domain: "evil.com", Path: "/", Name: "evil", Value: "4"},
	)

	a := mustURL(t, "https://a.example.com/")
	if err := jar.Load(a); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar.Cookies(a), map[string]string{
		"host-a": "1",
		"domain": "2",
	})

	// 上级域名的 Cookie 对兄弟子域也可见，但兄弟子域自己的 host-only Cookie 不该被 Load 提前塞进内存
	b := mustURL(t, "https://b.example.com/")
	assertCookies(t, jar.Cookies(b), map[string]string{"domain": "2"})
}

// TestLoadKeepsPath 行里的 Path 要原样交给内存 Jar，否则 Cookie 会被放到错误的路径上
func TestLoadKeepsPath(t *testing.T) {
	jar, db := newTestJar(t)
	insertRows(t, db,
		&Cookie{Domain: "a.example.com", Path: "/", Name: "root", Value: "1"},
		&Cookie{Domain: "a.example.com", Path: "/api", Name: "scoped", Value: "2"},
	)

	u := mustURL(t, "https://a.example.com/")
	if err := jar.Load(u); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar.Cookies(u), map[string]string{"root": "1"})
	assertCookies(t, jar.Cookies(mustURL(t, "https://a.example.com/api/x")), map[string]string{
		"root":   "1",
		"scoped": "2",
	})
}

// TestLoadKeepsSecure 行里的 Secure 要还原，http 请求不能带上它
func TestLoadKeepsSecure(t *testing.T) {
	jar, db := newTestJar(t)
	insertRows(t, db,
		&Cookie{Domain: "a.example.com", Path: "/", Name: "plain", Value: "1"},
		&Cookie{Domain: "a.example.com", Path: "/", Name: "secure", Value: "2", Secure: true},
	)

	if err := jar.Load(mustURL(t, "https://a.example.com/")); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar.Cookies(mustURL(t, "https://a.example.com/")), map[string]string{
		"plain":  "1",
		"secure": "2",
	})
	assertCookies(t, jar.Cookies(mustURL(t, "http://a.example.com/")), map[string]string{"plain": "1"})
}

// TestLoadDropsExpired 已经过期的行不会进入内存 Jar，没有过期时间的是 session Cookie
func TestLoadDropsExpired(t *testing.T) {
	jar, db := newTestJar(t)
	insertRows(t, db,
		&Cookie{Domain: "a.example.com", Path: "/", Name: "expired", Value: "1", Expires: time.Now().Add(-time.Hour)},
		&Cookie{Domain: "a.example.com", Path: "/", Name: "alive", Value: "3", Expires: time.Now().Add(time.Hour)},
		&Cookie{Domain: "a.example.com", Path: "/", Name: "session", Value: "4"},
	)

	u := mustURL(t, "https://a.example.com/")
	if err := jar.Load(u); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar.Cookies(u), map[string]string{
		"alive":   "3",
		"session": "4",
	})
}

// TestLoadDoesNotQueueWrites Load 只读数据库，不该往待写队列里塞东西，
// 否则 Load 完的 Flush 会白白重写一遍。
func TestLoadDoesNotQueueWrites(t *testing.T) {
	jar, db := newTestJar(t)
	insertRows(t, db, &Cookie{Domain: "a.example.com", Path: "/", Name: "k", Value: "v"})

	if err := jar.Load(mustURL(t, "https://a.example.com/")); err != nil {
		t.Fatalf("Load: %v", err)
	}

	jar.pendingMu.Lock()
	defer jar.pendingMu.Unlock()
	if len(jar.pending) != 0 {
		t.Fatalf("Load 之后 pending = %v, 期望为空", jar.pending)
	}
}

// TestLoadOverridesMemory 同一个 Cookie 以数据库为准，Jar 里其它的 Cookie 保留
func TestLoadOverridesMemory(t *testing.T) {
	jar, db := newTestJar(t)
	u := mustURL(t, "https://a.example.com/")

	// 模拟本次进程里已经拿到过旧值
	jar.SetCookies(u, []*http.Cookie{
		{Name: "SESSDATA", Value: "memory", Path: "/"},
		{Name: "keep", Value: "1", Path: "/"},
	})

	insertRows(t, db, &Cookie{Domain: "a.example.com", Path: "/", Name: "SESSDATA", Value: "database"})
	if err := jar.Load(u); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar.Cookies(u), map[string]string{
		"SESSDATA": "database",
		"keep":     "1",
	})
}

// TestLoadIdempotent 重复 Load 结果不变，也不会出现重复的 Cookie
func TestLoadIdempotent(t *testing.T) {
	jar, db := newTestJar(t)
	insertRows(t, db,
		&Cookie{Domain: "a.example.com", Path: "/", Name: "k", Value: "v"},
		&Cookie{Domain: "example.com", Path: "/", Name: "d", Value: "w"},
	)

	u := mustURL(t, "https://a.example.com/")
	for range 3 {
		if err := jar.Load(u); err != nil {
			t.Fatalf("Load: %v", err)
		}
	}
	assertCookies(t, jar.Cookies(u), map[string]string{
		"k": "v",
		"d": "w",
	})
}

// TestLoadHostWithPort 带端口时按主机名匹配，不受端口影响
func TestLoadHostWithPort(t *testing.T) {
	jar, db := newTestJar(t)
	insertRows(t, db, &Cookie{Domain: "a.example.com", Path: "/", Name: "k", Value: "v"})

	u := mustURL(t, "https://a.example.com:8443/")
	if err := jar.Load(u); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar.Cookies(u), map[string]string{"k": "v"})
}

// TestLoadErrorKeepsMemory 查询失败要返回错误，并且不能破坏内存里已有的 Cookie
func TestLoadErrorKeepsMemory(t *testing.T) {
	jar, db := newTestJar(t)
	u := mustURL(t, "https://a.example.com/")
	jar.SetCookies(u, []*http.Cookie{{Name: "k", Value: "v", Path: "/"}})

	if err := db.Migrator().DropTable(&Cookie{}); err != nil {
		t.Fatalf("删表: %v", err)
	}
	if err := jar.Load(u); err == nil {
		t.Fatal("表不存在时 Load 应该返回错误")
	}
	assertCookies(t, jar.Cookies(u), map[string]string{"k": "v"})
}

// TestLoadWithTableName 配置了表名时要从那张表读，默认表不该被顺带建出来
func TestLoadWithTableName(t *testing.T) {
	jar, db := newTestJar(t, WithTableName("bili_cookies"))

	if !db.Migrator().HasTable("bili_cookies") {
		t.Fatal("没有创建 bili_cookies 表")
	}
	if db.Migrator().HasTable("cookies") {
		t.Error("配置了表名却还是建了默认的 cookies 表")
	}
	if err := db.Table("bili_cookies").Create(&Cookie{Domain: "a.example.com", Path: "/", Name: "k", Value: "v"}).Error; err != nil {
		t.Fatalf("写入 Cookie 行: %v", err)
	}

	u := mustURL(t, "https://a.example.com/")
	if err := jar.Load(u); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar.Cookies(u), map[string]string{"k": "v"})
}

// recordingJar 记下 Load 交给内存层的那批 Cookie，用来直接检查字段有没有搬全。
type recordingJar struct {
	seen []*http.Cookie
}

func (r *recordingJar) SetCookies(_ *url.URL, cookies []*http.Cookie) {
	r.seen = append(r.seen, cookies...)
}

func (r *recordingJar) Cookies(*url.URL) []*http.Cookie { return nil }

// TestLoadKeepsAllFields 落库记录的每个字段都要还原到内存层
func TestLoadKeepsAllFields(t *testing.T) {
	rec := new(recordingJar)
	jar, db := newTestJar(t, WithJar(rec))

	expires := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	insertRows(t, db, &Cookie{
		Domain:      "example.com",
		Path:        "/api",
		Name:        "SESSDATA",
		Value:       "abc",
		Quoted:      true,
		Expires:     expires,
		Secure:      true,
		HttpOnly:    true,
		SameSite:    http.SameSiteLaxMode,
		Partitioned: true,
	})

	if err := jar.Load(mustURL(t, "https://a.example.com/")); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(rec.seen) != 1 {
		t.Fatalf("Load 交给内存层的 Cookie 数量 = %d, 期望 1: %v", len(rec.seen), cookiePairs(rec.seen))
	}

	got := rec.seen[0]
	if got.Name != "SESSDATA" || got.Value != "abc" {
		t.Errorf("Name/Value = %q/%q, 期望 SESSDATA/abc", got.Name, got.Value)
	}
	if got.Domain != "example.com" {
		t.Errorf("Domain = %q, 期望落库时的 example.com", got.Domain)
	}
	if got.Path != "/api" {
		t.Errorf("Path = %q, 期望 /api", got.Path)
	}
	if !got.Quoted {
		t.Error("Quoted 丢了")
	}
	if !got.Expires.Equal(expires) {
		t.Errorf("Expires = %v, 期望 %v", got.Expires, expires)
	}
	if !got.Secure {
		t.Error("Secure 丢了")
	}
	if !got.HttpOnly {
		t.Error("HttpOnly 丢了")
	}
	if got.SameSite != http.SameSiteLaxMode {
		t.Errorf("SameSite = %v, 期望 SameSiteLaxMode", got.SameSite)
	}
	if !got.Partitioned {
		t.Error("Partitioned 丢了")
	}
}

// TestLoadAll 把所有站点的 Cookie 都读回内存
func TestLoadAll(t *testing.T) {
	jar, db := newTestJar(t)

	if err := jar.LoadAll(); err != nil {
		t.Fatalf("空库 LoadAll: %v", err)
	}

	insertRows(t, db,
		&Cookie{Domain: "a.example.com", Path: "/", Name: "k", Value: "v"},
		&Cookie{Domain: "b.example.com", Path: "/api", Name: "k2", Value: "v2"},
		&Cookie{Domain: "example.com", Path: "/", Name: "d", Value: "w"},
	)
	if err := jar.LoadAll(); err != nil {
		t.Fatalf("LoadAll: %v", err)
	}

	assertCookies(t, jar.Cookies(mustURL(t, "https://a.example.com/")), map[string]string{
		"k": "v",
		"d": "w",
	})
	assertCookies(t, jar.Cookies(mustURL(t, "https://b.example.com/api/x")), map[string]string{
		"k2": "v2",
		"d":  "w",
	})
	assertCookies(t, jar.Cookies(mustURL(t, "https://other.org/")), nil)

	if err := db.Migrator().DropTable(&Cookie{}); err != nil {
		t.Fatalf("删表: %v", err)
	}
	if err := jar.LoadAll(); err == nil {
		t.Fatal("表不存在时 LoadAll 应该返回错误")
	}
}

// TestFlushNoPending 没有待写记录时 Flush 不报错
func TestFlushNoPending(t *testing.T) {
	jar, _ := newTestJar(t)
	if err := jar.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
}

// TestFlushRoundTrip 落库再 Load 回来，Path、Domain、Secure 这些属性都不能丢
func TestFlushRoundTrip(t *testing.T) {
	db := newTestDB(t)
	jar, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}

	u := mustURL(t, "https://a.example.com/")
	expires := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	jar.SetCookies(u, []*http.Cookie{
		{Name: "root", Value: "1", Path: "/"},
		{Name: "scoped", Value: "2", Path: "/api", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode},
		{Name: "domain", Value: "3", Path: "/", Domain: ".example.com", Expires: expires},
	})
	if err := jar.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	rows := readRows(t, jar)
	if len(rows) != 3 {
		t.Fatalf("落库记录数 = %d, 期望 3: %+v", len(rows), rows)
	}

	scoped := rows[cookieKey{domain: "a.example.com", path: "/api", name: "scoped"}]
	if scoped == nil {
		t.Fatal("没有 /api 下的 scoped 记录")
	}
	if !scoped.Secure || !scoped.HttpOnly || scoped.SameSite != http.SameSiteLaxMode {
		t.Errorf("属性没落库: %+v", scoped)
	}

	domain := rows[cookieKey{domain: "example.com", path: "/", name: "domain"}]
	if domain == nil {
		t.Fatalf("Domain 没按有效域落库: %+v", rows)
	}
	if domain.Expires.Unix() != expires.Unix() {
		t.Errorf("Expires = %v, 期望 %v", domain.Expires, expires)
	}

	// 模拟重启，同一个库上新建 Jar 再 Load
	jar2, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}
	if err := jar2.Load(u); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar2.Cookies(u), map[string]string{"root": "1", "domain": "3"})
	assertCookies(t, jar2.Cookies(mustURL(t, "https://a.example.com/api/x")), map[string]string{
		"root":   "1",
		"scoped": "2",
		"domain": "3",
	})
	assertCookies(t, jar2.Cookies(mustURL(t, "http://a.example.com/api/x")), map[string]string{
		"root":   "1",
		"domain": "3", // Secure 的 scoped 不该跟着 http 走
	})
}

// TestFlushDeletes 删除要把记录删掉，删不存在的记录也不能报错
func TestFlushDeletes(t *testing.T) {
	db := newTestDB(t)
	jar, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}
	u := mustURL(t, "https://a.example.com/")

	jar.SetCookies(u, []*http.Cookie{{Name: "ghost", Value: "x", Path: "/", MaxAge: -1}})
	if err := jar.Flush(); err != nil {
		t.Fatalf("删不存在的记录报错了: %v", err)
	}

	jar.SetCookies(u, []*http.Cookie{{Name: "k", Value: "v", Path: "/"}})
	if err := jar.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if rows := readRows(t, jar); len(rows) != 1 {
		t.Fatalf("落库记录数 = %d, 期望 1: %+v", len(rows), rows)
	}

	jar.SetCookies(u, []*http.Cookie{{Name: "k", Value: "", Path: "/", MaxAge: -1}})
	if err := jar.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if rows := readRows(t, jar); len(rows) != 0 {
		t.Fatalf("删除后还剩 %d 条记录: %+v", len(rows), rows)
	}

	jar2, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}
	if err := jar2.Load(u); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar2.Cookies(u), nil)
}

// TestFlushSameNameDifferentPath 同名不同 Path 是两条记录，不能互相覆盖
func TestFlushSameNameDifferentPath(t *testing.T) {
	db := newTestDB(t)
	jar, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}

	u := mustURL(t, "https://a.example.com/")
	jar.SetCookies(u, []*http.Cookie{
		{Name: "k", Value: "root", Path: "/"},
		{Name: "k", Value: "api", Path: "/api"},
	})
	if err := jar.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if rows := readRows(t, jar); len(rows) != 2 {
		t.Fatalf("落库记录数 = %d, 期望 2: %+v", len(rows), rows)
	}

	jar2, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}
	if err := jar2.Load(u); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar2.Cookies(u), map[string]string{"k": "root"})

	got := jar2.Cookies(mustURL(t, "https://a.example.com/api/x"))
	if len(got) != 2 || got[0].Value != "api" || got[1].Value != "root" {
		t.Errorf("同名不同 Path = %v, 期望 [api root]", cookiePairs(got))
	}
}

// TestFlushDomainCookie Domain=.example.com 要按 example.com 落库，兄弟子域也能用
func TestFlushDomainCookie(t *testing.T) {
	db := newTestDB(t)
	jar, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}

	u := mustURL(t, "https://a.example.com/")
	jar.SetCookies(u, []*http.Cookie{{Name: "d", Value: "v", Path: "/", Domain: ".example.com"}})
	if err := jar.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if _, ok := readRows(t, jar)[cookieKey{domain: "example.com", path: "/", name: "d"}]; !ok {
		t.Fatalf("Domain 没按有效域落库: %+v", readRows(t, jar))
	}

	b := mustURL(t, "https://b.example.com/")
	jar2, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}
	if err := jar2.Load(b); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar2.Cookies(b), map[string]string{"d": "v"})
}

// TestFlushOverwrites 同一个主键只保留最后一次的值
func TestFlushOverwrites(t *testing.T) {
	db := newTestDB(t)
	jar, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}

	u := mustURL(t, "https://a.example.com/")
	jar.SetCookies(u, []*http.Cookie{{Name: "k", Value: "v1", Path: "/"}})
	if err := jar.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	jar.SetCookies(u, []*http.Cookie{{Name: "k", Value: "v2", Path: "/"}})
	if err := jar.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	rows := readRows(t, jar)
	row, ok := rows[cookieKey{domain: "a.example.com", path: "/", name: "k"}]
	if !ok || len(rows) != 1 {
		t.Fatalf("覆盖后 = %+v, 期望只有一份", rows)
	}
	if row.Value != "v2" {
		t.Errorf("Value = %q, 期望 v2", row.Value)
	}
}

// TestFlushWithTableName 配置了表名就写到那张表，Load 也从那张表读
func TestFlushWithTableName(t *testing.T) {
	db := newTestDB(t)
	jar, err := New(db, WithTableName("bili_cookies"))
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}

	u := mustURL(t, "https://a.example.com/")
	jar.SetCookies(u, []*http.Cookie{{Name: "k", Value: "v", Path: "/"}})
	if err := jar.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if rows := readRows(t, jar); len(rows) != 1 {
		t.Fatalf("落库记录数 = %d, 期望 1: %+v", len(rows), rows)
	}
	if db.Migrator().HasTable("cookies") {
		t.Error("配置了表名却还是写了默认的 cookies 表")
	}

	jar2, err := New(db, WithTableName("bili_cookies"))
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}
	if err := jar2.Load(u); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar2.Cookies(u), map[string]string{"k": "v"})

	// 配置表名时删除也要落在同一张表上
	jar2.SetCookies(u, []*http.Cookie{{Name: "k", Value: "", Path: "/", MaxAge: -1}})
	if err := jar2.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if rows := readRows(t, jar2); len(rows) != 0 {
		t.Fatalf("删除后还剩 %d 条记录: %+v", len(rows), rows)
	}
}

// TestFlushMaxAgeDoesNotRenew MaxAge 落库后是绝对时间，重启重放不能续命
func TestFlushMaxAgeDoesNotRenew(t *testing.T) {
	db := newTestDB(t)
	jar, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}

	u := mustURL(t, "https://a.example.com/")
	start := time.Now()
	jar.SetCookies(u, []*http.Cookie{{Name: "k", Value: "v", Path: "/", MaxAge: 1}})
	if err := jar.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	row, ok := readRows(t, jar)[cookieKey{domain: "a.example.com", path: "/", name: "k"}]
	if !ok {
		t.Fatal("没有落库")
	}
	if diff := row.Expires.Sub(start); diff < 500*time.Millisecond || diff > 2*time.Second {
		t.Errorf("Expires - start = %v, 期望约 1 秒", diff)
	}

	// 还没到期，重启后应该还在
	jar2, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}
	if err := jar2.Load(u); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar2.Cookies(u), map[string]string{"k": "v"})

	// 到期后再重启，不能因为重放 MaxAge 又续上一秒
	time.Sleep(1200 * time.Millisecond)

	jar3, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}
	if err := jar3.Load(u); err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertCookies(t, jar3.Cookies(u), nil)
}

// TestFlushErrorRequeues 落库失败要把记录留在队列里，恢复后还能重试成功
func TestFlushErrorRequeues(t *testing.T) {
	db := newTestDB(t)
	jar, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}

	u := mustURL(t, "https://a.example.com/")
	jar.SetCookies(u, []*http.Cookie{{Name: "k", Value: "v", Path: "/"}})

	if err := db.Migrator().DropTable(&Cookie{}); err != nil {
		t.Fatalf("删表: %v", err)
	}
	if err := jar.Flush(); err == nil {
		t.Fatal("表不存在时 Flush 应该返回错误")
	}

	if err := jar.base.AutoMigrate(&Cookie{}); err != nil {
		t.Fatalf("重建表: %v", err)
	}
	if err := jar.Flush(); err != nil {
		t.Fatalf("重试 Flush: %v", err)
	}
	if rows := readRows(t, jar); len(rows) != 1 {
		t.Fatalf("重试后记录数 = %d, 期望 1: %+v", len(rows), rows)
	}
}

// TestFlushLargeBatch 超过单条语句变量上限时也要能分批落库、分批删除
func TestFlushLargeBatch(t *testing.T) {
	jar, _ := newTestJar(t)
	u := mustURL(t, "https://a.example.com/")

	const n = 4000
	cookies := make([]*http.Cookie, 0, n)
	for i := 0; i < n; i++ {
		cookies = append(cookies, &http.Cookie{Name: fmt.Sprintf("k%d", i), Value: "v", Path: "/"})
	}
	jar.SetCookies(u, cookies)

	if err := jar.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if rows := readRows(t, jar); len(rows) != n {
		t.Fatalf("落库记录数 = %d, 期望 %d", len(rows), n)
	}

	for i := range cookies {
		cookies[i].MaxAge = -1
	}
	jar.SetCookies(u, cookies)
	if err := jar.Flush(); err != nil {
		t.Fatalf("Flush 删除: %v", err)
	}
	if rows := readRows(t, jar); len(rows) != 0 {
		t.Fatalf("删除后还剩 %d 条记录", len(rows))
	}
}

// TestFlushHostOnly host-only 的 Cookie 重启后不能跑到子域，域 Cookie 可以
func TestFlushHostOnly(t *testing.T) {
	db := newTestDB(t)
	jar, err := New(db)
	if err != nil {
		t.Fatalf("新建 Jar: %v", err)
	}

	u := mustURL(t, "https://a.example.com/")
	jar.SetCookies(u, []*http.Cookie{
		{Name: "host", Value: "1", Path: "/"},
		{Name: "dom", Value: "2", Path: "/", Domain: ".example.com"},
	})
	if err := jar.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	rows := readRows(t, jar)
	if row := rows[cookieKey{domain: "a.example.com", path: "/", name: "host"}]; row == nil || !row.HostOnly {
		t.Fatalf("host-only 没记下来: %+v", rows)
	}
	if row := rows[cookieKey{domain: "example.com", path: "/", name: "dom"}]; row == nil || row.HostOnly {
		t.Fatalf("域 Cookie 被记成 host-only: %+v", rows)
	}

	sub := mustURL(t, "https://b.a.example.com/")
	for _, load := range []func() error{
		func() error {
			j, err := New(db)
			if err != nil {
				return err
			}
			if err := j.Load(u); err != nil {
				return err
			}
			assertCookies(t, j.Cookies(u), map[string]string{"host": "1", "dom": "2"})
			assertCookies(t, j.Cookies(sub), map[string]string{"dom": "2"})
			return nil
		},
		func() error {
			j, err := New(db)
			if err != nil {
				return err
			}
			if err := j.LoadAll(); err != nil {
				return err
			}
			assertCookies(t, j.Cookies(u), map[string]string{"host": "1", "dom": "2"})
			assertCookies(t, j.Cookies(sub), map[string]string{"dom": "2"})
			return nil
		},
	} {
		if err := load(); err != nil {
			t.Fatalf("重放: %v", err)
		}
	}
}
