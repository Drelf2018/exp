# model

基于 GORM 的一组数据模型与 SQLite 建库入口：`Database.Open` 负责打开数据库并自动迁移，`User` / `Post` / `Blog` / `Task` 描述用户、单条博文、博文（含回复与评论）与抓取任务，`CookieJar` 把 `http.CookieJar` 持久化，另外提供通用的 `Serializer` 与 URL / error 序列化器。

## 安装

```bash
go get github.com/Drelf2018/exp/model
```

模块声明 `go 1.18`（使用泛型与 `any`），数据库驱动是 `github.com/glebarez/sqlite`（纯 Go，无需 cgo）。

## 快速开始

```go
package model_test

import (
	"path/filepath"
	"testing"

	"github.com/Drelf2018/exp/model"
)

func TestReadmeQuickStart(t *testing.T) {
	// 打开（不存在则创建）SQLite 文件，并迁移传入的模型
	db, err := model.Database(filepath.Join(t.TempDir(), "data.db")).Open(&model.User{}, &model.Blog{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()

	alice := &model.User{UID: "u-1", Name: "alice", Role: model.Trusted}
	bob := &model.User{UID: "u-2", Name: "bob", Role: model.Normal}
	for _, u := range []*model.User{alice, bob} {
		if err := db.Create(u).Error; err != nil {
			t.Fatal(err)
		}
	}

	// Blog 内嵌 Post；Plaintext 不再由 BeforeCreate 自动生成
	blog := &model.Blog{
		Post: model.Post{
			UID: "u-1", Name: "alice", Site: "weibo", Type: "post",
			MID: "m-1", Version: "1", URL: "https://weibo.com/1",
			Content:   "<p>你好，<b>世界</b></p>",
			Plaintext: "你好，世界",
		},
	}
	if err := db.Create(blog).Error; err != nil {
		t.Fatal(err)
	}

	// 评论：Reply 指向已保存的博文时复用其主键，BlogID 指向根博文
	comment := &model.Blog{
		Post: model.Post{
			UID: "u-2", Name: "bob", Site: "weibo", Type: "comment",
			MID: "m-2", Version: "1", Content: "第一条评论",
		},
		Reply: blog, BlogID: &blog.ID,
	}
	if err := db.Create(comment).Error; err != nil {
		t.Fatal(err)
	}
	if comment.ReplyID == nil || *comment.ReplyID != blog.ID {
		t.Fatalf("ReplyID = %v, want %d", comment.ReplyID, blog.ID)
	}

	var got model.Blog
	if err := db.Preload("Comments").First(&got, blog.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.String() != "@alice:你好，世界" {
		t.Fatalf("String() = %q", got.String())
	}
	if len(got.Comments) != 1 || got.Comments[0].Name != "bob" {
		t.Fatalf("unexpected comments: %+v", got.Comments)
	}
}
```

下面示例以测试函数形式给出，便于直接放入 `model_test.go`。

## 数据库与迁移

`Database` 是 `string` 的别名，其值直接作为 glebarez/sqlite 的数据源名（文件路径或 DSN）。`Open` 先 `gorm.Open`，再对 `dst...` 执行 `AutoMigrate`：

```go
func TestReadmeOpen(t *testing.T) {
	db, err := model.Database(filepath.Join(t.TempDir(), "data.db")).Open(&model.User{}, &model.Blog{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
}
```

- 迁移失败时返回的 `db` 仍然非 nil，错误来自 `AutoMigrate`，不要因为 `db != nil` 就忽略 `err`。
- `Blog` 没有 belongs-to `User` 关联，`Open(&Blog{})` 不会再带出 `users`；需要 User 表时显式传入 `&User{}`。`CookieJar` 的 `cookies`、`Task` 的 `filters` / `request_logs` 是 has-many，也必须自己传入。
- 表名按 GORM 约定：`users`、`blogs`、`tasks`、`filters`、`request_logs`、`cookie_jars`、`cookies`。

