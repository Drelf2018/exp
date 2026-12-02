package qiniu

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// 固定哈希值，确保 Go 与 TypeScript 实现使用同一算法。
const (
	hashA1 = "c22fea5" // SHA-256("a=1")[:7]
	hashAB = "8e85be5" // SHA-256("a=1&b=2")[:7]
	hashAA = "5a65481" // SHA-256("a=1&a=2")[:7]
	hashX1 = "1f206b1" // SHA-256("x=1")[:7]
)

var shortHashPattern = regexp.MustCompile(`^[0-9a-f]{7}$`)

func TestRawQuery(t *testing.T) {
	u, _ := url.Parse("https://wx4.sinaimg.cn/abc.jpg?x=1#section")
	fmt.Printf("u.RawQuery: %v\n", u.RawQuery)
}

func TestQueryToHashEmpty(t *testing.T) {
	for _, rawQuery := range []string{"", "?", "&&", "&"} {
		hash, err := QueryToHash(rawQuery)
		if err != nil {
			t.Fatalf("queryToHash(%q) returned error: %v", rawQuery, err)
		}
		if hash != "" {
			t.Fatalf("queryToHash(%q) = %q, want empty", rawQuery, hash)
		}
	}
}

func TestQueryToHash(t *testing.T) {
	tests := []struct {
		name     string
		rawQuery string
		want     string
	}{
		{name: "single", rawQuery: "a=1", want: hashA1},
		{name: "keys sorted", rawQuery: "b=2&a=1", want: hashAB},
		{name: "values sorted", rawQuery: "a=2&a=1", want: hashAA},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := QueryToHash(tt.rawQuery)
			if err != nil {
				t.Fatalf("queryToHash(%q) returned error: %v", tt.rawQuery, err)
			}
			if got != tt.want {
				t.Fatalf("queryToHash(%q) = %q, want %q", tt.rawQuery, got, tt.want)
			}
		})
	}
}

func TestQueryToHashOrderIndependent(t *testing.T) {
	pairs := [][2]string{
		{"b=2&a=1", "a=1&b=2"},
		{"a=2&a=1", "a=1&a=2"},
		{"a=1+2", "a=1%202"},
	}
	for _, pair := range pairs {
		left, err := QueryToHash(pair[0])
		if err != nil {
			t.Fatalf("queryToHash(%q) returned error: %v", pair[0], err)
		}
		right, err := QueryToHash(pair[1])
		if err != nil {
			t.Fatalf("queryToHash(%q) returned error: %v", pair[1], err)
		}
		if left != right {
			t.Fatalf("queryToHash(%q) = %q, queryToHash(%q) = %q; want equal", pair[0], left, pair[1], right)
		}
	}
}

func TestQueryToHashFormat(t *testing.T) {
	hash, err := QueryToHash("a=1")
	if err != nil {
		t.Fatalf("queryToHash returned error: %v", err)
	}
	if len(hash) != 7 {
		t.Fatalf("hash length = %d, want 7", len(hash))
	}
	if !shortHashPattern.MatchString(hash) {
		t.Fatalf("hash %q does not match %s", hash, shortHashPattern)
	}
}

func TestQueryToHashErrors(t *testing.T) {
	for _, rawQuery := range []string{
		"a=%zz",   // 非法百分号编码
		"a=%FF",   // 非法 UTF-8
		"a=1;b=2", // Go 1.17+ 不再接受分号分隔
	} {
		hash, err := QueryToHash(rawQuery)
		if err == nil {
			t.Fatalf("queryToHash(%q) returned nil error", rawQuery)
		}
		if hash != "" {
			t.Fatalf("queryToHash(%q) = %q on error, want empty", rawQuery, hash)
		}
	}
}

