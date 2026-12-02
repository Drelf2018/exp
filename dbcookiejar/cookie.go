package dbcookiejar

import (
	"net/http"
	"strings"
	"time"
)

// Cookie 是 http.Cookie 在数据库中的持久化记录。
//
// 主键 (domain, path, name) 与标准库 cookiejar 中定义的唯一键名规则一致。
//
// MaxAge 会按当前时间折算进 Expires，原值不入库。
//
// HostOnly 为真时 Domain 只是当时的请求主机，重放时必须按 host-only 还原，不能再作为 Domain 属性下发。
//
// 其余字段来自 http.Cookie 同名字段，但不包含用来解析的原始字符串字段。
type Cookie struct {
	Domain string `gorm:"primaryKey;size:253"`
	Path   string `gorm:"primaryKey;size:255"`
	Name   string `gorm:"primaryKey;size:128"`

	Value       string
	Quoted      bool
	Expires     time.Time
	Secure      bool
	HttpOnly    bool
	HostOnly    bool
	SameSite    http.SameSite
	Partitioned bool
}

// Cookie 把落库记录还原成 http.Cookie
func (c *Cookie) Cookie() *http.Cookie {
	domain := c.Domain
	if c.HostOnly {
		domain = ""
	}
	return &http.Cookie{
		Name:        c.Name,
		Value:       c.Value,
		Quoted:      c.Quoted,
		Path:        c.Path,
		Domain:      domain,
		Expires:     c.Expires,
		Secure:      c.Secure,
		HttpOnly:    c.HttpOnly,
		SameSite:    c.SameSite,
		Partitioned: c.Partitioned,
	}
}

// defaultPath 按 RFC 6265 从请求路径推导默认的 Cookie 路径
func defaultPath(path string) string {
	if len(path) == 0 || path[0] != '/' {
		return "/" // Path is empty or malformed.
	}

	i := strings.LastIndex(path, "/") // Path starts with "/", so i != -1.
	if i == 0 {
		return "/" // Path has the form "/abc".
	}
	return path[:i] // Path is either of form "/abc/xyz" or "/abc/xyz/".
}

// resolveDomain 推出落库用的域，以及这条 Cookie 是不是 host-only
func resolveDomain(host string, c *http.Cookie) (domain string, hostOnly bool) {
	// 没有 Domain 属性就是 host-only，域取请求主机
	if c.Domain == "" {
		return strings.ToLower(host), true
	}
	return strings.ToLower(strings.TrimPrefix(c.Domain, ".")), false
}

// resolveExpiry 按 RFC 6265 §5.3 把 MaxAge 和 Expires 合成绝对时间，deleted 表示立即删除
func resolveExpiry(c *http.Cookie, now time.Time) (expires time.Time, deleted bool) {
	switch {
	case c.MaxAge < 0:
		return time.Time{}, true
	case c.MaxAge > 0:
		return now.Add(time.Duration(c.MaxAge) * time.Second), false
	case !c.Expires.IsZero() && !c.Expires.After(now):
		return time.Time{}, true
	default:
		return c.Expires, false
	}
}

// cookieKey 是 Cookie 的落库主键 (domain, path, name)，与标准库 cookiejar 的唯一键一致
type cookieKey struct{ domain, path, name string }

// prepare 把一条 Set-Cookie 归一化成落库记录，row 为 nil 表示删除，ok 为 false 表示不属于当前主机
func prepare(host, requestPath string, c *http.Cookie, now time.Time) (key cookieKey, row *Cookie, ok bool) {
	domain, hostOnly := resolveDomain(host, c)
	if !hostOnly && host != domain && !strings.HasSuffix(host, "."+domain) {
		return cookieKey{}, nil, false
	}

	path := c.Path
	if path == "" || path[0] != '/' {
		path = defaultPath(requestPath)
	}

	key = cookieKey{domain: domain, path: path, name: c.Name}

	expires, deleted := resolveExpiry(c, now)
	if deleted {
		return key, nil, true
	}
	return key, &Cookie{
		Domain:      key.domain,
		Path:        key.path,
		Name:        c.Name,
		Value:       c.Value,
		Quoted:      c.Quoted,
		Expires:     expires,
		Secure:      c.Secure,
		HttpOnly:    c.HttpOnly,
		HostOnly:    hostOnly,
		SameSite:    c.SameSite,
		Partitioned: c.Partitioned,
	}, true
}
