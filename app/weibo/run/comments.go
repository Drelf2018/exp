package run

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/Drelf2018/exp/app/weibo/config"
	"github.com/Drelf2018/exp/dbcookiejar"
	"github.com/Drelf2018/exp/model"
	"github.com/Drelf2018/req"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// commentTargetLimit 是评论刷新轮转池的大小：只跟踪 mymlog 里博主自己发的前五条可评论微博。
const commentTargetLimit = 5

// CommentFetcher 负责评论刷新：轮转状态 + 翻页、入库、推送所需的依赖（options / logger / db / jar）。
//
// 轮次从 0 起：偶数轮刷「最新」（前五条里 mid 最大的一条），奇数轮从其余四条里
// 挑上次刷新最早的一条。每轮只刷一条博文的全量评论。
type CommentFetcher struct {
	options *config.Options
	logger  *logrus.Logger
	db      *gorm.DB
	jar     *dbcookiejar.Jar

	mu      sync.Mutex // 串行刷新一轮评论（TryLock：上一轮还没结束就跳过）
	stateMu sync.Mutex // 保护 last / round（Run 更新与评论轮会并发）

	last    map[string]time.Time // 微博 mid → 上次刷新完成时间
	round   int                  // 当前轮次
	pending []string             // 待确认的新 top5（连续两次 mymlog 一致才应用）

	lastBlogMu sync.RWMutex // 保护 lastBlog
	lastBlog   *model.Blog  // 最近一轮 mymlog 的第一条非置顶博文（已 ToBlog）
}

// commentTargetMids 按 mymlog 列表顺序取前五条可评论微博的 mid。
// 点赞条目的原帖是别人的微博，它的评论区不属于本博主，TypeLike 跳过，只收 TypeBlog / TypeRepost。
func commentTargetMids(list []Mblog) []string {
	mids := make([]string, 0, commentTargetLimit)
	for i := range list {
		mblog := &list[i]
		if t := mblog.Type(); t != model.TypeBlog && t != model.TypeRepost {
			continue
		}
		if mblog.Mid == "" {
			continue
		}
		mids = append(mids, mblog.Mid)
		if len(mids) == commentTargetLimit {
			break
		}
	}
	return mids
}

// midLess 按十进制数值比较两个微博 mid（都是不带符号的整数）。
func midLess(a, b string) bool {
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}

// latestMid 返回评论刷新池里 mid 数值最大的一条（最新微博）。
func latestMid(last map[string]time.Time) string {
	latest := ""
	for mid := range last {
		if latest == "" || midLess(latest, mid) {
			latest = mid
		}
	}
	return latest
}

// commentRoot 从数据库取回要刷评论的博文。
func commentRoot(db *gorm.DB, mid string) (*model.Blog, error) {
	var blog model.Blog
	err := db.Where("mid = ? AND type <> ?", mid, model.TypeComment).Order("id DESC").Limit(1).Find(&blog).Error
	if err != nil {
		return nil, fmt.Errorf("查询博文失败: %w", err)
	}
	if blog.ID == 0 {
		return nil, nil
	}
	return &blog, nil
}

// initCommentTargets 用启动校验 mymlog 拿到的列表初始化前五条跟踪表。
func (f *CommentFetcher) initCommentTargets(list []Mblog) {
	mids := commentTargetMids(list)
	f.stateMu.Lock()
	f.last = make(map[string]time.Time, commentTargetLimit)
	f.pending = nil
	f.round = 0
	now := time.Now()
	for _, mid := range mids {
		f.last[mid] = now
	}
	f.stateMu.Unlock()
	f.logger.WithField("mids", mids).Debug("评论池初始化")
}

// sameMidSet 比较一组 mid 与一个 mid 集合是否一致（不计顺序）。
func sameMidSet(mids []string, set map[string]time.Time) bool {
	if len(mids) != len(set) {
		return false
	}
	for _, mid := range mids {
		if _, ok := set[mid]; !ok {
			return false
		}
	}
	return true
}

// sameMids 比较两组 mid 的集合是否一致（不计顺序）。
func sameMids(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := make(map[string]bool, len(a))
	for _, mid := range a {
		set[mid] = true
	}
	for _, mid := range b {
		if !set[mid] {
			return false
		}
	}
	return true
}