func TestURLToKey(t *testing.T) {
	tests := []struct {
		name   string
		rawURL string
		want   string
	}{
		{
			name:   "https without query",
			rawURL: "https://wx4.sinaimg.cn/abc.jpg",
			want:   "https/wx4.sinaimg.cn/abc.jpg",
		},
		{
			name:   "http without query",
			rawURL: "http://wx4.sinaimg.cn/abc.jpg",
			want:   "http/wx4.sinaimg.cn/abc.jpg",
		},
		{
			name:   "uppercase scheme and host",
			rawURL: "HTTPS://WX4.SINAIMG.CN/abc.jpg",
			want:   "https/wx4.sinaimg.cn/abc.jpg",
		},
		{
			name:   "query keys sorted",
			rawURL: "https://wx4.sinaimg.cn/abc.jpg?b=2&a=1",
			want:   "https/wx4.sinaimg.cn/abc.jpg@" + hashAB,
		},
		{
			name:   "query already sorted",
			rawURL: "https://wx4.sinaimg.cn/abc.jpg?a=1&b=2",
			want:   "https/wx4.sinaimg.cn/abc.jpg@" + hashAB,
		},
		{
			name:   "repeated query values sorted",
			rawURL: "https://wx4.sinaimg.cn/abc.jpg?a=2&a=1",
			want:   "https/wx4.sinaimg.cn/abc.jpg@" + hashAA,
		},
		{
			name:   "empty query",
			rawURL: "https://example.com/a.jpg?",
			want:   "https/example.com/a.jpg",
		},
		{
			name:   "fragment dropped",
			rawURL: "https://wx4.sinaimg.cn/abc.jpg?x=1#section",
			want:   "https/wx4.sinaimg.cn/abc.jpg@" + hashX1,
		},
		{
			name:   "fragment without query",
			rawURL: "https://example.com/a.jpg#section",
			want:   "https/example.com/a.jpg",
		},
		{
			name:   "question mark inside fragment",
			rawURL: "https://example.com/a.jpg#section?x=1",
			want:   "https/example.com/a.jpg",
		},
		{
			name:   "consecutive and edge slashes",
			rawURL: "https://wx4.sinaimg.cn//a///b/",
			want:   "https/wx4.sinaimg.cn/a/b",
		},
		{
			name:   "host and query only",
			rawURL: "https://wx4.sinaimg.cn?x=1",
			want:   "https/wx4.sinaimg.cn@" + hashX1,
		},
		{
			name:   "https default port",
			rawURL: "https://example.com:443/a.jpg",
			want:   "https/example.com/a.jpg",
		},
		{
			name:   "http default port",
			rawURL: "http://example.com:80/a.jpg",
			want:   "http/example.com/a.jpg",
		},
		{
			name:   "https non-default port",
			rawURL: "https://example.com:8443/a.jpg",
			want:   "https/example.com/8443/a.jpg",
		},
		{
			name:   "http non-default port",
			rawURL: "http://example.com:8080/a.jpg",
			want:   "http/example.com/8080/a.jpg",
		},
		{
			name:   "port leading zeros",
			rawURL: "https://example.com:08443/a.jpg",
			want:   "https/example.com/8443/a.jpg",
		},
		{
			name:   "http default port with leading zeros",
			rawURL: "http://example.com:00080/a.jpg",
			want:   "http/example.com/a.jpg",
		},
		{
			name:   "maximum port",
			rawURL: "https://example.com:65535/a.jpg",
			want:   "https/example.com/65535/a.jpg",
		},
		{
			name:   "ipv6 with port",
			rawURL: "https://[::1]:8443/a.jpg",
			want:   "https/::1/8443/a.jpg",
		},
		{
			name:   "ipv6 without port",
			rawURL: "https://[2001:db8::1]/a.jpg",
			want:   "https/2001:db8::1/a.jpg",
		},
		{
			name:   "ipv6 uppercase",
			rawURL: "https://[2001:DB8::1]/a.jpg",
			want:   "https/2001:db8::1/a.jpg",
		},
		{
			name:   "root path",
			rawURL: "https://example.com/",
			want:   "https/example.com",
		},
		{
			name:   "escaped path kept as-is",
			rawURL: "https://example.com/a%2Fb.jpg",
			want:   "https/example.com/a%2Fb.jpg",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := URLToKey(tt.rawURL)
			if err != nil {
				t.Fatalf("URLToKey(%q) returned error: %v", tt.rawURL, err)
			}
			if got != tt.want {
				t.Fatalf("URLToKey(%q) = %q, want %q", tt.rawURL, got, tt.want)
			}
			if strings.HasPrefix(got, "/") {
				t.Fatalf("URLToKey(%q) = %q, must not start with /", tt.rawURL, got)
			}
		})
	}
}

