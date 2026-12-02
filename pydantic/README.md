# pydantic

把 Go 结构体反射成 Python pydantic `BaseModel` 源码的生成器。它读取字段名、`json` tag、`comment` / `description` tag 和包路径，按 Go 包生成 `.py` 文件：同包结构体输出为多个类，嵌入结构体作为父类，跨包结构体生成 `import` 和单独的文件。

## 安装

```bash
go get github.com/Drelf2018/exp/pydantic
```

该子包是独立 module（`github.com/Drelf2018/exp/pydantic`），`go.mod` 声明 `go 1.18`。字段名转换依赖 `github.com/Drelf2018/req/method.CamelToSnake`。

## 快速开始

```go
package pydantic_test

import (
	"strings"
	"testing"

	"github.com/Drelf2018/exp/pydantic"
)

type Profile struct {
	UserID string `json:"user_id" comment:"用户标识"`
	Nick   string `json:"nick,omitempty"`
	Age    int
}

func TestReadmeQuickStart(t *testing.T) {
	files := pydantic.Parse(&Profile{})
	if len(files) != 1 {
		t.Fatalf("len(files) = %d, want 1", len(files))
	}
	for _, file := range files {
		b, err := file.MarshalText()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "class Profile(BaseModel):") {
			t.Fatalf("unexpected model:\n%s", b)
		}
		t.Log(string(b))
	}
}
```

完整测试见 [pydantic/pydantic_test.go](pydantic/pydantic_test.go)。

生成的 Python 源码：

```python
from typing import Any, Dict, List, Optional

from pydantic import BaseModel, Field


class Profile(BaseModel):
    user_id: str  # 用户标识
    nick: str
    age: int
```

`Parse` 返回 `map[string]*File`：每个 Go 包对应一个 `File`。`File.MarshalText` 生成完整源码，`File.Save` 写单个文件，包级 `Save` 会先创建目录再把所有文件写进去。

## 解析与输出文件

`File.Name` 与 `Parse` 返回值的 key 都是 `reflect.Type.PkgPath()` 把 `-` 全部替换成 `_` 后的包路径；普通包是完整 import path，`main` 包则是 `main`。它不是短包名，源码里 `Name` 字段的注释写作“包名”，实际值包含路径。保存时文件名取 `filepath.Base(File.Name + ".py")`，所以 `model` 包生成 `model.py`。

`pydantic.Parse` 的 key 就是 `File.Name`。`pydantic.Save("models", v...)` 用 `os.MkdirAll` 创建目录，再逐个调用 `File.Save`；`File.Save` 自己不创建目录。若传入的 `Profile` 定义在 `package main`，输出是 `models/main.py`；定义在 `model` 包则是 `models/model.py`。

`Indent` 是包级变量，控制嵌套类和字段的缩进，默认四个空格。拿到 `File` 后可以用 `File.Parse` 继续解析其他结构体（结果仍按包写入 `f.Files`），用 `File.MarshalText` 取源码，用 `File.Save` 写单个文件。

## 类型映射

| Go 类型 | 生成的 Python 类型 |
| --- | --- |
| `bool` | `bool` |
| `int`、`int8`、`int16`、`int32`、`int64`、`uint`、`uint8`、`uint16`、`uint32`、`uint64`、`uintptr` | `int` |
| `float32`、`float64` | `float` |
| `string` | `str` |
| `[]byte`、`[N]byte` | `bytes` |
| `[]T`、`[N]T` | `List[T]` |
| `map[K]V` | `Dict[K, V]` |
| `*T`（任意层指针） | `Optional[T]` |
| `time.Time` | `datetime.datetime` |
| 同包命名结构体 | 类名 |
| 匿名结构体 | 以字段名命名的嵌套类 |
| 跨包结构体 | `包名.类名`，并生成该包的文件 |
| 嵌入结构体 | 父类 |
| `any`、其他 interface | `Any` |
| `chan`、`func`、`complex64`、`complex128`、`unsafe.Pointer` | `Any` |

标量、切片、map、指针等按 `reflect.Kind` 判断，不保留底层类型的命名别名；例如 `type Role uint64` 生成 `int`。命名结构体则保留类型名：同包生成同名类，跨包生成 `包名.类名`。`time.Duration` 是 `int64`，同样生成 `int`；只有精确的 `time.Time` 才生成 `datetime.datetime`。多层指针只包一层 `Optional`。指针出现在元素类型里时也按同样规则组合，例如 `[]*Blog` 生成 `List[Optional["Blog"]]`。

