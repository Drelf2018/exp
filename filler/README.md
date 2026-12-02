# filler

把结构体字段的值当作 `text/template` 模板，按 `结构体名.字段名` 注册成模板集合，再用任意数据填充另一个同类型结构体里带模板的零值字段。适合拼接通知卡片、消息正文这类“模板就长在结构体里”的场景。

## 安装

```bash
go get github.com/Drelf2018/exp/filler
```

模块路径是 `github.com/Drelf2018/exp/filler`，只依赖标准库，需要 Go 1.18 及以上。

## 快速开始

```go
package filler_test

import (
	"testing"
	"time"

	"github.com/Drelf2018/exp/filler"
)

type DingTalkCard struct {
	Title       string
	Text        string
	SingleTitle string
	SingleURL   string
}

var card = DingTalkCard{
	Title: " {{.Message}}",
	Text: `### {{.Message}}

###### {{.Time.Format "2006-01-02 15:04:05"}}`,
	SingleTitle: "{{if .Data.button}}{{.Data.button}}{{end}}",
	SingleURL:   "{{if .Data.url}}{{.Data.url}}{{end}}",
}

func TestReadmeQuickStart(t *testing.T) {
	tmpl := filler.Must(card)

	var out DingTalkCard
	err := filler.Fill(tmpl, map[string]any{
		"Message": "你好！",
		"Time":    time.Date(2006, 1, 2, 15, 4, 5, 0, time.UTC),
		"Data": map[string]string{
			"button": "查看原文",
			"url":    "https://httpbin.org",
		},
	}, &out)
	if err != nil {
		t.Fatal(err)
	}

	if out.Title != " 你好！" {
		t.Errorf("Title = %q", out.Title)
	}
	if out.SingleTitle != "查看原文" {
		t.Errorf("SingleTitle = %q", out.SingleTitle)
	}
	if out.SingleURL != "https://httpbin.org" {
		t.Errorf("SingleURL = %q", out.SingleURL)
	}
}
```

完整测试见 [filler/filler_test.go](filler/filler_test.go)。

`card` 只负责提供模板；`out` 才是被填充的结果。`Fill` 只碰零值字段，所以 `out` 里预先赋过值的字段会保留。

## 模板命名

每个“导出且非零值的 string 字段”会创建一个模板，名字是 `结构体名.字段名`：

```go
type Inner struct {
	Value string
}

type Outer struct {
	Name  string
	Inner Inner
}

