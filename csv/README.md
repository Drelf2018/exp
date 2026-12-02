# csv

用 `csv` 标签把 Go 结构体切片写成 CSV，或按表头把 CSV 读回结构体。

列的顺序可以由结构体字段声明顺序决定，也可以用 `Header` 接口重排、裁剪。

单个字段的编解码可以通过 `Marshaler` `Unmarshaler` 接口自定义。

## 安装

```bash
go get github.com/Drelf2018/exp/csv
```

模块路径是 `github.com/Drelf2018/exp/csv`，只依赖标准库，需要 Go 1.18 及以上。

## 快速开始

```go
package csv_test

import (
	"testing"

	"github.com/Drelf2018/exp/csv"
)

type User struct {
	Name string `csv:"姓名"`
	Age  int    `csv:"年龄"`
	Note string `csv:"备注"`
}

func TestReadmeQuickStart(t *testing.T) {
	users, err := csv.Unmarshal[User]([]byte("姓名,备注,年龄\n张三,你好,18\n"))
	if err != nil {
		t.Fatal(err)
	}
	users[0].Note = "hello"

	s, err := csv.MarshalText(users)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(s)
	// 姓名,年龄,备注
	// 张三,18,hello
}
```

## 字段标签

`csv` 标签的规则如下：

- 只处理导出字段，且标签值必须非空。
- 标签值既是写出的表头名，也是读入时的匹配键，大小写敏感。
- 读数据时按表头名字匹配字段标签，无需考虑列顺序。
- 写数据时默认按字段声明顺序输出表头。

字段值支持以下类型：

| 字段类型 | 读取 | 写出 |
| --- | --- | --- |
| `string` | 原样赋值 | 原样输出 |
| `bool` | `strconv.ParseBool` | `strconv.FormatBool` |
| 有符号整数 | `strconv.ParseInt` | `strconv.FormatInt` |
| 无符号整数 | `strconv.ParseUint` | `strconv.FormatUint` |
| `float32` `float64` | `strconv.ParseFloat` | `strconv.FormatFloat` |
| `[]byte` | 复制字符串内容 | 按字符串输出 |
| `*T`（T 为上述类型） | 为 nil 时先分配再递归 | nil 输出空串，否则递归 |
| `Unmarshaler` | `UnmarshalCSV` |  |
| `Marshaler` |  | `MarshalCSV` |

## 按表头读取

反序列化时以第一条记录作为为表头，后续记录才是数据：

- 表头列与字段标签一一匹配，匹配到的列写入字段。
- 表头中匹配不上任何字段的列被忽略。
- 字段没有出现在表头里时保持零值。
- 表头一个字段都匹配不上时返回 `(nil, nil)`，不报错。
- 空输入时 `reader.Read` 返回 `io.EOF`，`Unmarshal*` 会把该错误原样返回。
- 只去掉首列表头前的 UTF-8 BOM，其它位置的 BOM 不去。
- 内部强制设置 `ReuseRecord = true`；传入的 `ReaderHandler` 在读取表头之前执行。
- 未显式设置 `FieldsPerRecord` 时，标准库会用表头列数固定后续每行的列数，列数不符会报 `record on line N: wrong number of fields`。

```go
func TestReadmeUnmarshalHeader(t *testing.T) {
	users, err := csv.Unmarshal[User]([]byte(`年龄,姓名,多余列
18,张三,x
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].Name != "张三" || users[0].Age != 18 || users[0].Note != "" {
		t.Fatalf("unexpected users: %+v", users)
	}
}
```

## 用 Header 重排或裁剪列

让元素类型实现 `Header` 即可指定写出的表头：

```go
type UserByAge User

func (UserByAge) CSVHeader() []string {
	return []string{"年龄", "姓名"}
}