## 模型

### User 与 Role

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `UID` | `string` | 主键，用户标识符 |
| `Name` | `string` | 用户名 |
| `Role` | `Role` | 权限，零值为 `Invalid` |
| `Title` | `string` | 头衔 |
| `Password` | `string` | 密码，JSON 中不输出 |
| `Created` | `time.Time` | 建号时间，`autoCreateTime` |
| `Issued` | `time.Time` | 签发时间，JSON 中不输出 |
| `Unban` | `time.Time` | 解封时间 |
| `Extra` | `Extra` | 扩展字段，`serializer:json`，JSON 中不输出 |

`Role` 是 `uint64` 枚举，取值依次为 `Invalid`(0)、`Normal`(1)、`Trusted`(2)、`Admin`(3)、`Owner`(4)。

```go
func TestReadmeRole(t *testing.T) {
	user := &model.User{UID: "u-1", Name: "alice", Role: model.Trusted}
	if user.Role.IsAdmin() || user.Role.IsOwner() {
		t.Fatalf("unexpected role: %v", user.Role)
	}
	if !model.Admin.IsAdmin() || model.Admin.IsOwner() {
		t.Fatal("Admin should be admin but not owner")
	}
	if !model.Owner.IsAdmin() || !model.Owner.IsOwner() {
		t.Fatal("Owner should be admin and owner")
	}
}
```

### Post

`Post` 保存单条博文/评论的公共字段：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `UID` | `string` | 博主标识符，索引 `idx_blogs` |
| `Name` / `Desc` / `Avatar` / `Banner` | `string` | 博主昵称 / 简介 / 头像 / 头图 |
| `Follower` / `Following` | `string` | 粉丝数 / 关注数（源码即为字符串） |
| `MID` | `string` | 博文标识符，列名固定为 `mid` |
| `URL` | `string` | 博文链接 |
| `Site` | `string` | 发布网站 |
| `Type` | `string` | 博文类型，如 `post` / `comment`（由业务约定） |
| `Time` | `time.Time` | 发布时间，索引中降序 |
| `Title` / `Source` | `string` | 标题 / 来源 |
| `Version` | `string` | 编辑版本，参与匹配 |
| `Content` | `string` | 原始内容（通常是 HTML） |
| `Plaintext` | `string` | 纯文本，需调用方自行填写 |
| `Assets` | `[]string` | 资源链接，`serializer:json` |
| `Extra` | `map[string]any` | 扩展字段，`serializer:json` |

`Plaintext` 不会由 `BeforeCreate` 自动生成；需要纯文本时在 `Create` 前自行设置，否则 `Blog.String` 会退回 `Content`。

### Blog

`Blog` 内嵌 `Post`，`Post` 的字段会被提升，可以直接用 `blog.UID` 访问；在结构体字面量里要写成 `Post: model.Post{...}`。

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `ID` | `uint64` | 主键，自增 |
| `Created` | `time.Time` | 入库时间，`autoCreateTime` |
| `Reply` / `ReplyID` | `*Blog` / `*uint64` | 被回复的博文及其主键 |
| `Comments` / `BlogID` | `[]*Blog` / `*uint64` | 评论（含多级）及根博文的主键 |

### Task、Filter 与 RequestLog

`Task` 描述一个抓取任务（受 `RequestLog.Error` 影响，目前无法完成 AutoMigrate，见「注意事项」）：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `ID` | `uint64` | 主键，自增 |
| `CreatedAt` / `DeletedAt` | `time.Time` / `gorm.DeletedAt` | 创建时间 / 软删除 |
| `Public` / `Enable` | `bool` | 是否公开 / 是否启用 |
| `Name` / `Description` | `string` | 任务名称 / 简介 |
| `Icon` / `Banner` / `Readme` | `string` | 图标 / 头图 / 详细描述 |
| `ForkID` / `ForkCount` | `uint64` | 复刻来源的任务 ID / 被复刻次数（`gorm:"-"`，由 `AfterFind` 统计） |
| `UserID` | `string` | 外键，任务所属用户 |
| `Template` | `string` | 请求模板，JSON 字段名是 `templates` |
| `Filters` | `[]Filter` | 筛选条件 |
| `Logs` | `[]RequestLog` | 请求记录 |