// updateCommentTargets 在 mymlog 成功返回非空列表后，把前五条可评论微博的 mid 同步进跟踪表：
// 新的 mid 加入（零值 = 未刷新，奇数轮优先轮到），不在前五的删掉，其余的保留原刷新时间。
// 空列表直接返回，避免网络波动把跟踪表清空。
//
// 防抖：mymlog 列表的顺序/成员偶尔会短暂变化，新的前五先记入 pending，连续两次
// mymlog 返回同一组（不计顺序）才真正应用。期间池子保持原样。
func (f *CommentFetcher) updateCommentTargets(list []Mblog) {
	mids := commentTargetMids(list)
	if len(mids) == 0 {
		return
	}
	f.stateMu.Lock()
	if f.last == nil {
		f.last = make(map[string]time.Time, commentTargetLimit)
	}
	// 和当前池一致：清掉未确认候选。
	if sameMidSet(mids, f.last) {
		f.pending = nil
		f.stateMu.Unlock()
		return
	}
	// 第一次看到这组新 top5：只记候选，先不改池子。
	if !sameMids(mids, f.pending) {
		f.pending = append(f.pending[:0], mids...)
		f.stateMu.Unlock()
		f.logger.WithField("mids", mids).Debug("评论池变化待确认")
		return
	}
	// 连续两次一致 → 应用。
	keep := make(map[string]bool, len(mids))
	var added, removed []string
	for _, mid := range mids {
		keep[mid] = true
		if _, ok := f.last[mid]; !ok {
			f.last[mid] = time.Time{}
			added = append(added, mid)
		}
	}
	for mid := range f.last {
		if !keep[mid] {
			delete(f.last, mid)
			removed = append(removed, mid)
		}
	}
	f.pending = nil
	f.stateMu.Unlock()
	if len(added) > 0 || len(removed) > 0 {
		sort.Slice(removed, func(i, j int) bool { return midLess(removed[i], removed[j]) })
		f.logger.WithFields(logrus.Fields{"added": added, "removed": removed}).Debug("评论池更新")
	}
}

// RefreshComments 执行一轮评论刷新：偶数轮刷最新微博，奇数轮刷除最新外最久未刷的一条。
// 调度由 main.go 的 mymlog 轮询循环负责（每两轮 go 一次）。若上一轮还没结束，这一轮直接跳过。
func (f *CommentFetcher) RefreshComments(ctx context.Context) {
	if !f.mu.TryLock() {
		f.logger.Debug("上一轮评论刷新还没结束，跳过")
		return
	}
	defer f.mu.Unlock()

	mid := f.nextCommentTarget()
	if mid == "" {
		return
	}
	added, err := f.refreshCommentTarget(ctx, mid)
	if err != nil && ctx.Err() == nil {
		f.logger.WithError(err).WithField("mid", mid).Error("刷新评论失败")
	}
	// 无论成败都更新：失败的帖子也轮转，不让它卡住奇数轮。
	// 若刷新期间前五变了、这条已被移出，就不把它加回来。
	f.stateMu.Lock()
	if _, ok := f.last[mid]; ok {
		f.last[mid] = time.Now()
	}
	f.stateMu.Unlock()
	if added > 0 {
		f.logger.WithField("mid", mid).WithField("count", added).Info("刷新评论成功")
	} else {
		f.logger.WithField("mid", mid).Debug("评论没有新增")
	}
}

// nextCommentTarget 按当前轮次选出要刷新的微博 mid，并把轮次加一。
func (f *CommentFetcher) nextCommentTarget() string {
	f.stateMu.Lock()
	defer f.stateMu.Unlock()
	round := f.round
	f.round++
	if len(f.last) == 0 {
		return ""
	}
	latest := latestMid(f.last)
	if round%2 == 0 {
		return latest
	}
	// 奇数轮只从除最新外的四条里挑 lastRefresh 最早的。平手按 mid 数值升序
	best := ""
	var bestTime time.Time
	for mid, at := range f.last {
		if mid == latest {
			continue
		}
		if best == "" || at.Before(bestTime) || (at.Equal(bestTime) && midLess(mid, best)) {
			best, bestTime = mid, at
		}
	}
	return best
}

