# qiniu

七牛云对象存储的轻量封装：用 `Bucket` 完成上传、远程转存和生命周期设置，并提供把资源 URL 规范化为对象名（Key）的工具函数。

## 安装

```bash
go get github.com/Drelf2018/exp/qiniu
```

该包依赖七牛官方 SDK `github.com/qiniu/go-sdk/v7`。

## 快速开始

```go
package qiniu_test

import (
	"context"
	"os"
	"testing"

	"github.com/Drelf2018/exp/qiniu"
)

func TestReadmeQuickStart(t *testing.T) {
	access := os.Getenv("QINIU_ACCESS_KEY")
	secret := os.Getenv("QINIU_SECRET_KEY")
	name := os.Getenv("QINIU_TEST_BUCKET")
	if access == "" || secret == "" || name == "" {
		t.Skip("set QINIU_ACCESS_KEY, QINIU_SECRET_KEY and QINIU_TEST_BUCKET to run the upload example")
	}

	f, err := os.Open("cover.png")
	if err != nil {
		t.Skip("place cover.png in the package directory to run the upload example")
	}
	defer f.Close()

	bucket := &qiniu.Bucket{Name: name, AccessKey: access, SecretKey: secret}
	ctx := context.Background()
	if err := bucket.Upload(ctx, f, "images/cover.png"); err != nil {
		t.Fatal(err)
	}
	if err := bucket.DeleteAfterDays(ctx, "images/cover.png", 30); err != nil {
		t.Fatal(err)
	}
}
```

完整测试见 [qiniu/qiniu_test.go](qiniu/qiniu_test.go)。测试里用内存生成的小 PNG，不依赖 `cover.png`；需要真实上传时再设置上述环境变量。

## Bucket

`Bucket` 描述一个存储空间及其访问凭证。三个字段同时带有 `json`、`yaml`、`toml` 标签：

| 字段 | 类型 | json / yaml / toml 标签 | 说明 |
| --- | --- | --- | --- |
| `Name` | `string` | `name` | 存储空间名称 |
| `AccessKey` | `string` | `access` | 七牛 AccessKey |
| `SecretKey` | `string` | `secret` | 七牛 SecretKey |

注意 `AccessKey` 的标签是 `access`，`SecretKey` 的标签是 `secret`，不是 `access_key` / `secret_key`。该类型没有构造函数，也不在本地校验凭证；凭证是否有效由七牛服务端判断。

## 上传与转存

### Upload

```go
func (b *Bucket) Upload(ctx context.Context, r io.Reader, path string) error
```

把 `r` 的内容上传到 `path`。`path` 是对象名（Key），不是本地文件路径；上传时使用的文件名取 `filepath.Base(path)`。

### UploadURL

```go
func (b *Bucket) UploadURL(ctx context.Context, url string, path string) error
```

先下载 `url` 对应的资源，再把响应体上传到 `path`。下载使用 `http.DefaultClient`，响应状态不是 2xx 时直接返回错误，不执行上传。`path` 为空时会自动调用 `URLToKey(url)` 生成对象名。测试里的 `testBucket` 读取 `QINIU_*` 环境变量，缺失时 skip，见 [qiniu/qiniu_test.go](qiniu/qiniu_test.go)。

```go
func TestReadmeUploadURL(t *testing.T) {
	bucket := testBucket(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := bucket.UploadURL(ctx, "https://wx4.sinaimg.cn/abc.jpg?b=2&a=1", ""); err != nil {
		t.Fatal(err)
	}
}
```

上传内容就是服务器的原始响应体，不会因为 URL 的 query 或 fragment 而改变。

### FetchURL

```go
func (b *Bucket) FetchURL(ctx context.Context, url string, path string) (*apis.FetchObjectResponse, error)
```

让七牛服务端把远程资源抓取到当前空间，本地不下载文件。请求中的 `ToEntry` 为 `bucket.Name + ":" + path`；`path` 为空时同样自动调用 `URLToKey(url)`。

返回值是七牛 SDK 的 `*apis.FetchObjectResponse`（即 `fetchobject.Response` 的别名），包含 `Hash`（Etag）、`ObjectName`（保存后的对象名）、`Size`（字节数）、`MimeType` 四个字段：

```go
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
```

### DeleteAfterDays

```go
func (b *Bucket) DeleteAfterDays(ctx context.Context, path string, days int64) error
```

为对象设置 `days` 天后自动删除的生命周期规则。`days <= 0` 时直接返回 `nil`，不会发出任何请求。

## 对象名（Key）

### URLToKey

```go
func URLToKey(rawURL string) (string, error)
```

把资源链接转换成七牛对象名。Key 的形态是 `<scheme>/<host>[/<port>][/<path>][@<hash>]`，规则如下：