func TestReadmeHeader(t *testing.T) {
	var _ csv.Header = UserByAge{}

	out, err := csv.MarshalText([]UserByAge{{Name: "张三", Age: 18, Note: "hello"}})
	if err != nil {
		t.Fatal(err)
	}
	const want = `年龄,姓名
18,张三
`
	if out != want {
		t.Fatalf("MarshalText = %q, want %q", out, want)
	}
}
```

规则与边界：

- `CSVHeader()` 返回的名字按标签匹配字段，顺序就是输出列顺序；`Note` 没有出现在表头里，所以被裁掉。
- 表头里写了不存在的名字时，该列仍然输出，但每行都是空字符串。
- `CSVHeader()` 返回空切片时什么也不写，连表头都不写。
- `records` 为空时同样什么也不写，不输出表头。
- 类型断言发生在 `records[0]` 的值上，因此 `CSVHeader` 要由元素的值类型实现；`[]X` 的 `records[0]` 是 `X`，只定义在 `*X` 上的方法不会被识别。
- 字段匹配只看外层结构体的直接字段，**嵌入结构体的标签不会被展开**。要复用字段请用定义类型 `type UserByAge User`，不要用 `struct{ User }`。

## 写文件与 BOM

`MarshalFile` 会先创建/截断文件（`O_WRONLY|O_CREATE|O_TRUNC`，权限 `os.ModePerm`），写入 UTF-8 BOM（`\uFEFF`），再把 CSV 内容写进去。`Marshal`、`MarshalText`、`MarshalWriter` 都不写 BOM。

```go
func TestReadmeMarshalFileBOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "users.csv")
	users := []User{{Name: "张三", Age: 18, Note: "hello"}}
	if err := csv.MarshalFile(path, users); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(b, []byte("\uFEFF")) {
		t.Fatalf("file does not start with BOM: %q", b)
	}
}
```

读取侧只处理首列表头前的 BOM，所以 `MarshalFile` 写出的文件可以直接被 `UnmarshalFile` 读回。注意即使 `records` 为空，`MarshalFile` 也会创建文件并写入一个 BOM。

## 读写器参数

`ReaderHandler` 在读取前修改 `*csv.Reader`，`WriterHandler` 在写入前修改 `*csv.Writer`：

| `ReaderHandler` | 作用 |
| --- | --- |
| `Comma(c rune)` | 设置字段分隔符（默认 `,`） |
| `Comment(c rune)` | 设置注释字符 |
| `FieldsPerRecord(i int)` | 设置每行预期字段数 |
| `LazyQuotes` | 放宽引号规则 |
| `TrimLeadingSpace` | 忽略字段前导空格 |

| `WriterHandler` | 作用 |
| --- | --- |
| `WriterComma(c rune)` | 设置字段分隔符（默认 `,`） |
| `UseCRLF` | 用 `\r\n` 作为行终止符 |

```go
func TestReadmeUnmarshalFileHandlers(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.csv")
	if err := os.WriteFile(in, []byte(`# 注释
姓名;备注;年龄
张三;你好;18
`), 0o644); err != nil {
		t.Fatal(err)
	}
	users, err := csv.UnmarshalFile[User](in,
		csv.Comma(';'), csv.Comment('#'), csv.TrimLeadingSpace)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].Name != "张三" {
		t.Fatalf("unexpected users: %+v", users)
	}

	out := filepath.Join(dir, "out.csv")
	if err := csv.MarshalFile(out, users,
		csv.WriterComma(';'), csv.UseCRLF); err != nil {
		t.Fatal(err)
	}
}
```

`WriterHandler` 只在 `records` 非空时才会被应用；`ReaderHandler` 总是先应用再读表头。

## 自定义字段编解码

```go
type Marshaler interface {
	MarshalCSV() (string, error)
}

type Unmarshaler interface {
	UnmarshalCSV(string) error
}
```

写和读的接口断言方式不同，方法集要放对：

- 写：直接对字段值做类型断言，不会取地址。值字段必须在值类型上实现 `MarshalCSV`；指针字段可以用值接收者或指针接收者。
- 读：只检查字段类型本身是否实现 `Unmarshaler`。`*T` 字段要由 `*T` 实现 `UnmarshalCSV`，nil 指针会先分配；`T` 字段需要方法在 `T` 上（值接收者无法把结果写回，基本不实用）。

```go
type Date time.Time

