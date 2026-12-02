package csv_test

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	if len(users) != 1 || users[0].Name != "张三" || users[0].Age != 18 {
		t.Fatalf("unexpected users: %+v", users)
	}
	users[0].Note = "hello"

	s, err := csv.MarshalText(users)
	if err != nil {
		t.Fatal(err)
	}
	const want = "姓名,年龄,备注\n张三,18,hello\n"
	if s != want {
		t.Fatalf("MarshalText = %q, want %q", s, want)
	}
	t.Log(s)
}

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

func (OrderedBill) CSVHeader() []string {
	return []string{"时间", "类型", "金额", "账单图片"}
}

var bills = []byte("时间,分类,类型,金额,账户1,账户2,备注,账单标记,手续费,优惠券,标签,账单图片\n" +
	"2022/7/12 21:20,三餐,支出,28.58,微信,,去肯德基吃汉堡,,,,种草,http://billimg.qianjiapp.com/a.jpg\n" +
	"2022/7/8 22:15,工资,收入,1000,,,7月份工资,,,,#老婆#旅行,\n")

func TestReadmeBill(t *testing.T) {
	records, err := csv.Unmarshal[Bill](bills)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("len(records) = %d, want 2", len(records))
	}
	if records[0].A4 != 28.58 || records[0].A2 != "三餐" {
		t.Fatalf("unexpected first record: %+v", records[0])
	}
	if records[0].A1 == nil || time.Time(*records[0].A1).Format("2006-01-02 15:04") != "2022-07-12 21:20" {
		t.Fatalf("unexpected time: %+v", records[0].A1)
	}
	if records[1].A11 == nil || len(*records[1].A11) != 2 {
		t.Fatalf("unexpected tags: %+v", records[1].A11)
	}

	out, err := csv.MarshalText(records)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "2022-07-12 21:20,28.58,三餐,支出,微信,,去肯德基吃汉堡,,,,种草,http://billimg.qianjiapp.com/a.jpg") {
		t.Fatalf("unexpected marshaled output:\n%s", out)
	}
	t.Log(out)

	ordered := make([]OrderedBill, len(records))
	for i, r := range records {
		ordered[i] = OrderedBill(r)
	}
	out, err = csv.MarshalText(ordered, csv.WriterComma('/'))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "时间/类型/金额/账单图片") {
		t.Fatalf("unexpected ordered header:\n%s", out)
	}
	if !strings.Contains(out, `2022-07-12 21:20/支出/28.58/"http://billimg.qianjiapp.com/a.jpg"`) {
		t.Fatalf("unexpected ordered output:\n%s", out)
	}
	t.Log(out)
}

type UserByAge User

func (UserByAge) CSVHeader() []string {
	return []string{"年龄", "姓名"}
}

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

func TestReadmeMarshalFileBOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "users.csv")
	if err := csv.MarshalFile(path, []User{{Name: "张三", Age: 18, Note: "hello"}}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(b, []byte("\uFEFF")) {
		t.Fatalf("file does not start with BOM: %q", b)
	}
	users, err := csv.UnmarshalFile[User](path)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].Name != "张三" || users[0].Age != 18 {
		t.Fatalf("unexpected users: %+v", users)
	}
}

func TestReadmeUnmarshalFileHandlers(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.csv")
	if err := os.WriteFile(in, []byte(`# 注释
姓名;备注;年龄
张三;你好;18
`), 0o644); err != nil {
		t.Fatal(err)
	}
	users, err := csv.UnmarshalFile[User](in, csv.Comma(';'), csv.Comment('#'), csv.TrimLeadingSpace)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].Name != "张三" || users[0].Age != 18 {
		t.Fatalf("unexpected users: %+v", users)
	}

	out := filepath.Join(dir, "out.csv")
	if err := csv.MarshalFile(out, users, csv.WriterComma(';'), csv.UseCRLF); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte("姓名;年龄;备注\r\n")) {
		t.Fatalf("unexpected file: %q", b)
	}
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

	out, err := csv.MarshalText(events)
	if err != nil {
		t.Fatal(err)
	}
	const want = `日期,名称
2022-07-12,发布
`
	if out != want {
		t.Fatalf("MarshalText = %q, want %q", out, want)
	}
}
