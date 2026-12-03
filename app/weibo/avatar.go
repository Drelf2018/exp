//go:build windows

package main

// 托盘头像：第一次成功拉取到博文之后，用博主头像替换内置图标。
//
// 托盘在轮询里调用 Runner.Run，后者把这一轮拉取到的列表直接返回；托盘从列表里取
// mblog.User.AvatarHd，然后下载、缩到托盘够用的大小、切 50% 圆角，再交给
// systray.ToICON 转成平台图标。
//
// 这里有意不缓存：头像出现与否，就是“这一轮是不是第一次成功拉取到了博文”的指示灯。重启
// 之后图标先是内置的那枚，轮询第一次拿到列表才换成头像。

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/Drelf2018/exp/app/weibo/run"
	"github.com/Drelf2018/systray"
	xdraw "golang.org/x/image/draw"
)

const (
	// avatarSize 是头像的边长。托盘画的是 SM_CXSMICON（16~24，随显示器缩放），256 足够
	// 覆盖，也免得把一个 1080 的 .ico 交给 shell 去缩。
	avatarSize = 256
	// avatarRound 是四个角的半径，占边长的比例：50%，正方形正好切成一个圆。
	avatarRound = 0.5
)

// avatarMu 保证同一时间只有一次头像下载；失败后会放开，让下一次轮询再试。
var (
	avatarMu   sync.Mutex
	avatarDone bool
	lastBlog   run.Mblog
)

// adoptAvatar 下载 url、切成圆角、设成托盘图标。
func adoptAvatar(url string) {
	avatarMu.Lock()
	if avatarDone {
		avatarMu.Unlock()
		return
	}
	// 先占住，免得每轮都下载一次；失败再放开。
	avatarDone = true
	avatarMu.Unlock()

	// 下载要几秒，不能占着轮询的 goroutine。
	go func() {
		icon, err := avatarIcon(url)
		if err != nil {
			slog.Error("avatar", "url", url, "error", err)
			avatarMu.Lock()
			avatarDone = false
			avatarMu.Unlock()
			return
		}
		systray.SetIcon(icon)
		slog.Info("avatar: 已设为托盘图标", "url", url)
	}()
}

// avatarIcon 取回头像，编成平台图标格式。
func avatarIcon(url string) ([]byte, error) {
	src, err := downloadAvatar(url)
	if err != nil {
		return nil, err
	}
	rounded := roundCorners(square(src), avatarRound)
	var buf bytes.Buffer
	if err := png.Encode(&buf, rounded); err != nil {
		return nil, fmt.Errorf("编码头像失败: %w", err)
	}
	// 与内置图标走同一条路：Windows 的 SetIcon 只认 .ico。
	return systray.ToICON(buf.Bytes())
}

// downloadAvatar 取回头像图片。
func downloadAvatar(url string) (image.Image, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	// 头像是 sinaimg 上的，带一个像样的 UA 与 Referer 免得被当成盗链。
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
	req.Header.Set("Referer", "https://weibo.com/")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载头像失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载头像失败: %s", resp.Status)
	}
	img, _, err := image.Decode(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("解码头像失败: %w", err)
	}
	return img, nil
}

// square 把头像缩成 avatarSize 的正方形。头像是正方形，所以这里只缩不裁。
func square(src image.Image) image.Image {
	dst := image.NewRGBA(image.Rect(0, 0, avatarSize, avatarSize))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return dst
}

// roundCorners 把正方形图切成四角半径 r（占边长的比例）的圆角，用 4x4 子采样抗锯齿。
func roundCorners(src image.Image, r float64) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	radius := r * float64(min(w, h))

	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	const sub = 4
	for y := range h {
		for x := range w {
			var hits int
			for sy := range sub {
				for sx := range sub {
					px := float64(x) + (float64(sx)+0.5)/sub
					py := float64(y) + (float64(sy)+0.5)/sub
					if inRounded(px, py, float64(w), float64(h), radius) {
						hits++
					}
				}
			}
			mask.SetAlpha(x, y, color.Alpha{A: uint8(hits * 255 / (sub * sub))})
		}
	}

	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.DrawMask(dst, dst.Bounds(), src, b.Min, mask, image.Point{}, xdraw.Over)
	return dst
}

// inRounded 报告点是否落在边长 w×h、圆角半径 r 的圆角矩形里：把点夹进内矩形，再看它离夹
// 后的那个点是否在半径之内。
func inRounded(x, y, w, h, r float64) bool {
	cx := min(max(x, r), w-r)
	cy := min(max(y, r), h-r)
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= r*r
}
