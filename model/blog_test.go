package model_test

import (
	"encoding/json"
	"testing"

	"github.com/Drelf2018/exp/model"
)

// TestBlogJSON 确认 Post 内嵌 Author 之后 JSON 结构没变：博主字段仍然平铺在顶层，
// 不会冒出嵌套的 Author 键，回读也一致。
func TestBlogJSON(t *testing.T) {
	b := model.Blog{Post: model.Post{
		Author: model.Author{UID: "u1", Name: "n1", Follower: "10"},
		MID:    "m1",
		URL:    "https://weibo.com/u1/m1",
	}}
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["Author"]; ok {
		t.Fatalf("Author 被当成嵌套对象输出: %s", data)
	}
	for _, key := range []string{"uid", "name", "follower", "mid", "url"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("缺少顶层键 %q: %s", key, data)
		}
	}

	var back model.Blog
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.UID != "u1" || back.Name != "n1" || back.Follower != "10" || back.MID != "m1" {
		t.Fatalf("回读不一致: %+v", back)
	}
}