func TestURLToKeyNoReservedQueryCharacters(t *testing.T) {
	key, err := URLToKey("https://wx4.sinaimg.cn/abc.jpg?b=2&a=1")
	if err != nil {
		t.Fatalf("URLToKey returned error: %v", err)
	}
	for _, ch := range []string{"?", "#", "&", "="} {
		if strings.Contains(key, ch) {
			t.Fatalf("key %q must not contain %q", key, ch)
		}
	}
}

func TestURLToKeyErrors(t *testing.T) {
	tests := []struct {
		name   string
		rawURL string
	}{
		{name: "unsupported scheme", rawURL: "ftp://example.com/a.jpg"},
		{name: "not a url", rawURL: "not a url"},
		{name: "empty host", rawURL: "https:///a.jpg"},
		{name: "empty url", rawURL: ""},
		{name: "missing host", rawURL: "https://"},
		{name: "non numeric port", rawURL: "https://example.com:abc/a.jpg"},
		{name: "port out of range", rawURL: "https://example.com:70000/a.jpg"},
		{name: "port just out of range", rawURL: "https://example.com:65536/a.jpg"},
		{name: "port zero", rawURL: "https://example.com:0/a.jpg"},
		{name: "invalid path escape", rawURL: "https://example.com/a%zz"},
		{name: "invalid query escape", rawURL: "https://example.com/a.jpg?token=%zz"},
		{name: "invalid query utf8", rawURL: "https://example.com/a.jpg?token=%FF"},
		{name: "semicolon query", rawURL: "https://example.com/a.jpg?a=1;b=2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key, err := URLToKey(tt.rawURL)
			if err == nil {
				t.Fatalf("URLToKey(%q) returned nil error", tt.rawURL)
			}
			if key != "" {
				t.Fatalf("URLToKey(%q) = %q on error, want empty", tt.rawURL, key)
			}
		})
	}
}

func TestURLToKeyErrorDoesNotLeakQuery(t *testing.T) {
	_, err := URLToKey("https://example.com/a.jpg?token=SECRET%zz")
	if err == nil {
		t.Fatal("URLToKey returned nil error")
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("error %q leaks query parameters", err)
	}
}

func TestURLToKeyErrorDoesNotLeakCredentials(t *testing.T) {
	_, err := URLToKey("https://user:password@example.com/a.jpg?token=%zz")
	if err == nil {
		t.Fatal("URLToKey returned nil error")
	}
	for _, secret := range []string{"password", "token"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error %q leaks %q", err, secret)
		}
	}
}

func TestFetchURLErrors(t *testing.T) {
	uploader := &Bucket{}
	if _, err := uploader.FetchURL(context.Background(), "https://example.com/a.jpg", "a.jpg"); err == nil {
		t.Fatal("FetchURL with empty bucket returned nil error")
	}

	uploader.Name = "bucket"
	if _, err := uploader.FetchURL(context.Background(), "not a url", ""); err == nil {
		t.Fatal("FetchURL with invalid URL returned nil error")
	}
}

