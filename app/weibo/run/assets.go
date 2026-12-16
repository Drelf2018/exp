package run

import (
	"context"

	"github.com/Drelf2018/exp/model"
)

// collectAssets 把博文及其回复里的资源链接复制成一份快照。
//
// 转存是异步的，而 db.Create 的 BeforeCreate 会修改 blog.Reply；先复制出链接，
// 让 goroutine 只读这份快照，避免和落库过程并发读写同一个 Blog。
func collectAssets(blog *model.Blog) []string {
	assets := append([]string(nil), blog.Assets...)
	if blog.Reply != nil {
		assets = append(assets, collectAssets(blog.Reply)...)
	}
	return assets
}

// transferAssets 把资源链接转存到七牛，不改变博客里的原链接。
// 单个资源失败只记日志，不影响这条博文继续入库和通知。
func (r *Runner) transferAssets(ctx context.Context, assets []string) {
	if r.options.Qiniu == nil {
		return
	}
	for _, asset := range assets {
		if asset == "" {
			continue
		}
		if _, err := r.options.Qiniu.FetchURL(ctx, asset, ""); err != nil {
			r.logger.WithError(err).Error("转存资源失败", "url", asset)
			continue
		}
		r.logger.Debug("资源已转存", "url", asset)
	}
}
