package filler_test

import (
	"strings"
	"testing"
	"text/template"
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
		t.Errorf("Title = %q, want %q", out.Title, " 你好！")
	}
	if out.SingleTitle != "查看原文" {
		t.Errorf("SingleTitle = %q, want %q", out.SingleTitle, "查看原文")
	}
	if out.SingleURL != "https://httpbin.org" {
		t.Errorf("SingleURL = %q, want %q", out.SingleURL, "https://httpbin.org")
	}
	if out.Text == "" {
		t.Error("Text is empty")
	}
}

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