- `scheme` 只接受 `http` 和 `https`，统一转小写。
- `host` 统一转小写；IPv6 主机去掉方括号（如 `[::1]` 变成 `::1`）。
- 端口只保留非默认端口：`http/80`、`https/443` 被省略；端口必须是 1–65535 的十进制数字，前导零会被去掉。
- path 使用 URL 的转义形式（`EscapedPath`），按 `/` 切分后丢弃空段，因此连续斜杠会被折叠、末尾斜杠和根路径 `/` 不会保留；`%2F` 这类转义保持原样，不会被当作分隔符。
- query 不进入 path，只通过 `QueryToHash` 生成 7 位短哈希，追加为 `@<hash>`；query 为空或规范化后为空时不追加。
- fragment 直接丢弃。

| 输入 | 输出 |
| --- | --- |
| `https://wx4.sinaimg.cn/abc.jpg` | `https/wx4.sinaimg.cn/abc.jpg` |
| `HTTPS://WX4.SINAIMG.CN/abc.jpg` | `https/wx4.sinaimg.cn/abc.jpg` |
| `https://example.com:443/a.jpg` | `https/example.com/a.jpg` |
| `http://example.com:8080/a.jpg` | `http/example.com/8080/a.jpg` |
| `https://[::1]:8443/a.jpg` | `https/::1/8443/a.jpg` |
| `https://wx4.sinaimg.cn//a///b/` | `https/wx4.sinaimg.cn/a/b` |
| `https://example.com/a%2Fb.jpg` | `https/example.com/a%2Fb.jpg` |
| `https://wx4.sinaimg.cn/abc.jpg?b=2&a=1` | `https/wx4.sinaimg.cn/abc.jpg@8e85be5` |
| `https://example.com/a.jpg#section` | `https/example.com/a.jpg` |
| `https://wx4.sinaimg.cn?x=1` | `https/wx4.sinaimg.cn@1f206b1` |

不支持的协议、缺失 host、非法端口、非法转义、query 中的非法 UTF-8 都会返回 `*ObjectKeyError`。

### QueryToHash

```go
func QueryToHash(rawQuery string) (string, error)
```

把 query 规范化后取 SHA-256 十六进制小写字符串的前 7 位：

1. 去掉一个前导 `?`；空串直接返回 `""`。
2. 用 `url.ParseQuery` 解析，参数名升序排序，同名参数的多个值也升序排序。
3. 按 `k1=v1&k1=v2&k2=v3` 拼接解码后的名称和值。
4. 对拼接结果做 SHA-256，取十六进制小写结果的前 7 位。

| 输入 | 输出 |
| --- | --- |
| `a=1` | `c22fea5` |
| `b=2&a=1` | `8e85be5` |
| `a=2&a=1` | `5a65481` |
| `a=1+2` 或 `a=1%202` | `3b33a8c` |
| `""`、`"?"`、`"&"`、`"&&"` | `""` |

参数顺序不影响结果。由于哈希使用的是解码后的值，`+` 与 `%20` 会被视为同一个空格。非法百分号转义会返回 `url.ParseQuery` 的错误；query 中出现非法 UTF-8 时，键返回 `ErrInvalidQueryKey`，值返回 `ErrInvalidQueryValue`。Go 1.17 起 `url.ParseQuery` 不再接受分号分隔，`a=1;b=2` 会报错。

## 图片转码

```go
func ImageToJPEG(r io.Reader, options *jpeg.Options) (io.Reader, error)
```

按内容检测 MIME 类型，把非 JPEG 的图片转码为 JPEG，返回新的 `io.Reader`（实际是 `*bytes.Buffer`）：

```go
func TestReadmeImageToJPEG(t *testing.T) {
	var src bytes.Buffer
	if err := png.Encode(&src, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	r, err := qiniu.ImageToJPEG(bytes.NewReader(src.Bytes()), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jpeg.Decode(r); err != nil {
		t.Fatal(err)
	}
}
```

- 输入是 PNG 或 WebP 时会解码后再编码为 JPEG；除 JPEG 自身外，包内只额外注册了 PNG 和 WebP 解码器。
- 输入已经是 JPEG（MIME 为 `image/jpeg`）时原样返回，不重新编码。
- 输入根本不是图片时也原样返回，不报错——函数名是 `ImageToJPEG`，但它不校验“必须是图片”。
- `options` 可以为 `nil`，等价于 `jpeg.DefaultQuality`（75）。
- 对 `io.ReadSeeker` 会先探测再 `Seek(0, io.SeekStart)`；普通 `io.Reader` 则用 `TeeReader` 保留头部，再用 `MultiReader` 拼回完整输入。
- 其他图片格式（如 GIF）没有注册解码器，会返回 `qiniu: invalid image format: ...`。

## 错误处理

`URLToKey` 返回 `*ObjectKeyError`：

```go
type ObjectKeyError struct {
	Op  string
	URL string
	Err error
}
```