`Filter` 描述一类博文，四个条件都为空时 `IsZero` 为真；`IsValid` 还要求 `TaskID != 0`：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `Contributor` | `string` | 博文贡献者 |
| `Platform` | `string` | 发布平台 |
| `Type` | `string` | 博文类型 |
| `UID` | `string` | 账户序号 |
| `TaskID` | `uint64` | 外键，JSON 与 form 中均不输出 |

```go
func TestReadmeFilter(t *testing.T) {
	if !(model.Filter{}).IsZero() {
		t.Fatal("empty Filter should be zero")
	}
	if (model.Filter{Platform: "weibo"}).IsValid() {
		t.Fatal("Filter without TaskID should be invalid")
	}
	if !(model.Filter{Platform: "weibo", TaskID: 1}).IsValid() {
		t.Fatal("Filter with TaskID should be valid")
	}
}
```

`RequestLog` 记录一次请求：`StartedAt`（开始时间）、`CreatedAt`、`BlogID`、`Result any`（`serializer:json`，响应 JSON 自动解析）、`Error error`（请求错误）、`TaskID`（外键，带 `index:idx_logs_query`）。

## 关联与索引

| 关联 | 外键 | 说明 |
| --- | --- | --- |
| `Blog.Reply` | `ReplyID` | belongs-to 自身 |
| `Blog.Comments` | `BlogID` | has-many 自身 |
| `Task.Filters` | `Filter.TaskID` | has-many |
| `Task.Logs` | `RequestLog.TaskID` | has-many |

SQLite 中实测创建的索引：

| 索引 | 表 | 列 |
| --- | --- | --- |
| `idx_blogs` | blogs | `uid`,`site`,`time desc` |
| `idx_match` | blogs | `mid`,`site`,`type`,`version` |
| `idx_logs_query` | request_logs | `task_id` |
| `idx_cookie_jars_deleted_at` | cookie_jars | `deleted_at` |

`Task.DeletedAt` 与 `CookieJar.DeletedAt` 都标了 `gorm:"index"`；`RequestLog.TaskID` 的索引名固定为 `idx_logs_query`（见上文）。

`Blog.Match` 的 WHERE 条件正好覆盖 `idx_match` 的四列：`mid`、`site`、`type`、`version`。

```go
func TestReadmeMatch(t *testing.T) {
	db, err := model.Database(filepath.Join(t.TempDir(), "data.db")).Open(&model.User{}, &model.Blog{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()

	blog := &model.Blog{
		Post: model.Post{
			UID: "u-1", Name: "alice", Site: "weibo", Type: "post",
			MID: "m-1", Version: "1", Content: "<p>x</p>",
		},
	}
	if err := db.Create(blog).Error; err != nil {
		t.Fatal(err)
	}
	var saved model.Blog
	if err := db.Scopes(blog.Match).First(&saved).Error; err != nil {
		t.Fatal(err)
	}
	if saved.ID != blog.ID {
		t.Fatalf("saved.ID = %d, want %d", saved.ID, blog.ID)
	}
}
```

### Blog.BeforeCreate

插入前做两件事：

1. 把 `ID` 置 0，`Created` 置零。
2. 若 `Reply != nil`，用 `Reply.Match` 查被回复博文是否已入库：查到则把 `ReplyID` 指向它并清空 `Reply`；查不到则保留 `Reply`，交给 GORM 作为嵌套关联插入。