// refreshCommentTarget 取回目标博文并刷新它的评论。
func (f *CommentFetcher) refreshCommentTarget(ctx context.Context, mid string) (int, error) {
	root, err := commentRoot(f.db, mid)
	if err != nil {
		return 0, err
	}
	if root == nil {
		return 0, fmt.Errorf("目标博文还没有入库")
	}
	return f.refreshBlogComments(ctx, root)
}

// refreshBlogComments 全量扫描一篇博文的评论并入库：
//   - 一级评论按时间倒序翻到底（不能早停，否则看不到老楼的新回复）。
//   - 对每条「有回复迹象」的一级评论，按时间倒序扫子评论，碰到已入库的就停。
//
// root 必须已入库。返回本轮新增的评论数。
func (f *CommentFetcher) refreshBlogComments(ctx context.Context, root *model.Blog) (int, error) {
	cache, err := f.loadCommentCache(root)
	if err != nil {
		return 0, err
	}
	added := 0
	var firstErr error
	maxID := int64(0)
	for range req.WithDelay(req.RandomDelayer{500 * time.Millisecond, 1500 * time.Millisecond}) {
		resp, err := GetComments(ctx, f.jar, root.UID, root.MID, LevelBlog, maxID)
		if err != nil {
			return added, fmt.Errorf("获取评论失败: %w", err)
		}
		for _, comment := range resp.Data {
			key := comment.Key()
			if key == "" {
				continue
			}
			top := cache[key]
			if top == nil {
				top = comment.ToBlog(root, root)
				if err := f.db.Create(top).Error; err != nil {
					f.logger.WithError(err).WithField("mid", key).Error("保存评论失败")
					continue
				}
				cache[key] = top
				added++
				f.pushBloggerComment(ctx, top)
			}
			if comment.TotalNumber <= 0 && len(comment.Comments) == 0 {
				continue
			}
			n, err := f.refreshSubComments(ctx, root, comment, top, cache)
			added += n
			if err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if resp.MaxID == 0 || resp.MaxID == maxID || len(resp.Data) == 0 {
			break
		}
		maxID = resp.MaxID
	}
	return added, firstErr
}

// refreshSubComments 扫描一条一级评论下的子评论：按时间倒序翻页，碰到已入库的评论就停。
func (f *CommentFetcher) refreshSubComments(ctx context.Context, root *model.Blog, top *Comment, topBlog *model.Blog, cache map[string]*model.Blog) (int, error) {
	var fresh []*Comment
	maxID := int64(0)
	for {
		resp, err := GetComments(ctx, f.jar, root.UID, top.Key(), LevelComment, maxID)
		if err != nil {
			return 0, fmt.Errorf("获取子评论失败: %w", err)
		}
		stop := false
		for _, sub := range resp.Data {
			key := sub.Key()
			if key == "" {
				continue
			}
			if _, ok := cache[key]; ok {
				stop = true
				break
			}
			fresh = append(fresh, sub)
		}
		if stop || resp.MaxID == 0 || resp.MaxID == maxID || len(resp.Data) == 0 {
			break
		}
		maxID = resp.MaxID
	}
	if len(fresh) == 0 {
		return 0, nil
	}
	// 按发布时间升序入库，保证被回复的那条在前
	sort.SliceStable(fresh, func(i, j int) bool {
		ti, _ := time.Parse(time.RubyDate, fresh[i].CreatedAt)
		tj, _ := time.Parse(time.RubyDate, fresh[j].CreatedAt)
		if ti.Equal(tj) {
			return midLess(fresh[i].Key(), fresh[j].Key())
		}
		return ti.Before(tj)
	})
	saved := 0
	for _, sub := range fresh {
		key := sub.Key()
		if _, dup := cache[key]; dup {
			continue
		}
		reply := topBlog
		if rc := sub.ReplyComment; rc != nil {
			if target, ok := cache[rc.key()]; ok {
				reply = target
			}
		}
		b := sub.ToBlog(root, reply)
		if err := f.db.Create(b).Error; err != nil {
			f.logger.WithError(err).WithField("mid", key).Error("保存评论失败")
			continue
		}
		cache[key] = b
		saved++
		f.pushBloggerComment(ctx, b)
	}
	return saved, nil
}

// LastBlog 返回最近一轮成功 mymlog 的第一条非置顶博文。还没拉到则返回 nil。
func (f *CommentFetcher) LastBlog() *model.Blog {
	f.lastBlogMu.RLock()
	defer f.lastBlogMu.RUnlock()
	return f.lastBlog
}

// setLastBlog 更新 LastBlog。
func (f *CommentFetcher) setLastBlog(blog *model.Blog) {
	f.lastBlogMu.Lock()
	f.lastBlog = blog
	f.lastBlogMu.Unlock()
}

// updateLastBlog 用本轮 mymlog 列表更新 LastBlog。第一条非置顶博文和上次是同一 mid、同一
// 编辑版本时直接复用，避免每轮重新调 ToBlog（长文会再次请求全文）。
func (f *CommentFetcher) updateLastBlog(ctx context.Context, list []Mblog) {
	for i := range list {
		mblog := &list[i]
		if mblog.IsTop == 1 {
			continue
		}
		cur := f.LastBlog()
		if cur != nil && cur.MID == mblog.Mid && cur.Version == strconv.Itoa(mblog.EditCount) {
			return
		}
		f.setLastBlog(mblog.ToBlog(ctx, f.jar, strconv.Itoa(f.options.Weibo)))
		return
	}
}

// PushDingTalk 将微博推送至钉钉，优先发送卡片消息，如果失败则退避为发送链接
func (f *CommentFetcher) PushDingTalk(ctx context.Context, blog *model.Blog) {
	if f.options.DingTalk == nil {
		return
	}
	err := SendActionCard(ctx, f.options.DingTalk, blog)
	if err != nil {
		f.logger.WithError(err).Error("发送卡片失败")
		err = SendLink(ctx, f.options.DingTalk, blog)
		if err != nil {
			f.logger.WithError(err).Error("发送链接失败")
		}
	}
}

// PushWorkflow 将微博推送至工作流，会记录每个请求的响应
func (f *CommentFetcher) PushWorkflow(ctx context.Context, blog *model.Blog) {
	w, err := Push(ctx, f.options.Workflow, blog)
	if err != nil {
		f.logger.WithError(err).Error("推送微博失败")
		return
	}
	logged := false
	for id, job := range w.Jobs {
		for _, step := range job.Steps {
			if text, err := step.Text(); err == nil && text != "" {
				f.logger.WithFields(logrus.Fields{"id": id, "name": job.Name, "response": text}).Info("推送微博成功")
				logged = true
			}
		}
	}
	if !logged {
		f.logger.Info("推送微博成功")
	}
}

// pushBloggerComment 在博主本人发的评论 / 回复入库成功后，补齐关联链并直接推送。
// 只推作者是博主的评论（comment.UID 等于配置的博主 UID）。别人回复博主的评论不推。
func (f *CommentFetcher) pushBloggerComment(ctx context.Context, comment *model.Blog) {
	if !f.isBloggerComment(comment) {
		return
	}
	chain, err := comment.Chain(f.db)
	if err != nil {
		f.logger.WithError(err).WithField("mid", comment.MID).Error("获取评论关联链失败")
		return
	}
	go f.PushDingTalk(ctx, chain)
	go f.PushWorkflow(ctx, chain)
}

// isBloggerComment 判断评论 / 回复的作者是不是配置的博主本人。
func (f *CommentFetcher) isBloggerComment(comment *model.Blog) bool {
	return f.options != nil && comment.UID != "" && comment.UID == strconv.Itoa(f.options.Weibo)
}

// loadCommentCache 读出这篇博文下已入库的评论（按 mid 索引）。
func (f *CommentFetcher) loadCommentCache(root *model.Blog) (map[string]*model.Blog, error) {
	var comments []*model.Blog
	if err := f.db.Where("blog_id = ? AND type = ?", root.ID, model.TypeComment).Find(&comments).Error; err != nil {
		return nil, fmt.Errorf("查询评论失败: %w", err)
	}
	cache := make(map[string]*model.Blog, len(comments)+16)
	for _, cm := range comments {
		cache[cm.MID] = cm
	}
	return cache, nil
}