## 字段名、json tag 与注释

字段名由 `method.CamelToSnake` 转换：连续大写字母只在第一个大写字母前加下划线。例如 `ID` → `id`、`UserID` → `user_id`、`MID` → `mid`、`URL` → `url`、`CreatedAt` → `created_at`、`APIKey` → `apikey`。

`json` tag 的处理规则：

- 先去掉末尾精确的 `",omitempty"`，剩下的部分作为 alias。
- alias 为 `"-"` 时跳过该字段；因此 `json:"-"` 和 `json:"-,omitempty"` 都不输出。
- alias 为空（没有 tag、空 tag，或只有 `",omitempty"`）时不生成 `Field`。
- alias 与下划线字段名相同时也不生成 `Field`；只有两者不同才写成 `Field(alias="...")`。

未导出字段直接跳过。注释优先取 `comment` tag，没有再取 `description` tag；不读取 Go 的普通注释。注释会以 `  # 注释` 追加在字段行尾。下面的测试用 `parseOne` 取生成源码；该辅助函数定义在 [pydantic/pydantic_test.go](pydantic/pydantic_test.go)。

```go
type Item struct {
	CreatedAt time.Time `json:"created,omitempty" comment:"创建时间"`
	UserID    string    `json:"user_id"`
	Secret    string    `json:"-"`
	Note      string    `description:"备注"`
}

func TestReadmeItem(t *testing.T) {
	got := parseOne(t, &Item{})
	for _, want := range []string{
		`created_at: datetime.datetime = Field(alias="created")  # 创建时间`,
		"user_id: str",
		"note: str  # 备注",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("generated model does not contain %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "secret") {
		t.Fatalf("json:\"-\" field should be skipped:\n%s", got)
	}
}
```

模型部分生成：

```python
class Item(BaseModel):
    created_at: datetime.datetime = Field(alias="created")  # 创建时间
    user_id: str
    note: str  # 备注
```

## 嵌入与内联结构体

```go
type Base struct {
	ID uint64 `json:"id"`
}

type Post struct {
	Base
	Meta struct {
		Views int `json:"views" comment:"浏览量"`
	} `json:"meta"`
	Items []struct {
		Name string `json:"name"`
	} `json:"items"`
	Published time.Time `json:"published"`
}

func TestReadmeEmbedded(t *testing.T) {
	got := parseOne(t, &Post{})
	for _, want := range []string{
		"class Post(Base):",
		"class Meta(BaseModel):",
		"class Item(BaseModel):",
		"items: List[Item]",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("generated model does not contain %q:\n%s", want, got)
		}
	}
}
```

生成结果（省略固定 import 头）：

```python
class Base(BaseModel):
    id: int


class Post(Base):

    class Meta(BaseModel):
        views: int  # 浏览量

    class Item(BaseModel):
        name: str

    meta: Meta
    items: List[Item]
    published: datetime.datetime
```

嵌入字段会写进 `Model.Parents`，多个嵌入用逗号连接成 `class X(A, B):`；没有嵌入时父类是 `BaseModel`。父类名可能被引号包裹，见下。匿名结构体类型的字段会变成嵌套类：类名取 Go 字段名（`Meta` → `Meta`），切片字段会先去掉一个末尾的 `s`（`Items` → `Item`，即使字段名原本不是复数），字段类型写成 `List[Item]`。既没有字段也没有内联类的类生成 `pass`。

嵌入字段必须是值类型结构体。嵌入 `*Base` 时 `Parents` 会得到 `Optional[...]`（可能是 `Optional["Base"]` 或 `Optional[Base]`），生成 `class X(Optional[...]):`，执行类定义时会抛 `TypeError: Cannot subclass typing.Optional[...]`；嵌入 interface 会得到 `Any`，Python 3.11 起 `typing.Any` 是类，`class X(Any):` 虽能定义，但生成的是普通类而不是 pydantic `BaseModel`（没有 `model_fields`，字段不参与校验），更早的 Python 则直接抛 `TypeError`。两者都不可用。另外，嵌入字段在读取 `json` tag 之前就被处理，`json:"-"` 不会阻止它成为父类。

父类名也会走同包类型的加引号逻辑：如果 `Base` 在当前类型之前已经被解析过（例如先 `Parse(&Base{})` 再 `Parse(&Derived{})`），`Parents` 会得到带引号的 `"Base"`，生成 `class Derived("Base"):`，同样不是合法 Python。只解析 `Derived`、让 `Base` 在本轮被首次发现时，才会得到 `class Derived(Base):`。

## 跨包类型

```go
package demo