`BeforeCreate` 不再生成 `Plaintext`，也不清空 `Comments` 或改写 `Reply` 的上传者。`Plaintext` 需要调用方在 `Create` 前自行填写。

### Blog.String

`Plaintext` 非空时用它，否则退回 `Content`；换行替换为空格并 `TrimSpace`。`Reply` 非 nil 时递归追加 `//` 和被回复博文的 `String`。`Plaintext` 不会自动生成，需要调用方在写入前设置。

```go
func TestReadmeBlogString(t *testing.T) {
	if got := (&model.Blog{Post: model.Post{Name: "alice", Content: "a\nb"}}).String(); got != "@alice:a b" {
		t.Fatalf("String() = %q", got)
	}
	reply := &model.Blog{Post: model.Post{Name: "alice", Plaintext: "root"}}
	got := (&model.Blog{
		Post:  model.Post{Name: "bob", Plaintext: "hi"},
		Reply: reply,
	}).String()
	if got != "@bob:hi//@alice:root" {
		t.Fatalf("String() = %q", got)
	}
}
```

复用已有博文后 `Reply` 字段会被清空，从库里读回时需 `Preload("Reply")` 才会带 `//` 部分。

### Task.BeforeCreate / Task.AfterFind

- `BeforeCreate`：把 `ID` 置 0、`CreatedAt` 置零、`Logs` 置 nil；`Filters` 保留，会随 `Create` 一起写入。
- `AfterFind`：每加载一条 `Task` 就执行一次 `count(*)` 查询（条件 `fork_id = ?`，并受软删除默认作用域限制），结果写入 `ForkCount`（不落库）；这是逐行发生的额外查询，错误会向上返回。

## 序列化器

`Serializer[T, V]` 把 GORM 的序列化接口抽象成一对函数：`Scanner func(V) (T, error)` 负责读，`Valuer func(T) (V, error)` 负责写。`Scan` 在数据库值为 nil 时直接返回（字段保持原值），否则要求类型正好是 `V`；Scanner 的错误会向上返回。`Value` 对 nil 返回 `(nil, nil)`，字段值不是 `T` 时返回错误，Valuer 的错误也会向上返回。

包内的实现：

- `URLSerializer`：`Serializer[*url.URL, string]`，使用 `url.Parse`，在 `init` 中注册为 `url`，所以 `gorm:"serializer:url"` 开箱即用（`CookieJar.URL` 就是这么用的）。
- `ErrorSerializer`：`Serializer[error, string]`，没有注册名字，需要自己注册后才能用 tag 引用。

`serializer:url` 与 `serializer:json` 可以直接写在字段 tag 上，例如：

```go
type Endpoint struct {
	URL   *url.URL `gorm:"serializer:url"`
	Extra Extra    `gorm:"serializer:json"`
}
```

`url` 由包的 `init` 注册；`json` 是 GORM 内置的序列化器。自定义序列化器先注册名字，再用 tag 引用：

```go
func TestReadmeSerializers(t *testing.T) {
	schema.RegisterSerializer("error", model.ErrorSerializer)

	type JobLog struct {
		ID  uint64
		Err error `gorm:"serializer:error"`
	}

	db, err := model.Database(filepath.Join(t.TempDir(), "serializer.db")).Open(&Endpoint{}, &JobLog{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()

	u, err := url.Parse("https://example.com/api")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&Endpoint{URL: u, Extra: model.Extra{"a": 1}}).Error; err != nil {
		t.Fatal(err)
	}
	var ep Endpoint
	if err := db.First(&ep).Error; err != nil {
		t.Fatal(err)
	}
	if ep.URL == nil || ep.URL.String() != "https://example.com/api" {
		t.Fatalf("unexpected URL: %+v", ep.URL)
	}

	if err := db.Create(&JobLog{Err: errors.New("boom")}).Error; err != nil {
		t.Fatal(err)
	}
	var log JobLog
	if err := db.First(&log).Error; err != nil {
		t.Fatal(err)
	}
	if log.Err == nil || log.Err.Error() != "boom" {
		t.Fatalf("unexpected error: %+v", log.Err)
	}
}
```

