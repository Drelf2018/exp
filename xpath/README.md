# xpath

用结构体标签 `xpath:"..."` 把 HTML 节点映射到 Go 结构体字段，基于 `github.com/antchfx/htmlquery` 和 `golang.org/x/net/html` 的轻量反序列化器。

## 安装

```bash
go get github.com/Drelf2018/exp/xpath
```

## 快速开始

```go
package xpath_test

import (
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
```

完整测试见 [xpath/xpath_test.go](xpath/xpath_test.go)。

`UnmarshalText` 解析 HTML 后，把匹配 `.//h2` 的第一个节点文本写入 `Title`，`.//p` 同理写入 `Body`。

## 字段映射

字段通过 `xpath` tag 指定 XPath 表达式。只有导出字段会被处理，tag 为空的字段直接跳过。表达式由 `htmlquery.QueryAll` 以当前节点为根求值，因此嵌套结构体字段里的 `.//h2` 是相对于该字段匹配到的节点继续查询。

| 字段类型 | 行为 |
| --- | --- |
| `string` | 取第一个匹配节点的文本 |
| `*T` | 指针为 nil 时先分配，再对 `T` 递归处理 |
| `[]T` | 按匹配节点数量重建切片，每个元素对应一个节点 |
| `[N]T` | 只填充前 `min(N, 匹配数)` 个元素，其余元素保持原值 |
| `struct` | 取第一个匹配节点，再按各字段的 tag 继续查询 |
| 其他（`int`、`bool`、`map`、`interface{}` 等） | 返回 `xpath: invalid value type: ...` |

没有匹配到任何节点时，字段会被置为零值（字符串为空串、切片为 nil、指针为 nil 等）；如果字段本来已经是零值则什么也不做。

### 字符串字段

`string` 字段只读第一个匹配节点：

- 如果节点本身是文本节点（`html.TextNode`），取 `node.Data`；
- 否则取 `node.LastChild.Data`。

因此它不会把所有子节点的文本拼接起来。对常见的 `<h2>标题</h2>`，`LastChild` 是文本节点，得到 `"标题"`；如果最后一个子节点还是元素，例如 `<h2><b>标题</b></h2>`，取到的会是该元素的标签名 `"b"`，而不是 `"标题"`。文本也不会自动去除首尾空白。

## XPath 接口

类型可以实现下面的接口，为顶层对象指定初始查询路径：

```go
type XPath interface {
	XPath() string
}
```

`UnmarshalNode`（以及 `Unmarshal`、`UnmarshalText`、`UnmarshalReader`、`LoadDoc`、`LoadURL`）发现 `v` 实现了该接口时，会先用 `v.XPath()` 查询节点，再把结果交给 `UnmarshalValue`：

```go
package xpath_test

import (
	"testing"

	"github.com/Drelf2018/exp/xpath"
)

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
```

注意：

- 只有 `UnmarshalNode` 这一层会识别 `XPath`；直接调用 `UnmarshalValue` 不会调用它。
- `v` 仍然必须是指针，否则写入字段时会 panic。
- 如果 `XPath()` 匹配到多个节点而目标是结构体，只有第一个节点参与映射；目标是命名的切片类型时才会接收到全部节点。

## 入口函数

| 函数 | 签名 | 说明 |
| --- | --- | --- |
| `Unmarshal` | `(b []byte, v any) error` | 解析字节切片 |
| `UnmarshalText` | `(text string, v any) error` | 解析字符串 |
| `UnmarshalReader` | `(r io.Reader, v any) error` | 解析 `io.Reader` |
| `UnmarshalNode` | `(node *html.Node, v any) error` | 直接使用已有的 `*html.Node` |
| `UnmarshalValue` | `(nodes []*html.Node, value reflect.Value) error` | 底层入口，接收 `reflect.Value` |
| `LoadDoc` | `(path string, v any) error` | 读取本地 HTML 文件 |
| `LoadURL` | `(url string, v any) error` | 下载并解析 URL |

`Unmarshal`、`UnmarshalText`、`UnmarshalReader` 都会先经过 `html.Parse`，得到完整的文档节点，再调用 `UnmarshalNode`。`LoadDoc` 和 `LoadURL` 分别使用 `htmlquery.LoadDoc` / `htmlquery.LoadURL` 获取文档：

```go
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
```

`LoadURL` 使用 `http.DefaultClient`，没有 `context` 或超时参数。

## 完整示例：抓取 HTML 列表

下面的例子用 `PostList` 实现 `XPath`，把页面中 `<main>` 下的所有 `<article>` 解析成切片，并读取可选的标签：

```go
package xpath_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Drelf2018/exp/xpath"
)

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
```

每个 `<article>` 会生成一个 `Post`：`Title` 和 `Body` 取对应节点的文本；没有 `<span class="tag">` 时，`Tag` 保持 nil。

## API

| 符号 | 说明 |
| --- | --- |
| `XPath` | 接口，`XPath() string` 返回顶层查询路径 |
| `Unmarshal` | 字节切片反序列化 |
| `UnmarshalText` | 字符串反序列化 |
| `UnmarshalReader` | `io.Reader` 反序列化 |
| `UnmarshalNode` | 从 `*html.Node` 反序列化 |
| `UnmarshalValue` | 从 `[]*html.Node` 和 `reflect.Value` 反序列化 |
| `LoadDoc` | 读取文件后反序列化 |
| `LoadURL` | 读取 URL 后反序列化 |

## 注意事项

- 该包只做“节点 → 字段”的单向映射，不提供 HTML 序列化；tag 只认 `xpath`，没有其他注册或配置方式。
- 没有属性专用映射 API，也不解析 HTML 反序列化标签。tag 直接交给 `htmlquery`，字段最终读取文本；写成 `.//a/@href` 时，属性会被 htmlquery 包装成带文本子节点的节点，`string` 字段会拿到属性值，但这属于底层库行为，不是本包额外提供的属性映射。
- 空匹配会把字段置零，而不是保留旧值；数组字段只覆盖前 `min(N, 匹配数)` 个元素。
- 字符串字段不拼接子节点文本，也不裁剪空白，取值规则见上文。
- 传给这些函数的 `v` 必须是非 nil 指针；传值或不可设置的 `reflect.Value` 在写入字段时会 panic。
- 字段 tag 中的 XPath 写错时会返回 `htmlquery` 的解析错误，不会被静默忽略。