func (d Date) MarshalCSV() (string, error) {
	return time.Time(d).Format("2006-01-02"), nil
}

func (d *Date) UnmarshalCSV(s string) error {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return err
	}
	*d = Date(t)
	return nil
}

type Event struct {
	At   *Date  `csv:"日期"`
	Name string `csv:"名称"`
}

func TestReadmeDate(t *testing.T) {
	var _ csv.Marshaler = Date{}
	var _ csv.Unmarshaler = (*Date)(nil)

	events, err := csv.Unmarshal[Event]([]byte(`日期,名称
2022-07-12,发布
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].At == nil {
		t.Fatalf("unexpected events: %+v", events)
	}
	if got := time.Time(*events[0].At).Format("2006-01-02"); got != "2022-07-12" {
		t.Fatalf("At = %q", got)
	}
}
```

指针字段为 nil 时，写入会走“空串”分支，**前提是该指针类型没有实现 `Marshaler`**。如果值接收者的 `MarshalCSV` 让 `*T` 也实现了接口，nil 指针会被直接调用方法并 panic。

## 完整示例：账单导入导出

把自定义类型、表头匹配和 `Header` 组合起来，就是最初那个记账 App 的用例：

```go
type QTime time.Time

func (q QTime) MarshalCSV() (string, error) {
	return (time.Time)(q).Format("2006-01-02 15:04"), nil
}

func (q *QTime) UnmarshalCSV(s string) error {
	t, err := time.Parse("2006/1/2 15:04", s)
	if err != nil {
		return err
	}
	*q = QTime(t)
	return nil
}

type Tags []string

func (t Tags) MarshalCSV() (string, error) {
	if len(t) == 0 {
		return "", nil
	} else if len(t) == 1 {
		return t[0], nil
	}
	return "#" + strings.Join(t, "#"), nil
}

func (t *Tags) UnmarshalCSV(s string) error {
	var tags Tags
	for _, v := range strings.Split(s, "#") {
		if v != "" {
			tags = append(tags, v)
		}
	}
	*t = tags
	return nil
}

type Image url.URL

func (i Image) MarshalCSV() (string, error) {
	return (*url.URL)(&i).String(), nil
}

func (i *Image) UnmarshalCSV(s string) error {
	u, err := url.Parse(s)
	if err != nil {
		return err
	}
	*i = Image(*u)
	return nil
}

type Bill struct {
	A1  *QTime  `csv:"时间"`
	A4  float64 `csv:"金额"`
	A2  string  `csv:"分类"`
	A3  string  `csv:"类型"`
	A5  string  `csv:"账户1"`
	A6  string  `csv:"账户2"`
	A7  string  `csv:"备注"`
	A8  string  `csv:"账单标记"`
	A9  string  `csv:"手续费"`
	A10 string  `csv:"优惠券"`
	A11 *Tags   `csv:"标签"`
	A12 *Image  `csv:"账单图片"`
}

type OrderedBill Bill

// 只导出四列，顺序由 CSVHeader 决定
func (OrderedBill) CSVHeader() []string {
	return []string{"时间", "类型", "金额", "账单图片"}
}

var bills = []byte(`时间,分类,类型,金额,账户1,账户2,备注,账单标记,手续费,优惠券,标签,账单图片
2022/7/12 21:20,三餐,支出,28.58,微信,,去肯德基吃汉堡,,,,种草,http://billimg.qianjiapp.com/a.jpg
2022/7/8 22:15,工资,收入,1000,,,7月份工资,,,,#老婆#旅行,
`)

func TestReadmeBill(t *testing.T) {
	records, err := csv.Unmarshal[Bill](bills)
	if err != nil {
		t.Fatal(err)
	}
	out, err := csv.MarshalText(records)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(out)
	// 时间,金额,分类,类型,账户1,账户2,备注,账单标记,手续费,优惠券,标签,账单图片
	// 2022-07-12 21:20,28.58,三餐,支出,微信,,去肯德基吃汉堡,,,,种草,http://billimg.qianjiapp.com/a.jpg
	// 2022-07-08 22:15,1000,工资,收入,,,7月份工资,,,,#老婆#旅行,

	ordered := make([]OrderedBill, len(records))
	for i, r := range records {
		ordered[i] = OrderedBill(r)
	}
	out, err = csv.MarshalText(ordered, csv.WriterComma('/'))
	if err != nil {
		t.Fatal(err)
	}
	t.Log(out)
	// 时间/类型/金额/账单图片
	// 2022-07-12 21:20/支出/28.58/"http://billimg.qianjiapp.com/a.jpg"
	// 2022-07-08 22:15/收入/1000/
}
```

完整测试见 [csv/csv_test.go](csv/csv_test.go) 的 `TestReadmeBill`。

第一次输出保留了结构体字段的声明顺序，第二次输出被 `CSVHeader` 裁剪成四列，并用 `/` 分隔；因为 URL 中含有 `/`，标准库会给它加上引号。

## API

反序列化：

| 符号 | 说明 |
| --- | --- |
| `Unmarshal[T](data []byte, handlers ...ReaderHandler) ([]T, error)` | 从字节切片读取 |
| `UnmarshalText[T](s string, handlers ...ReaderHandler) ([]T, error)` | 从字符串读取 |
| `UnmarshalReader[T](r io.Reader, handlers ...ReaderHandler) ([]T, error)` | 从 `io.Reader` 读取 |
| `UnmarshalFile[T](name string, handlers ...ReaderHandler) ([]T, error)` | 打开文件读取，结束后关闭 |
| `UnmarshalCSVReader[T](reader *csv.Reader, handlers ...ReaderHandler) ([]T, error)` | 从现成的 `*csv.Reader` 读取 |

序列化：

| 符号 | 说明 |
| --- | --- |
| `Marshal[T](records []T, handlers ...WriterHandler) ([]byte, error)` | 写入字节切片，不写 BOM |
| `MarshalText[T](records []T, handlers ...WriterHandler) (string, error)` | 写入字符串，不写 BOM |
| `MarshalWriter[T](w io.Writer, records []T, handlers ...WriterHandler) error` | 写入 `io.Writer`，不写 BOM |
| `MarshalFile[T](name string, records []T, handlers ...WriterHandler) error` | 写入文件，带 BOM |
| `MarshalCSVWriter[T](writer *csv.Writer, records []T, handlers ...WriterHandler) error` | 写入现成的 `*csv.Writer` |

类型与处理器：

| 符号 | 说明 |
| --- | --- |
| `type ReaderHandler func(*csv.Reader)` | 读取器预处理函数 |
| `type WriterHandler func(*csv.Writer)` | 写入器预处理函数 |
| `type Header interface { CSVHeader() []string }` | 自定义写出表头 |
| `type Marshaler interface { MarshalCSV() (string, error) }` | 自定义字段序列化 |
| `type Unmarshaler interface { UnmarshalCSV(string) error }` | 自定义字段反序列化 |
| `Comma`、`Comment`、`FieldsPerRecord`、`LazyQuotes`、`TrimLeadingSpace` | 读取器参数 |
| `WriterComma`、`UseCRLF` | 写入器参数 |

## 注意事项

- `T` 必须是结构体：`keys` 会对 `T` 调用 `NumField`，传 `int`、`[]byte` 等类型会 panic。
- 没有字段标签时 `Marshal` 返回空内容而不是表头，`Unmarshal` 返回 `(nil, nil)`。
- 反序列化出错时返回 `nil, err`，已经读到的记录会被丢弃；错误来自 `strconv` 或 `csv: failed to ...` 两种形式。
- `Marshal` 系列在出错时直接返回，不会调用 `writer.Flush()`，所以返回值可能为空或不完整；自己持有 `*csv.Writer` 时应自行 `Flush`。
- `MarshalCSVWriter` 会在成功路径末尾调用 `Flush` 并返回 `writer.Error()`。
- `float32` 的读取位宽是 32：`1e40` 这类超出范围的值会返回 `strconv.ParseFloat` 的范围错误，不会被写成 `+Inf`；`float64` 按 64 位解析。