`nil` error 会写成 NULL，读回仍为 `nil`。GORM 自带的 `serializer:json` 用于 `Extra`、`Assets`、`Result` 等字段，读写自动编解码 JSON。

## Cookie 与 CookieJar

`Cookie` 保存单个 cookie 的 `Name`、`Value`、`Quoted`，`CookieJar` 用一个 `*url.URL` 指定作用域，把 `http.CookieJar` 中的 cookie 持久化到数据库。

```go
func TestReadmeCookieJar(t *testing.T) {
	db, err := model.Database(filepath.Join(t.TempDir(), "cookie.db")).Open(&model.CookieJar{}, &model.Cookie{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()

	u, err := url.Parse("https://example.com/api")
	if err != nil {
		t.Fatal(err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	jar.SetCookies(u, []*http.Cookie{{Name: "session", Value: "abc"}})

	record := &model.CookieJar{URL: u, Jar: jar}
	if err := db.Create(record).Error; err != nil {
		t.Fatal(err)
	}

	var loaded model.CookieJar
	if err := db.Preload("Cookies").First(&loaded, record.ID).Error; err != nil {
		t.Fatal(err)
	}
	cookies := loaded.Jar.Cookies(u)
	if len(cookies) != 1 || cookies[0].Name != "session" || cookies[0].Value != "abc" {
		t.Fatalf("unexpected cookies: %+v", cookies)
	}
}
```

- `(*Cookie).From(*http.Cookie)` / `(*Cookie).To() *http.Cookie`：只搬运 `Name`、`Value`、`Quoted`，Path / Domain / Expires 不保存。
- `FromHTTPCookies([]*http.Cookie) []Cookie`：跳过 `Name` 为空的 cookie。
- `ToHTTPCookies([]Cookie) []*http.Cookie`：逐个调用 `To`。
- `(*CookieJar).ReadFrom(http.CookieJar)`：把 `jar.Cookies(c.URL)` 追加到 `Cookies`（不先清空）。
- `(*CookieJar).WriteTo(http.CookieJar)`：把 `Cookies` 通过 `SetCookies` 写进目标 jar；jar 为 nil 时不做任何事。
- `AfterFind`：`Jar` 为 nil 时先 `cookiejar.New(nil)`，再 `WriteTo(Jar)`。
- `BeforeSave`：`Jar` 非 nil 时执行 `ReadFrom(Jar)`。

## API

### 数据库与模型

| 符号 | 说明 |
| --- | --- |
| `type Database string` | SQLite 数据源名 |
| `func (d Database) Open(dst ...any) (*gorm.DB, error)` | 打开数据库并 AutoMigrate |
| `type User struct` | 用户模型，主键 `UID` |
| `type Extra map[string]any` | 可 JSON 序列化的扩展字段 |
| `type Role uint64` | 用户权限枚举 |
| `Invalid` / `Normal` / `Trusted` / `Admin` / `Owner` | 权限常量（0~4） |
| `func (r Role) IsAdmin() bool` | 是否为 Admin 或 Owner |
| `func (r Role) IsOwner() bool` | 是否为 Owner |
| `type Blog struct` | 博文 / 评论模型 |
| `func (b *Blog) Match(tx *gorm.DB) *gorm.DB` | 按 mid/site/type/version 匹配 |
| `func (b *Blog) BeforeCreate(tx *gorm.DB) error` | 重置 ID/Created、处理 Reply |
| `func (b Blog) String() string` | 生成 `@昵称:正文` 或转发串 |
| `type Task struct` | 抓取任务模型 |
| `func (t *Task) BeforeCreate(*gorm.DB) error` | 重置 ID/CreatedAt/Logs |
| `func (t *Task) AfterFind(tx *gorm.DB) error` | 统计 ForkCount |
| `type Filter struct` | 博文筛选条件 |
| `func (f Filter) IsZero() bool` | 四个字符串条件是否全空 |
| `func (f Filter) IsValid() bool` | 非零且 TaskID 非 0 |
| `type RequestLog struct` | 一次请求的记录 |