import foobar "example.com/foo-bar"

type Holder struct {
	Item *foobar.Thing `json:"item"`
}
```

`demo.py` 会生成：

```python
import foo_bar
from typing import Any, Dict, List, Optional

from pydantic import BaseModel, Field


class Holder(BaseModel):
    item: Optional[foo_bar.Thing]
```

同时返回的 `File` 集合里会多出 `example.com/foo_bar`，并写出 `foo_bar.py`（省略 import 头）：

```python
class Thing(BaseModel):
    id: int
```

跨包字段的类型写成 `filepath.Base(包路径) + "." + 结构体名`。包路径中的 `-` 全部换成 `_`，存入 `File.Name`、`Import` 和 `Parse` 的 key；生成器不使用 Go 源码里的 import alias，也不读取 `package` 声明名；它先把包路径里的 `-` 换成 `_`，再取 basename 作为 Python 模块名。每个文件都会输出固定的 `from typing import Any, Dict, List, Optional` 和 `from pydantic import BaseModel, Field`，即使没有用到；其他 `import` 按发现顺序排列，不排序。

## 完整示例：model.Blog → model.py

```go
package tests_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Drelf2018/exp/model"
	"github.com/Drelf2018/exp/pydantic"
)

func TestReadmeSaveBlog(t *testing.T) {
	dir := t.TempDir()
	if err := pydantic.Save(dir, &model.Blog{}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "model.py"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "class Blog(BaseModel):") {
		t.Fatalf("model.py does not contain Blog:\n%s", b)
	}
}
```

该测试位于 [tests/pydantic_test.go](tests/pydantic_test.go)。

这个例子用 `exp/model` 的 `Blog` 作为输入；换成任意结构体时，只需替换传给 `Save` 的值。测试写入 `t.TempDir()`，文件名仍是 `model.py`；手动运行时把目录换成 `models` 即可得到 `models/model.py`。节选如下（`...` 表示省略的字段）：

```python
import datetime
from typing import Any, Dict, List, Optional

from pydantic import BaseModel, Field


class User(BaseModel):
    uid: str
    name: str
    role: int
    title: str
    created: datetime.datetime
    unban: datetime.datetime


class Blog(BaseModel):
    id: int
    uid: str
    ...
    assets: List[str]
    reply: Optional["Blog"]
    comments: List[Optional["Blog"]]
    uploader: Optional[User]
    extra: Dict[str, Any]
    created: datetime.datetime