`Op` 描述出错的操作，`URL` 保留调用方传入的原始 URL，`Err` 是底层错误（可能为 `nil`）。`Error()` 的格式为 `qiniu: <Op> "<脱敏后的 URL>"`，有底层错误时再追加 `: <Err>`。当 URL 能被 `url.Parse` 解析时，错误信息会去掉 query 和 fragment、把 URL 中的密码替换为 `xxxxx`；解析失败时退回按 `?` / `#` 截断，无法保证隐藏 userinfo 中的密码。两种情况都会把超过 200 个字符的部分截断为 `...`。`Unwrap()` 返回 `Err`：

```go
func TestReadmeObjectKeyError(t *testing.T) {
	_, err := qiniu.URLToKey("ftp://user:password@example.com/a.jpg?token=SECRET")
	var keyErr *qiniu.ObjectKeyError
	if !errors.As(err, &keyErr) {
		t.Fatalf("error type = %T, want *ObjectKeyError", err)
	}
	fmt.Println(keyErr.Op)  // 例如 unsupported URL scheme "ftp" in
	fmt.Println(keyErr.URL) // 原始 URL，注意这里仍包含 query
}
```

例如 `URLToKey("ftp://user:password@example.com/a.jpg?token=SECRET")` 的错误文本是：

```text
qiniu: unsupported URL scheme "ftp" in "ftp://user:xxxxx@example.com/a.jpg"
```

`QueryToHash` 遇到非法 UTF-8 时直接返回哨兵错误 `ErrInvalidQueryKey` / `ErrInvalidQueryValue`（错误文本分别是 `query key contains invalid UTF-8` 和 `query value contains invalid UTF-8`）；通过 `URLToKey` 调用时它们会被包在 `ObjectKeyError` 里，仍可用 `errors.Is` 判断：

```go
func TestReadmeInvalidQueryValue(t *testing.T) {
	_, err := qiniu.URLToKey("https://example.com/a.jpg?token=%FF")
	if !errors.Is(err, qiniu.ErrInvalidQueryValue) {
		t.Fatalf("error = %v, want ErrInvalidQueryValue", err)
	}
}
```

## API

| 符号 | 签名 / 类型 | 说明 |
| --- | --- | --- |
| `Bucket` | `struct{ Name, AccessKey, SecretKey string }` | 存储空间与凭证 |
| `(*Bucket).Upload` | `(ctx context.Context, r io.Reader, path string) error` | 上传 `io.Reader` |
| `(*Bucket).UploadURL` | `(ctx context.Context, url, path string) error` | 下载 URL 后上传，空 path 自动生成 Key |
| `(*Bucket).FetchURL` | `(ctx context.Context, url, path string) (*apis.FetchObjectResponse, error)` | 服务端抓取远程资源，空 path 自动生成 Key |
| `(*Bucket).DeleteAfterDays` | `(ctx context.Context, path string, days int64) error` | 设置 `days` 天后删除，非正数直接返回 |
| `URLToKey` | `(rawURL string) (string, error)` | URL 转对象名 |
| `QueryToHash` | `(rawQuery string) (string, error)` | query 规范化后的 7 位短哈希 |
| `ImageToJPEG` | `(r io.Reader, options *jpeg.Options) (io.Reader, error)` | 非 JPEG 图片转码为 JPEG |
| `ObjectKeyError` | `struct{ Op, URL string; Err error }` | Key 转换错误 |
| `(*ObjectKeyError).Error` | `() string` | 脱敏后的错误文本 |
| `(*ObjectKeyError).Unwrap` | `() error` | 返回底层错误 |
| `ErrInvalidQueryKey` | `error` | query 键不是合法 UTF-8 |
| `ErrInvalidQueryValue` | `error` | query 值不是合法 UTF-8 |

## 注意事项

- `URLToKey` 只做字符串规范化，不检查链接是否可访问；`UploadURL` / `FetchURL` 才真正发起请求。
- `QueryToHash` 哈希的是解码后的键值，不会重新转义；因此原始 query 中 `+` 与 `%20` 会得到相同结果。
- `Upload` 只把 `*url.Error` 里的 URL 去掉后再返回；`UploadURL` / `FetchURL` 的错误文本使用脱敏后的 URL，但 `ObjectKeyError.URL` 字段保留原始 URL。
- `ObjectKeyError.Error()` 的脱敏依赖 `url.Parse` 成功；解析失败的 URL（例如非法端口）只按 `?` / `#` 截断，userinfo 密码不会被替换。
- `FetchURL` 不会在本地校验 `Bucket.Name`；空间名为空时会返回错误（由 SDK 处理）。
- `ImageToJPEG` 对 JPEG 和非图片输入原样返回，不会报错；只有“MIME 是 image/* 且不是 JPEG”的输入才会尝试解码。