### 序列化器与 Cookie

| 符号 | 说明 |
| --- | --- |
| `type Serializer[T any, V driver.Value] struct` | 泛型序列化器，字段 `Scanner func(V) (T, error)` / `Valuer func(T) (V, error)` |
| `func (s Serializer[T, V]) Scan(ctx context.Context, field *schema.Field, dst reflect.Value, dbValue any) error` | 从数据库值还原字段；nil 保持原值，类型不符或 Scanner 出错时返回错误 |
| `func (s Serializer[T, V]) Value(ctx context.Context, field *schema.Field, dst reflect.Value, fieldValue any) (any, error)` | 把字段值转成数据库值；nil 返回 nil，类型不符或 Valuer 出错时返回错误 |
| `ErrorSerializer` | `Serializer[error, string]`，需自行注册名 |
| `URLSerializer` | `Serializer[*url.URL, string]`，注册名 `url` |
| `type Cookie struct` | cookie 存储模型 |
| `func (c *Cookie) From(*http.Cookie)` / `To() *http.Cookie` | http.Cookie 与模型互转 |
| `func FromHTTPCookies([]*http.Cookie) []Cookie` / `ToHTTPCookies([]Cookie) []*http.Cookie` | 批量互转，From 跳过空 Name |
| `type CookieJar struct` | 按 URL 持久化 `http.CookieJar` |
| `func (c *CookieJar) ReadFrom(http.CookieJar)` / `WriteTo(http.CookieJar)` | jar 与 Cookies 互相同步 |
| `func (c *CookieJar) AfterFind(*gorm.DB) error` / `BeforeSave(*gorm.DB) error` | 查询后填充 Jar / 保存前同步 Cookies |

## 注意事项

1. **`Task` / `RequestLog` 当前无法 AutoMigrate**：`RequestLog.Error` 的静态类型是 `error` 接口且没有 serializer tag，GORM v1.31.1 解析字段时报 `failed to parse field: Error, error: unsupported data type`；由于 `Task.Logs` 依赖它，`AutoMigrate(&Task{})` 同样失败。需要使用时，给 `Error` 加可用的 serializer tag 并注册对应序列化器（例如 `ErrorSerializer`）。
2. **has-many 表要显式迁移**：`Open(&Blog{})` 不会再带出 `users`（`Blog` 已没有 `User` 关联）；需要 User 表时显式传入 `&User{}`。`CookieJar` 的 `cookies`、`Task` 的 `filters` / `request_logs` 也必须单独传入。
3. **`BeforeCreate` 会重置主键**：`Blog` 与 `Task` 都会把 `ID` 置 0；`Blog` 还会清空 `Created`。所以 `Create` 永远是新增。`Plaintext` 不再自动生成，`Create` / `Save` 前都要自己填。
4. **Cookie 会重复**：`Cookie` 没有主键，`BeforeSave` 又是追加而不是覆盖；对同一个 `CookieJar` 反复 `Save` 会让 `cookies` 行数持续增长。覆盖前应先清空 `Cookies` 或删除旧行。
5. **查询 CookieJar 必须 Preload**：不写 `Preload("Cookies")` 时 `Cookies` 为空，`AfterFind` 不会把任何 cookie 写回 `Jar`。
6. **`CookieJar.URL` 不能为 nil**：`ReadFrom` / `WriteTo` 会把它传给 `cookiejar`，nil 会触发空指针 panic。
7. **软删除不级联**：`CookieJar.DeletedAt` 只隐藏 jar，不会删除对应的 `cookies` 行。