```

`Blog.Uploader` 是 `*User`，所以 `User` 也会被生成，并因为输出顺序排在 `Blog` 前面。`Reply *Blog` 是自引用，写成字符串形式 `Optional["Blog"]`；`Comments []*Blog` 是“切片元素是指针”，生成 `List[Optional["Blog"]]`。`Extra` 的底层类型是 `map[string]any`，生成 `Dict[str, Any]`；`ReplyID`、`BlogID`、`UploaderID` 带 `json:"-"`，不会出现。`model.Role` 这类自定义整数类型按 Kind 变成 `int`。

## 与 pydantic v1 / v2 的兼容性

生成代码只使用 pydantic 的 `BaseModel` 和 `Field`，别名字段写成 `Field(alias="...")`；没有使用 `Config`、`model_config`、validator 等版本相关接口，也没有使用版本专属的导入。因此 v1 和 v2 都能导入这些类。

前向引用在两个版本里的处理不同：v1 可能把字符串注解保留为 `ForwardRef`；若出现这种情况，使用带自引用或后定义类引用的模型前需要调用对应类的 `update_forward_refs()`。v2 会自动重建，pydantic 2.10 下生成的 `model.py` 可直接导入并解析 `Optional["Blog"]`。

需要注意 `Optional[T]` 的默认值语义：pydantic v1 会给只有 `Optional` 注解的字段隐式默认 `None`，v2 仍将其视为必填。生成器不写默认值，所以同一份模型在 v2 下 `Optional` 字段仍然必须提供；若要统一两边行为，可在生成结果上自行补 `= None`。带 alias 的字段在 v1 和 v2 默认都按 alias 填充，生成代码没有设置 `populate_by_name` / `allow_population_by_field_name`。

## API

| 符号 | 签名 | 说明 |
| --- | --- | --- |
| `Indent` | `var Indent string = "    "` | `MarshalText` 的缩进字符串，默认四个空格 |
| `Parse` | `func Parse(v ...any) map[string]*File` | 解析若干结构体（值或指针），按包返回文件映射 |
| `Save` | `func Save(path string, v ...any) error` | 创建目录并把 `Parse` 得到的所有文件写入其中 |

`File` 的字段：

| 字段 | 类型与 tag | 说明 |
| --- | --- | --- |
| `Name` | `string` `json:"name"` | 包路径，`-` 已替换为 `_`；普通包为完整 import path |
| `Files` | `map[string]*File` `json:"-"` | 共享的“包路径 → 文件”映射 |
| `Import` | `[]string` `json:"import"` | 需要导入的包，按发现顺序 |
| `Models` | `[]*Model` `json:"models"` | 本包模型，按发现顺序追加 |

| 方法 | 签名 | 说明 |
| --- | --- | --- |
| `(*File).Parse` | `func (f *File) Parse(v any)` | 解析一个结构体，写入 `f.Files` 中对应包的文件 |
| `(*File).MarshalText` | `func (f *File) MarshalText() ([]byte, error)` | 输出完整 `.py` 内容：import 头加所有模型 |
| `(*File).Save` | `func (f *File) Save(path string) error` | 写入 `path` 下以 `File.Name` 的 basename 命名的 `.py`，不创建目录 |
| `(*Model).MarshalText` | `func (m *Model) MarshalText() ([]byte, error)` | 只输出一个类的文本，不含 import 头 |

`Model` 的字段：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `Name` | `string` | 类名；顶层取结构体名，内联取 Go 字段名 |
| `Inline` | `[]*Model` | 字段中定义的内联结构体 |
| `Fields` | `[][4]string` | 每项为 `[下划线字段名, Python 类型, alias, 注释]` |
| `Parents` | `[]string` | 嵌入类型名列表，直接拼成父类；可能带引号或 `Optional`，见嵌入小节 |

`*File` 和 `*Model` 都实现了 `encoding.TextMarshaler`。同包模型在文件中按发现顺序的逆序输出；字段注解中对自身或更早发现的同包类型的引用会加引号（如 `Optional["Blog"]`），其余字段引用直接写类名。父类名也走同一逻辑，可能因此变成非法父类，见“嵌入与内联结构体”。这样先输出的类可以被后输出的类直接引用。

## 注意事项

- `Parse` 和 `File.Parse` 只接受结构体或结构体指针；其他类型会 panic，消息形如 `invalid type: expected (a pointer to) a struct, got: int`。`Parse(nil)` / `File.Parse(nil)` 得到的 `reflect.Type` 为 nil，随后调用 `Kind()` 会触发 nil pointer panic。
- `File.Save` 不创建目录；目录不存在时写入失败。包级 `Save` 才会 `MkdirAll`。
- 对零值 `File` 调用 `File.Parse` 时，解析结果放在新建的 `f.Files` 里，`f` 自身的 `Name`、`Models` 仍为空；写文件应遍历 `f.Files`，或改用包级 `Parse` / `Save`。
- `json` tag 只识别末尾精确的 `",omitempty"`。`json:"created,string"` 的 alias 会是整个 `created,string`，并原样进入 `Field(alias=...)`。
- 输出目录是平铺的。两个包路径 basename 相同会写到同一个 `.py` 文件并互相覆盖，`import` 也会指向同一个模块名。
- `time.Time` 只识别精确类型；`time.Duration` 按 `int64` 生成 `int`。
- 字段名不做 Python 关键字转义。Go 字段 `Class` 会生成 `class: str`，这段 Python 会语法错误；需要改名或手动处理。