func TestRedactURL(t *testing.T) {
	tests := []struct {
		name   string
		rawURL string
		want   string
	}{
		{
			name:   "query and fragment",
			rawURL: "https://example.com/a.jpg?token=secret#section",
			want:   "https://example.com/a.jpg",
		},
		{
			name:   "password hidden",
			rawURL: "https://user:password@example.com/a.jpg?token=secret",
			want:   "https://user:xxxxx@example.com/a.jpg",
		},
		{
			name:   "unparsable url fallback",
			rawURL: "https://example.com:abc/a.jpg?token=secret",
			want:   "https://example.com:abc/a.jpg",
		},
		{
			name:   "escaped question mark kept",
			rawURL: "https://example.com/a%3Fb.jpg?token=secret",
			want:   "https://example.com/a%3Fb.jpg",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := redactURL(tt.rawURL); got != tt.want {
				t.Fatalf("redactURL(%q) = %q, want %q", tt.rawURL, got, tt.want)
			}
		})
	}
}
func TestReadmeQuickStart(t *testing.T) {
	access := os.Getenv("QINIU_ACCESS_KEY")
	secret := os.Getenv("QINIU_SECRET_KEY")
	name := os.Getenv("QINIU_TEST_BUCKET")
	if access == "" || secret == "" || name == "" {
		t.Skip("set QINIU_ACCESS_KEY, QINIU_SECRET_KEY and QINIU_TEST_BUCKET to run the upload example")
	}

	bucket := &Bucket{Name: name, AccessKey: access, SecretKey: secret}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := bucket.Upload(ctx, bytes.NewReader(buf.Bytes()), "images/readme-cover.png"); err != nil {
		t.Fatal(err)
	}
	if err := bucket.DeleteAfterDays(ctx, "images/readme-cover.png", 30); err != nil {
		t.Fatal(err)
	}
}

func TestReadmeURLToKey(t *testing.T) {
	key, err := URLToKey("https://wx4.sinaimg.cn/abc.jpg?b=2&a=1")
	if err != nil {
		t.Fatal(err)
	}
	const want = "https/wx4.sinaimg.cn/abc.jpg@8e85be5"
	if key != want {
		t.Fatalf("URLToKey = %q, want %q", key, want)
	}
}

func TestReadmeImageToJPEG(t *testing.T) {
	var src bytes.Buffer
	if err := png.Encode(&src, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	r, err := ImageToJPEG(bytes.NewReader(src.Bytes()), nil)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(r)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 2 || img.Bounds().Dy() != 2 {
		t.Fatalf("decoded bounds = %v, want 2x2", img.Bounds())
	}
}
func TestReadmeObjectKeyError(t *testing.T) {
	_, err := URLToKey("ftp://user:password@example.com/a.jpg?token=SECRET")
	if err == nil {
		t.Fatal("URLToKey returned nil error")
	}
	var keyErr *ObjectKeyError
	if !errors.As(err, &keyErr) {
		t.Fatalf("error type = %T, want *ObjectKeyError", err)
	}
	if keyErr.Op != `unsupported URL scheme "ftp" in` {
		t.Fatalf("Op = %q", keyErr.Op)
	}
	if keyErr.URL != "ftp://user:password@example.com/a.jpg?token=SECRET" {
		t.Fatalf("URL = %q", keyErr.URL)
	}
	if strings.Contains(err.Error(), "password") {
		t.Fatalf("error leaks password: %v", err)
	}
}

func TestReadmeInvalidQueryValue(t *testing.T) {
	_, err := URLToKey("https://example.com/a.jpg?token=%FF")
	if !errors.Is(err, ErrInvalidQueryValue) {
		t.Fatalf("error = %v, want ErrInvalidQueryValue", err)
	}
}
func testBucket(t *testing.T) *Bucket {
	t.Helper()
	access := os.Getenv("QINIU_ACCESS_KEY")
	secret := os.Getenv("QINIU_SECRET_KEY")
	name := os.Getenv("QINIU_TEST_BUCKET")
	if access == "" || secret == "" || name == "" {
		t.Skip("set QINIU_ACCESS_KEY, QINIU_SECRET_KEY and QINIU_TEST_BUCKET to run the bucket example")
	}
	return &Bucket{Name: name, AccessKey: access, SecretKey: secret}
}

func TestReadmeUploadURL(t *testing.T) {
	bucket := testBucket(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := bucket.UploadURL(ctx, "https://wx4.sinaimg.cn/abc.jpg?b=2&a=1", ""); err != nil {
		t.Fatal(err)
	}
}

func TestReadmeFetchURL(t *testing.T) {
	bucket := testBucket(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := bucket.FetchURL(ctx, "https://example.com/a.jpg", "")
	if err != nil {
		t.Fatal(err)
	}
	if resp == nil {
		t.Fatal("FetchURL returned nil response")
	}
}
