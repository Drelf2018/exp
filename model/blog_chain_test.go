package model_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/Drelf2018/exp/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newBlogChainTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "blogs.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Blog{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func newBlogForChainTest(uid, name, mid string, typ model.Type) *model.Blog {
	return &model.Blog{Post: model.Post{
		Author:  model.Author{UID: uid, Name: name},
		Site:    "weibo",
		Type:    typ,
		MID:     mid,
		Version: "0",
	}}
}

// TestBlogAfterCreateAndChain 确认嵌套保存后 Reply 被清空，并能从 ReplyID 重建整条链。
func TestBlogAfterCreateAndChain(t *testing.T) {
	db := newBlogChainTestDB(t)

	root := newBlogForChainTest("u1", "alice", "m-root", model.TypeBlog)
	repost := newBlogForChainTest("u1", "alice", "m-repost", model.TypeRepost)
	repost.Reply = root
	if err := db.Create(repost).Error; err != nil {
		t.Fatal(err)
	}
	if root.ID == 0 {
		t.Fatal("嵌套的 root 没有入库")
	}
	if repost.Reply != nil {
		t.Fatalf("AfterCreate 后 Reply = %p, want nil", repost.Reply)
	}
	if repost.ReplyID == nil || *repost.ReplyID != root.ID {
		t.Fatalf("ReplyID = %v, want %d", repost.ReplyID, root.ID)
	}

	comment := newBlogForChainTest("u2", "bob", "m-comment", model.TypeComment)
	comment.Reply = repost
	if err := db.Create(comment).Error; err != nil {
		t.Fatal(err)
	}
	if comment.Reply != nil {
		t.Fatalf("AfterCreate 后 Reply = %p, want nil", comment.Reply)
	}
	if comment.ReplyID == nil || *comment.ReplyID != repost.ID {
		t.Fatalf("ReplyID = %v, want %d", comment.ReplyID, repost.ID)
	}

	chain, err := comment.Chain(db)
	if err != nil {
		t.Fatal(err)
	}
	if chain == nil || chain.ID != comment.ID {
		t.Fatalf("Chain 链头 = %+v, want ID %d", chain, comment.ID)
	}
	if chain.Reply == nil || chain.Reply.ID != repost.ID {
		t.Fatalf("Chain 第一级 = %+v, want ID %d", chain.Reply, repost.ID)
	}
	if chain.Reply.Reply == nil || chain.Reply.Reply.ID != root.ID {
		t.Fatalf("Chain 第二级 = %+v, want ID %d", chain.Reply.Reply, root.ID)
	}
	if chain.Reply.Reply.Reply != nil {
		t.Fatalf("Chain 在 root 之后不应再有节点: %+v", chain.Reply.Reply.Reply)
	}
	if comment.Reply != nil {
		t.Fatal("Chain 修改了调用方持有的 Reply")
	}
}

// TestBlogChainStopsOnCycleAndMissing 确认环和缺失记录都不会让 Chain 无限循环。
func TestBlogChainStopsOnCycleAndMissing(t *testing.T) {
	db := newBlogChainTestDB(t)
	a := newBlogForChainTest("u1", "alice", "m-a", model.TypeBlog)
	b := newBlogForChainTest("u2", "bob", "m-b", model.TypeBlog)
	c := newBlogForChainTest("u3", "carol", "m-c", model.TypeBlog)
	for _, blog := range []*model.Blog{a, b, c} {
		if err := db.Create(blog).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, link := range []struct {
		blog *model.Blog
		id   uint64
	}{{a, b.ID}, {b, c.ID}, {c, a.ID}} {
		if err := db.Model(link.blog).UpdateColumn("reply_id", link.id).Error; err != nil {
			t.Fatal(err)
		}
	}

	var root model.Blog
	if err := db.First(&root, a.ID).Error; err != nil {
		t.Fatal(err)
	}
	chain, err := root.Chain(db)
	if err != nil {
		t.Fatal(err)
	}
	if chain == nil || chain.ID != a.ID {
		t.Fatalf("Chain 链头 = %+v, want ID %d", chain, a.ID)
	}
	second := chain.Reply
	if second == nil || second.ID != b.ID {
		t.Fatalf("Chain 第一级 = %+v, want ID %d", second, b.ID)
	}
	third := second.Reply
	if third == nil || third.ID != c.ID {
		t.Fatalf("Chain 第二级 = %+v, want ID %d", third, c.ID)
	}
	if third.ReplyID == nil || *third.ReplyID != a.ID {
		t.Fatalf("环节点没有指回 a: ReplyID = %v", third.ReplyID)
	}
	if third.Reply != nil {
		t.Fatalf("环没有被截断，第三级后又挂了 ID %d", third.Reply.ID)
	}

	missing := uint64(1) << 50
	orphan := &model.Blog{ID: uint64(1) << 60, ReplyID: &missing}
	chain, err = orphan.Chain(db)
	if err != nil {
		t.Fatal(err)
	}
	if chain == nil || chain.ID != orphan.ID || chain.Reply != nil {
		t.Fatalf("记录缺失时应只返回当前节点: %+v", chain)
	}
}

// TestBlogChainReturnsPrefixOnQueryError 确认中途查库出错时仍返回已找到的前缀和错误。
func TestBlogChainReturnsPrefixOnQueryError(t *testing.T) {
	db := newBlogChainTestDB(t)
	grandchild := newBlogForChainTest("u3", "carol", "m-grandchild", model.TypeBlog)
	child := newBlogForChainTest("u2", "bob", "m-child", model.TypeRepost)
	child.Reply = grandchild
	if err := db.Create(child).Error; err != nil {
		t.Fatal(err)
	}
	root := newBlogForChainTest("u1", "alice", "m-prefix-root", model.TypeRepost)
	root.Reply = child
	if err := db.Create(root).Error; err != nil {
		t.Fatal(err)
	}

	stopErr := errors.New("chain query stopped")
	const callbackName = "model_test:fail_second_chain_query"
	queries := 0
	err := db.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		queries++
		if queries == 2 {
			tx.AddError(stopErr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	chain, err := root.Chain(db)
	if !errors.Is(err, stopErr) {
		t.Fatalf("Chain 错误 = %v, want %v", err, stopErr)
	}
	if queries != 2 {
		t.Fatalf("查询次数 = %d, want 2", queries)
	}
	if chain == nil || chain.ID != root.ID {
		t.Fatalf("Chain 链头 = %+v, want ID %d", chain, root.ID)
	}
	if chain.Reply == nil || chain.Reply.ID != child.ID {
		t.Fatalf("Chain 没有保留已找到的第一级: %+v", chain.Reply)
	}
	if chain.Reply.Reply != nil {
		t.Fatalf("出错的那一级不应挂上: %+v", chain.Reply.Reply)
	}
}
