package xpath_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Drelf2018/exp/xpath"
)

const page = `<article>
	<h2>标题</h2>
	<p>正文</p>
</article>`

type Article struct {
	Title string `xpath:".//h2"`
	Body  string `xpath:".//p"`
}

func TestReadmeQuickStart(t *testing.T) {
	var a Article
	if err := xpath.UnmarshalText(page, &a); err != nil {
		t.Fatal(err)
	}
	if a.Title != "标题" || a.Body != "正文" {
		t.Fatalf("unexpected article: %+v", a)
	}
}

type Menu struct {
	Items []string `xpath:".//li"`
}

func (m *Menu) XPath() string { return "//ul[@class='menu']" }

const menuHTML = `<ul class="menu"><li>首页</li><li>文档</li></ul>`

func TestReadmeXPathMethod(t *testing.T) {
	var m Menu
	if err := xpath.UnmarshalText(menuHTML, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Items) != 2 || m.Items[0] != "首页" || m.Items[1] != "文档" {
		t.Fatalf("unexpected menu: %+v", m.Items)
	}
}

type Post struct {
	Title string  `xpath:".//h2"`
	Body  string  `xpath:".//p"`
	Tag   *string `xpath:".//span[@class='tag']"`
}

type PostList struct {
	Heading string `xpath:".//h1"`
	Posts   []Post `xpath:".//article"`
}

func (l *PostList) XPath() string {
	return "//main"
}

func TestReadmePostList(t *testing.T) {
	const html = `<main>
	<h1>文章</h1>
	<article><h2>第一篇</h2><p>正文一</p><span class="tag">go</span></article>
	<article><h2>第二篇</h2><p>正文二</p></article>
</main>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	}))
	defer srv.Close()

	var list PostList
	if err := xpath.LoadURL(srv.URL, &list); err != nil {
		t.Fatal(err)
	}
	if list.Heading != "文章" || len(list.Posts) != 2 {
		t.Fatalf("unexpected list: %+v", list)
	}
	if list.Posts[0].Title != "第一篇" || list.Posts[0].Body != "正文一" {
		t.Fatalf("unexpected first post: %+v", list.Posts[0])
	}
	if list.Posts[0].Tag == nil || *list.Posts[0].Tag != "go" {
		t.Fatalf("unexpected first tag: %+v", list.Posts[0].Tag)
	}
	if list.Posts[1].Tag != nil {
		t.Fatalf("second tag = %q, want nil", *list.Posts[1].Tag)
	}
}
func TestReadmeLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "page.html")
	if err := os.WriteFile(path, []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}

	var a Article
	if err := xpath.LoadDoc(path, &a); err != nil {
		t.Fatal(err)
	}
	if a.Title != "标题" || a.Body != "正文" {
		t.Fatalf("unexpected article: %+v", a)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))
	defer srv.Close()

	a = Article{}
	if err := xpath.LoadURL(srv.URL, &a); err != nil {
		t.Fatal(err)
	}
	if a.Title != "标题" || a.Body != "正文" {
		t.Fatalf("unexpected article from URL: %+v", a)
	}
}
