package dbcookiejar

import (
	"net/http"
	"testing"
	"time"
)

// TestDefaultPath 默认路径按 RFC 6265 §5.1.4 从请求路径推导
func TestDefaultPath(t *testing.T) {
	cases := []struct{ in, want string }{
		{"/a/b/c", "/a/b"},
		{"/a", "/"},
		{"/", "/"},
		{"", "/"},
		{"a/b", "/"},
	}
	for _, c := range cases {
		if got := defaultPath(c.in); got != c.want {
			t.Errorf("defaultPath(%q) = %q, 期望 %q", c.in, got, c.want)
		}
	}
}

// TestCookieRoundTrip 落库记录要能还原回等价的 http.Cookie
func TestCookieRoundTrip(t *testing.T) {
	in := &http.Cookie{
		Name:     "SESSDATA",
		Value:    "abc",
		Path:     "/api",
		Domain:   ".Example.COM",
		MaxAge:   3600,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
	before := time.Now()
	_, row, ok := prepare("a.example.com", in.Path, in, before)
	if !ok || row == nil {
		t.Fatalf("prepare 没有产出记录: ok = %v, row = %v", ok, row)
	}

	if row.Domain != "example.com" {
		t.Errorf("Domain = %q, 期望去掉前导点并转小写", row.Domain)
	}
	if row.Name != "SESSDATA" || row.Path != "/api" || row.Value != "abc" {
		t.Errorf("基本字段没搬对: %+v", row)
	}
	if !row.Secure || !row.HttpOnly || row.SameSite != http.SameSiteLaxMode {
		t.Errorf("属性字段没搬对: %+v", row)
	}

	// MaxAge 是相对时间，落库要折算成绝对的 Expires
	if diff := row.Expires.Sub(before); diff < 3599*time.Second || diff > 3601*time.Second {
		t.Errorf("Expires - now = %v, 期望约 1 小时", diff)
	}

	back := row.Cookie()
	if back.Name != in.Name || back.Value != in.Value || back.Path != in.Path ||
		back.Domain != "example.com" || back.MaxAge != 0 ||
		back.Secure != in.Secure || back.HttpOnly != in.HttpOnly || back.SameSite != in.SameSite {
		t.Errorf("往返后不一致: %+v", back)
	}
	if !back.Expires.Equal(row.Expires) {
		t.Errorf("Expires = %v, 期望 %v", back.Expires, row.Expires)
	}

	// 没有 Domain 时用请求主机兜底
	fallback := &http.Cookie{Name: "k", Path: "/"}
	_, row, ok = prepare("a.example.com", fallback.Path, fallback, time.Now())
	if !ok || row == nil {
		t.Fatalf("prepare 没有产出记录: ok = %v, row = %v", ok, row)
	}
	if row.Domain != "a.example.com" {
		t.Errorf("Domain = %q, 期望回落到请求主机", row.Domain)
	}
}
