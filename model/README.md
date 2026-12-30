# model

基于 GORM 的博文模型：`Author` / `Post` / `Blog` 描述作者信息快照、单条博文（含回复、转发与评论）及其关系，另外提供通用的 `Serializer` 与 URL / error 序列化器。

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
	"time"

	"github.com/Drelf2018/exp/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestReadmeQuickStart(t *testing.T) {
	// 打开（不存在则创建）SQLite 文件，再迁移需要的模型
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "data.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Blog{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()

	// Blog 内嵌 Post；Plaintext 不由 BeforeCreate 自动生成
	blog := &model.Blog{
		Post: model.Post{
			Author: model.Author{UID: "u-1", Name: "alice"},
			Site: "weibo", Type: model.TypeBlog,
			MID: "m-1", Version: "0", URL: "https://weibo.com/1",
			Time: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC),
			Content: "<p>你好，<b>世界</b></p>", Plaintext: "你好，世界",
			Visibility: model.VisibilityPublic,
		},
	}
	if err := db.Create(blog).Error; err != nil {
		t.Fatal(err)
	}

	// 评论：Type 为 comment，Reply 指向被回复的博文时复用其主键，BlogID 指向根博文
	comment := &model.Blog{
		Post: model.Post{
			Author: model.Author{UID: "u-2", Name: "bob"},
			Site: "weibo", Type: model.TypeComment,
			MID: "m-2", Version: "0", Content: "第一条评论",
		},
		Reply: blog, BlogID: &blog.ID,
	}
	if err := db.Create(comment).Error; err != nil {
		t.Fatal(err)
	}
	if comment.ReplyID == nil || *comment.ReplyID != blog.ID {
		t.Fatalf("ReplyID = %v, want %d", comment.ReplyID, blog.ID)
	}
	// AfterCreate 清空 Reply，只留下 ReplyID，需要回复链时再用 Chain 查回
	if comment.Reply != nil {
		t.Fatal("AfterCreate 后 Reply 应为 nil")
	}
	chain, err := comment.Chain(db)
	if err != nil {
		t.Fatal(err)
	}
	if chain.Reply == nil || chain.Reply.ID != blog.ID {
		t.Fatalf("Chain 没有接回被回复的博文: %+v", chain)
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

本包只定义模型，不负责开库。自己 `gorm.Open` + `AutoMigrate` 即可，数据源名（文件路径或 DSN）直接交给 `sqlite.Open`：

```go
func TestReadmeOpen(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "data.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Blog{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
}
```

- `AutoMigrate` 失败要当错误处理：`db` 非 nil 不代表迁移成功。
- 只有一个模型 `Blog`：`Reply` 与 `Comments` 都是自关联，`AutoMigrate(&model.Blog{})` 一次就够，只会创建 `blogs` 一张表。
- 表名按 GORM 约定是 `blogs`。`AutoMigrate` 只会补列、补索引，不会删除不再存在的旧列。

## 模型

### Type

`Type` 是 `string` 的命名类型，预置了四种常见的博文类型；底层仍是字符串，也可以使用自定义值。

| 常量 | 值 | 说明 |
| --- | --- | --- |
| `TypeBlog` | `blog` | 博客 |
| `TypeLike` | `like` | 点赞 |
| `TypeRepost` | `repost` | 转发 |
| `TypeComment` | `comment` | 评论 |

### Visibility

`Visibility` 是 `string` 的命名类型，描述博文的可见性；零值 `""` 表示未知／未填写，也可以用自定义值。

| 常量 | 值 | 说明 |
| --- | --- | --- |
| `VisibilityPublic` | `public` | 公开 |
| `VisibilityGroup` | `group` | 群组 |
| `VisibilityFollowers` | `followers` | 仅关注 |
| `VisibilitySubscribers` | `subscribers` | 仅订阅 |
| `VisibilityFriends` | `friends` | 好友圈 |
| `VisibilityPrivate` | `private` | 私密 |

### Author

`Author` 是获取博文时的作者信息快照，被 `Post` 内嵌，字段逐层提升（`post.UID`、`blog.Name` 都能直接用），JSON 输出也是平铺的。

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `UID` | `string` | 作者标识符，索引 `idx_blogs`（随 `Post` 落到 `blogs` 表） |
| `Name` / `Avatar` / `Banner` / `Description` | `string` | 昵称 / 头像 / 头图 / 简介 |
| `Follower` / `Following` | `string` | 粉丝数 / 关注数（源码即为字符串） |

### Post

`Post` 保存单条博文／评论的公共字段，作者信息来自内嵌的 `Author`：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `Author` | `Author` | 作者信息，内嵌（字段提升，JSON 平铺），见上文 |
| `MID` | `string` | 博文标识符，列名固定为 `mid` |
| `URL` | `string` | 博文链接 |
| `Site` | `string` | 发布网站 |
| `Type` | `Type` | 博文类型，见上文 |
| `Time` | `time.Time` | 发布时间，索引 `idx_blogs` 中降序 |
| `Title` | `string` | 博文标题 |
| `Version` | `string` | 编辑版本，参与匹配 |
| `Content` | `string` | 原始内容（通常是 HTML） |
| `Plaintext` | `string` | 纯文本，需调用方自行填写 |
| `Visibility` | `Visibility` | 博文可见性，零值为空字符串（未知） |
| `Assets` | `[]string` | 资源链接，`serializer:json` |
| `Extra` | `map[string]any` | 扩展字段，`serializer:json` |

其中 `MID`、`Site`、`Type`、`Version` 是 `Match` 的四个键，创建时都要填好；`Plaintext` 不会由 `BeforeCreate` 自动生成，需要纯文本时在 `Create` 前自行设置，否则 `Blog.String` 会退回 `Content`。

### Blog

`Blog` 内嵌 `Post`，`Post` 又内嵌 `Author`，字段逐层提升：`blog.UID`、`post.Name` 都能直接访问。写结构体字面量时需显式写出内嵌字段（`Post: model.Post{Author: model.Author{...}}`）——本模块 `go.mod` 的语言版本是 1.18，不支持在字面量里直接写提升字段（那是 Go 1.27 的语法）。

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `ID` | `uint64` | 主键，自增 |
| `Created` | `time.Time` | 入库时间，`autoCreateTime` |
| `Reply` / `ReplyID` | `*Blog` / `*uint64` | 本博文关联的博文（被回复、被转发或被点赞的博文）及其主键。创建后 `Reply` 被清空，只留 `ReplyID` |
| `Comments` / `BlogID` | `[]*Blog` / `*uint64` | 本文的所有评论（含多级评论）及评论所属的源博文的主键 |

`Reply` 表示「本文关联的博文」：评论时是被回复的博文或评论（一级评论指向根博文，子评论指向父评论），转发时是被转发的原帖（`Type = TypeRepost`），点赞等包装场景也可以指向原博文。评论通过 `BlogID` 挂在根博文下：`BlogID = &blog.ID` 后，`Preload("Comments")` 能一次取回这篇博文下平铺的全部评论（多级评论通过 `ReplyID` 指向父评论）。

## 关联与索引

| 关联 | 外键 | 说明 |
| --- | --- | --- |
| `Blog.Reply` | `ReplyID` | belongs-to 自身，关联博文 |
| `Blog.Comments` | `BlogID` | has-many 自身，评论（含多级） |

SQLite 中实测创建的索引：

| 索引 | 表 | 列 |
| --- | --- | --- |
| `idx_blogs` | blogs | `uid`,`site`,`time desc` |
| `idx_match` | blogs | `mid`,`site`,`type`,`version` |

`Blog.Match` 的 WHERE 条件正好覆盖 `idx_match` 的四列：`mid`、`site`、`type`、`version`。

```go
func TestReadmeMatch(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "data.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Blog{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()

	blog := &model.Blog{
		Post: model.Post{
			Author: model.Author{UID: "u-1", Name: "alice"},
			Site:   "weibo",
			Type:   model.TypeBlog,
			MID:    "m-1", Version: "0", Content: "<p>x</p>",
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

## 方法

### Blog.BeforeCreate

插入前做两件事：

1. 把 `ID` 置 0，`Created` 置零。
2. 若 `Reply != nil`，用 `Reply.Match` 查关联博文是否已入库：查到则把 `ReplyID` 指向它并清空 `Reply`；查不到则保留 `Reply`，交给 GORM 作为嵌套关联插入。

`BeforeCreate` 不生成 `Plaintext`，也不清空 `Comments`。`Plaintext` 需要调用方在 `Create` 前自行填写。

### Blog.AfterCreate

嵌套关联保存完成后，`AfterCreate` 会把当前 `Blog` 的 `Reply` 清空，只保留 `ReplyID`。因此不论被关联的博文是原本已存在，还是由 GORM 随本次 `Create` 一起插入，`db.Create` 返回后调用方手里的 `Reply` 都是 `nil`。嵌套的博文本身仍会正常入库。需要完整的回复／转发链时，用 `Chain` 按外键重新取回。

### Blog.Chain

`Chain` 从当前 `Blog` 的副本出发，沿 `ReplyID` 逐级查库，把找到的每一级挂到 `Reply` 上并返回链头。它不修改调用方持有的原对象，也不会加载 `Comments`。

- 下一级记录不存在（`ID == 0`）或 `ReplyID == 0` 时停止，返回已找到的前缀，错误为 `nil`。
- 遇到已访问过的 ID 时停止，避免环。
- 中途查库出错时，返回已找到的前缀和该错误。调用方要先看 `err`，不能把部分链当完整链。

```go
chain, err := blog.Chain(db)
if err != nil {
	// chain 仍可能带有出错前已找到的前缀
}
for cur := chain; cur != nil; cur = cur.Reply {
	// 从 blog 到被回复／被转发的原帖
}
```

`Preload("Reply")` 只加载 GORM 配置的那一层。`Chain` 只沿 `ReplyID` 查完一条链，多层回复／转发链用 `Chain` 即可，不需要为每一层写 `Preload("Reply.Reply...")`。

### Blog.String

`Plaintext` 非空时用它，否则退回 `Content`；换行替换为空格并 `TrimSpace`。`Reply` 非 nil 时递归追加 `//` 和关联博文的 `String`（回复链／转发链）。

```go
func TestReadmeBlogString(t *testing.T) {
	if got := (&model.Blog{Post: model.Post{Author: model.Author{Name: "alice"}, Content: "a\nb"}}).String(); got != "@alice:a b" {
		t.Fatalf("String() = %q", got)
	}
	reply := &model.Blog{Post: model.Post{Author: model.Author{Name: "alice"}, Plaintext: "root"}}
	got := (&model.Blog{
		Post:  model.Post{Author: model.Author{Name: "bob"}, Plaintext: "hi"},
		Reply: reply,
	}).String()
	if got != "@bob:hi//@alice:root" {
		t.Fatalf("String() = %q", got)
	}
}
```

`db.Create` 返回后 `Reply` 已被清空（见 `BeforeCreate` / `AfterCreate`）。要从数据库重建完整链用 `Chain`。`String` 只读内存里的 `Reply`，不会自己查库。`Preload("Reply")` 只加载一层，多层链用 `Chain` 更方便。

## 序列化器

`Serializer[T, V]` 把 GORM 的序列化接口抽象成一对函数：`Scanner func(V) (T, error)` 负责读，`Valuer func(T) (V, error)` 负责写。`Scan` 在数据库值为 nil 时直接返回（字段保持原值），否则要求类型正好是 `V`；Scanner 的错误会向上返回。`Value` 对 nil 返回 `(nil, nil)`，字段值不是 `T` 时返回错误，Valuer 的错误也会向上返回。

包内的实现：

- `URLSerializer`：`Serializer[*url.URL, string]`，使用 `url.Parse`；没有注册名字，用前先 `schema.RegisterSerializer("url", model.URLSerializer)`。
- `ErrorSerializer`：`Serializer[error, string]`，没有注册名字，需要自己注册后才能用 tag 引用。

注册好之后就能把名字写在字段 tag 上，例如（`serializer:json` 是 GORM 内置的，不用注册）：

```go
type Endpoint struct {
	URL   *url.URL       `gorm:"serializer:url"`
	Extra map[string]any `gorm:"serializer:json"`
}
```

`url` 与 `error` 都要先注册名字，再用 tag 引用：

```go
func TestReadmeSerializers(t *testing.T) {
	schema.RegisterSerializer("url", model.URLSerializer)
	schema.RegisterSerializer("error", model.ErrorSerializer)

	type JobLog struct {
		ID  uint64
		Err error `gorm:"serializer:error"`
	}

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "serializer.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Endpoint{}, &JobLog{}); err != nil {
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
	if err := db.Create(&Endpoint{URL: u, Extra: map[string]any{"a": 1}}).Error; err != nil {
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

`nil` error 会写成 NULL，读回仍为 `nil`。GORM 自带的 `serializer:json` 用于 `Extra`、`Assets` 等字段，读写自动编解码 JSON。

## API

### 模型

| 符号 | 说明 |
| --- | --- |
| `type Type string` | 博文类型，可使用预置常量或自定义字符串 |
| `TypeBlog` / `TypeLike` / `TypeRepost` / `TypeComment` | 博文类型常量 |
| `type Visibility string` | 博文可见性，可使用预置常量或自定义字符串 |
| `VisibilityPublic` / `VisibilityGroup` / `VisibilityFollowers` / `VisibilitySubscribers` / `VisibilityFriends` / `VisibilityPrivate` | 博文可见性常量 |
| `type Author struct` | 作者信息快照，被 `Post` 内嵌 |
| `type Post struct` | 单条博文 / 评论的公共字段，内嵌 `Author` |
| `type Blog struct` | 博文 / 评论模型 |
| `func (b *Blog) Match(tx *gorm.DB) *gorm.DB` | 按 mid/site/type/version 匹配 |
| `func (b *Blog) BeforeCreate(tx *gorm.DB) error` | 重置 ID/Created、处理 Reply |
| `func (b *Blog) AfterCreate(tx *gorm.DB) error` | 嵌套关联保存完成后清空 Reply，只留 ReplyID |
| `func (b Blog) String() string` | 生成 `@昵称:正文` 或关联链字符串 |
| `func (b Blog) Chain(db *gorm.DB) (*Blog, error)` | 沿 ReplyID 逐级查库重建 Reply 链，出错时返回已找到的前缀和错误 |

### 序列化器

| 符号 | 说明 |
| --- | --- |
| `type Serializer[T any, V driver.Value] struct` | 泛型序列化器，字段 `Scanner func(V) (T, error)` / `Valuer func(T) (V, error)` |
| `func (s Serializer[T, V]) Scan(ctx context.Context, field *schema.Field, dst reflect.Value, dbValue any) error` | 从数据库值还原字段；nil 保持原值，类型不符或 Scanner 出错时返回错误 |
| `func (s Serializer[T, V]) Value(ctx context.Context, field *schema.Field, dst reflect.Value, fieldValue any) (any, error)` | 把字段值转成数据库值；nil 返回 nil，类型不符或 Valuer 出错时返回错误 |
| `ErrorSerializer` | `Serializer[error, string]`，需自行注册名 |
| `URLSerializer` | `Serializer[*url.URL, string]`，需自行注册名（示例用 `url`） |

## 注意事项

1. **`BeforeCreate` 会重置主键**：`Blog` 会把 `ID` 置 0、`Created` 置零，所以 `Create` 永远是新增。`Plaintext` 不会自动生成，`Create` / `Save` 前要自己填。
2. **`Create` 后 `Reply` 总是 nil**：关联博文已存在时，`BeforeCreate` 只保留 `ReplyID`。不存在时由 GORM 嵌套插入，再由 `AfterCreate` 清空 `Reply`。要重建回复／转发链用 `Chain(db)`，或按需 `Preload("Reply")`。
3. **`Match` 的键包含 `Type` 和 `Version`**：`Type` 或编辑版本 `Version` 不同的博文会被当成另一条记录，不会命中已有行。
4. **评论要自己挂 `BlogID`**：`BlogID` 指向根博文，`Comments` 靠它做 has-many；`ReplyID` 只表示直接回复／关联对象。用 `Preload("Comments")` 读回全部评论（含多级）。
5. **`Chain` 出错时仍会返回链**：返回值是错误发生前已经找到的前缀，不是完整链。`err != nil` 时要先处理错误。
