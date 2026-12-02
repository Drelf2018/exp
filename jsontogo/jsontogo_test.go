package jsontogo_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Drelf2018/exp/jsontogo"
)

func TestReadmeQuickStart(t *testing.T) {
	data := []byte(`{
  "id": 1,
  "user_name": "alice",
  "vip": true,
  "balance": 12.5,
  "created_at": "2024-01-02T15:04:05Z",
  "tags": ["go", "json"],
  "profile": {"city": "Shanghai"}
}`)

	code, err := jsontogo.Unmarshal(data, "User")
	if err != nil {
		t.Fatal(err)
	}
	got := string(code)
	for _, want := range []string{"type User struct", "CreatedAt time.Time", "Profile   struct"} {
		if !strings.Contains(got, want) {
			t.Fatalf("generated code does not contain %q:\n%s", want, got)
		}
	}
	t.Log(got)
}

type UserAPI struct {
	URL string
}

func (UserAPI) Method() string   { return http.MethodGet }
func (a UserAPI) RawURL() string { return a.URL }

func TestReadmeUnmarshalAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":1,"user_name":"alice"}`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chdir(old); err != nil {
			t.Errorf("restore cwd: %v", err)
		}
	}()

	if err := jsontogo.UnmarshalAPI(UserAPI{URL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "UserAPI.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "type UserAPIResponse struct") {
		t.Fatalf("unexpected output:\n%s", b)
	}
}
func TestReadmeConverterOptions(t *testing.T) {
	data := []byte(`{"id":1,"mixed":[1,"a"],"profile":{"city":"Shanghai"}}`)
	c := &jsontogo.Converter{UseInterface: true, AddComment: true}
	if err := c.UnmarshalJSON(data); err != nil {
		t.Fatal(err)
	}
	code, err := c.Struct("User")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(code), "interface{}") {
		t.Fatalf("UseInterface did not produce interface{}:\n%s", code)
	}
	if !strings.Contains(string(code), "//") {
		t.Fatalf("AddComment did not produce comments:\n%s", code)
	}

	if err := json.Unmarshal(data, c); err != nil {
		t.Fatal(err)
	}
}

func TestReadmeDefaultConverter(t *testing.T) {
	old := jsontogo.DefaultConverter.UseInterface
	jsontogo.DefaultConverter.UseInterface = true
	defer func() { jsontogo.DefaultConverter.UseInterface = old }()

	code, err := jsontogo.Unmarshal([]byte(`{"mixed":[1,"a"]}`), "User")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(code), "interface{}") {
		t.Fatalf("DefaultConverter.UseInterface did not take effect:\n%s", code)
	}
}

func TestReadmeAbbreviation(t *testing.T) {
	old, ok := jsontogo.Abbreviation["OSS"]
	jsontogo.Abbreviation["OSS"] = true
	defer func() {
		if ok {
			jsontogo.Abbreviation["OSS"] = old
		} else {
			delete(jsontogo.Abbreviation, "OSS")
		}
	}()

	code, err := jsontogo.Unmarshal([]byte(`{"oss_bucket":"x"}`), "X")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(code), "OSSBucket") {
		t.Fatalf("Abbreviation did not take effect:\n%s", code)
	}
}