func TestReadmeNested(t *testing.T) {
	tmpl := filler.Must(Outer{Name: "{{.N}}", Inner: Inner{Value: "{{.V}}"}})
	names := make(map[string]bool)
	for _, tpl := range tmpl.Templates() {
		names[tpl.Name()] = true
	}
	for _, want := range []string{"Outer.Name", "Outer.Inner.Value"} {
		if !names[want] {
			t.Fatalf("template %q not found in %v", want, names)
		}
	}
}
```

嵌套的 struct 字段会递归展开，前缀逐层拼接。结构体名取自 `reflect.Type.Name()`：

- 匿名结构体的名字为空串，模板名会以点开头，例如 `.Title`。
- 类型名必须与 `Parse` 时的名字完全一致，`Fill` 才能查到模板；把同一个结构体定义成另一个类型名（哪怕字段相同）会导致静默不填充。
- 只有直接字段会参与，`*struct`、`int`、`interface{}` 等非 string、非 struct 字段一律忽略。

## Parse / New / Must

```go
func Parse(tmpl *template.Template, v any) error
func New(v any) (*template.Template, error)
func Must(v any) *template.Template
```

`Parse` 把结构体上的字符串解析进已有的模板集合，`New` 等价于 `template.New("")` 再 `Parse`，`Must` 在出错时直接 `panic(err)`。

```go
func TestReadmeFuncs(t *testing.T) {
	tmpl := template.New("").Funcs(template.FuncMap{"upper": strings.ToUpper})
	if err := filler.Parse(tmpl, DingTalkCard{Title: "{{upper .Message}}"}); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := tmpl.ExecuteTemplate(&b, "DingTalkCard.Title", map[string]any{"Message": "hi"}); err != nil {
		t.Fatal(err)
	}
	if b.String() != "HI" {
		t.Fatalf("rendered %q, want %q", b.String(), "HI")
	}
}
```

规则：

- `v` 可以是结构体，也可以是结构体指针；指针只会被解引用一层。
- 只有零值判断为假的 string 字段才会创建模板：`""` 被跳过，因为空模板没有意义。
- 嵌套 struct 字段递归解析；未导出字段、非 string 字段直接跳过。
- 模板语法错误原样返回，例如 `template: DingTalkCard.Title:1: unclosed action`。
- `New` / `Must` 内部新建的模板没有自定义函数，需要模板函数时请自己 `template.New(...).Funcs(...)` 后调用 `Parse`。

## Fill

```go
func Fill(tmpl *template.Template, data any, v any) error
```

`Fill` 遍历目标结构体，对每个“零值且能在模板集合中找到同名模板”的 string 字段执行模板并写回。`data` 会成为模板里的 `.`，`map`、结构体或任意值都可以：

```go
func TestReadmeFill(t *testing.T) {
	tmpl := filler.Must(DingTalkCard{Title: "{{.Message}}"})
	var out DingTalkCard
	if err := filler.Fill(tmpl, map[string]any{"Message": "hi"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.Title != "hi" {
		t.Fatalf("Title = %q", out.Title)
	}
}
```

关键行为：

- **必须传结构体指针**。传 `DingTalkCard{}` 会返回 `filler: invalid value: expected a pointer to a struct, got: main.DingTalkCard(struct)`；传 `(*DingTalkCard)(nil)` 也会返回错误（`got: *main.DingTalkCard(ptr)`），不会 panic。
- 只填零值字段。字段已经非空时不会被覆盖，即使模板存在。
- 只填有同名模板的字段。找不到模板就跳过，不报错，也不清空字段。
- 嵌套 struct 递归填充，规则与解析时一致。
- 模板执行失败会包装后返回：`filler: failed to execute template "DingTalkCard.Title": ...`。
- 重复调用 `Fill` 是“补空”语义：第一次填上的值在第二次不会被重新渲染。

## 字段处理规则

| 字段 | `Parse` | `Fill` |
| --- | --- | --- |
| 导出、非零 `string` | 创建模板 | 零值时执行模板并写回 |
| 导出、零值 `string` | 跳过，不创建模板 | 没有模板可查，保持零值 |
| 匿名或命名嵌套 `struct` | 递归 | 递归 |
| `*struct` | 忽略 | 忽略 |
| 非 `string`、非 `struct` | 忽略 | 忽略 |
| 未导出字段 | 忽略 | 忽略 |

注意“零值”只判断字段内容是否为空串：只包含空格的字符串不是零值，会被当成模板参与解析，也不会被 `Fill` 覆盖。

## API

| 符号 | 说明 |
| --- | --- |
| `Parse(tmpl *template.Template, v any) error` | 把结构体字段解析为模板，加入已有模板集合 |
| `New(v any) (*template.Template, error)` | 新建模板集合并解析结构体 |
| `Must(v any) *template.Template` | 同 `New`，失败时 panic |
| `Fill(tmpl *template.Template, data any, v any) error` | 用 `data` 填充结构体指针的零值字段 |

## 注意事项

- `Parse` 收到 typed nil 指针（如 `(*Card)(nil)`）时，会在构造错误信息时对零值 `reflect.Value` 调用 `Type()` 而 panic；需要判空后再传入。
- `Fill` 不负责清空或重置结构体，已赋值的字段永远保留。
- 模板名由类型名决定：`type A struct{...}` 与 `type B A` 是两套不同的模板名，不能互换 `Parse` / `Fill`。
- 想在模板里用自定义函数，必须在 `Parse` 之前对传入的 `tmpl` 调用 `Funcs`；`New` / `Must` 没有这个时机。
- 模板集合由调用方持有：对同一类型重复 `Parse` 会覆盖同名模板，不同类型只要名字不冲突就可以共存在一个集合里。