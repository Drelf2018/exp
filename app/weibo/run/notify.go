package run

import (
	"context"
	"embed"
	"errors"
	"net/url"
	"path"
	"strings"
	"text/template"
	"time"

	"github.com/Drelf2018/dingtalk"
	"github.com/Drelf2018/exp/model"
	"github.com/google/uuid"
)

//go:embed notify.tmpl
var tmplFS embed.FS

// imageExts 支持的图片后缀
var imageExts = map[string]bool{
	".jpg":  true,
	".jpeg": true,
	".png":  true,
}

// isImage 判断一个链接是否指向常见位图
func isImage(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return imageExts[strings.ToLower(path.Ext(u.Path))]
}

// images 筛选出资源链接中的图片链接
func images(assets []string) []string {
	out := make([]string, 0, len(assets))
	for _, a := range assets {
		if isImage(a) {
			out = append(out, a)
		}
	}
	return out
}

// tmpl 博文卡片模板
var tmpl = template.Must(template.New("notify.tmpl").Funcs(template.FuncMap{"images": images}).ParseFS(tmplFS, "notify.tmpl"))

// SendLink 发送链接
func SendLink(ctx context.Context, bot *dingtalk.Bot, blog *model.Blog) error {
	return bot.SendLinkWithContext(ctx, blog.Name, blog.Plaintext, blog.URL, blog.Avatar)
}

func shortString(blog *model.Blog) string {
	text := "@" + blog.Name + ":"
	if short, ok := blog.Extra["short"]; ok {
		text += short.(map[string]any)["plaintext"].(string)
	} else if blog.Plaintext != "" {
		text += blog.Plaintext
	} else {
		text += blog.Content
	}
	text = strings.TrimSpace(strings.ReplaceAll(text, "\n", " "))
	if blog.Reply != nil {
		return text + "//" + shortString(blog.Reply)
	}
	return text
}

// SendActionCard 发送卡片通知
func SendActionCard(ctx context.Context, bot *dingtalk.Bot, blog *model.Blog) error {
	var b strings.Builder
	err := tmpl.Execute(&b, blog)
	if err != nil {
		return err
	}
	title := shortString(blog)
	// 重试三次，如果一直系统繁忙则切换发送方式
	msgUUID := dingtalk.UUID(uuid.NewString())
	for i := range 3 {
		if i != 0 {
			time.Sleep((1 << i) * time.Second)
		}
		// 发送成功，直接返回
		err = bot.SendActionCard(title, b.String(), "阅读全文", blog.URL, msgUUID)
		if err == nil {
			return nil
		}
		// 服务器系统繁忙，等待后重试
		if se, ok := errors.AsType[*dingtalk.SendError](err); ok && se.ErrCode == -1 {
			continue
		}
		// 其他错误，不再重试
		break
	}
	return err
}
