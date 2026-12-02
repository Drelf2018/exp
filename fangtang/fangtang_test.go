package fangtang_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Drelf2018/exp/fangtang"
	"github.com/Drelf2018/req"
)

func TestReadmeQuickStart(t *testing.T) {
	sendkey := os.Getenv("FANGTANG_SENDKEY")
	if sendkey == "" {
		t.Skip("set FANGTANG_SENDKEY to run the send example")
	}
	ft := fangtang.FangTang(sendkey)

	ctx, err := ft.Send("部署完成", "**api** 服务已重启", fangtang.WeChat, fangtang.WeChatWorkBot)
	if err != nil {
		t.Fatal(err)
	}

	<-ctx.Done()
	if err := ctx.Err(); err != nil {
		t.Fatal(err)
	}

	push := ctx.Value(fangtang.Key{}).(fangtang.PushResponse)
	t.Log(push.Data.Title)
}

func TestReadmeStatus(t *testing.T) {
	var r fangtang.PushResponse

	r.Data.WXStatus = json.RawMessage(`{"errcode":0,"errmsg":"ok"}`)
	if _, err := r.Status(); err == nil {
		t.Fatal("Status() accepted a non-string wxstatus")
	}

	r.Data.WXStatus = json.RawMessage(`"{\"errcode\":0,\"errmsg\":\"ok\"}"`)
	status, err := r.Status()
	if err != nil {
		t.Fatal(err)
	}
	if status.ErrCode != 0 || status.ErrMsg != "ok" {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestReadmeRawURL(t *testing.T) {
	if got := (fangtang.Push{}).RawURL(); got != "https://sctapi.ftqq.com/push" {
		t.Fatalf("Push.RawURL() = %q", got)
	}
	if got := (fangtang.Send{SendKey: "sctp123tabc"}).RawURL(); !strings.HasPrefix(got, "https://sctp123tabc.push.ft07.com/") {
		t.Fatalf("Send(sctp).RawURL() = %q", got)
	}
}
func sendKey(t *testing.T) string {
	t.Helper()
	key := os.Getenv("FANGTANG_SENDKEY")
	if key == "" {
		t.Skip("set FANGTANG_SENDKEY to run the send example")
	}
	return key
}

func TestReadmeSendWithContext(t *testing.T) {
	key := sendKey(t)
	ctx, err := fangtang.FangTang(key).SendWithContext(
		context.Background(),
		"构建结果",
		"分支 main 构建**成功**\n\n- 用时 42s\n- 产物已上传",
		fangtang.WeChat,
	)
	if err != nil {
		t.Fatal(err)
	}
	<-ctx.Done()
	if err := ctx.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestReadmeChannel(t *testing.T) {
	key := sendKey(t)
	ctx, err := fangtang.FangTang(key).Send("标题", "内容", fangtang.WeChat, fangtang.WeChatWork)
	if err != nil {
		t.Fatal(err)
	}
	<-ctx.Done()
	if err := ctx.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestReadmeRawAPI(t *testing.T) {
	key := sendKey(t)
	api := &fangtang.Send{
		SendKey: key,
		Title:   "磁盘告警",
		Desp:    "/data 使用率 **92%**",
		Tags:    "服务器|告警",
		Short:   "磁盘告警",
		Noip:    1,
		Channel: fangtang.WeChat,
	}
	resp, err := req.Result[fangtang.SendResponse](api)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Data.PushID == "" {
		t.Fatal("empty PushID")
	}
}

func TestReadmeParentContext(t *testing.T) {
	key := sendKey(t)
	base, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ctx, err := fangtang.FangTang(key).SendWithContext(base, "标题", "内容", fangtang.WeChat)
	if err != nil {
		t.Fatal(err)
	}
	<-ctx.Done()
	if err := ctx.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestReadmePushStatus(t *testing.T) {
	key := sendKey(t)
	sendResp, err := fangtang.PostSend(context.Background(), key, "标题", "内容")
	if err != nil {
		t.Fatal(err)
	}
	if sendResp.Data.PushID == "" {
		t.Fatal("empty PushID")
	}
	resp, err := req.Result[fangtang.PushResponse](fangtang.Push{
		PushID:  sendResp.Data.PushID,
		ReadKey: sendResp.Data.ReadKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	status, err := resp.Status()
	if err != nil {
		t.Fatal(err)
	}
	if status.ErrCode != 0 {
		t.Fatalf("unexpected status: %+v", status)
	}
}
