package pydantic_test

import (
	"strings"
	"testing"
	"time"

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
		got := string(b)
		for _, want := range []string{"class Profile(BaseModel):", "user_id: str", "nick: str", "age: int"} {
			if !strings.Contains(got, want) {
				t.Fatalf("generated model does not contain %q:\n%s", want, got)
			}
		}
		t.Log(got)
	}
}
func parseOne(t *testing.T, v any) string {
	t.Helper()
	files := pydantic.Parse(v)
	if len(files) != 1 {
		t.Fatalf("len(files) = %d, want 1", len(files))
	}
	for _, file := range files {
		b, err := file.MarshalText()
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	return ""
}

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
		"class Base(BaseModel):",
		"class Post(Base):",
		"class Meta(BaseModel):",
		"class Item(BaseModel):",
		"items: List[Item]",
		"published: datetime.datetime",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("generated model does not contain %q:\n%s", want, got)
		}
	}
}
