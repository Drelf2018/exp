package model

import (
	"strings"
	"time"

	"gorm.io/gorm"
)

// Type 是博文类型，可以是博客、点赞、转发、评论或者自定义。
type Type string

const (
	TypeBlog    Type = "blog"    // 博客
	TypeLike    Type = "like"    // 点赞
	TypeRepost  Type = "repost"  // 转发
	TypeComment Type = "comment" // 评论
)

// Visibility 是博文可见性，可以是公开、群组、仅关注、仅订阅、好友圈、私密或者自定义。
type Visibility string

const (
	VisibilityPublic      Visibility = "public"      // 公开
	VisibilityGroup       Visibility = "group"       // 群组
	VisibilityFollowers   Visibility = "followers"   // 仅关注
	VisibilitySubscribers Visibility = "subscribers" // 仅订阅
	VisibilityFriends     Visibility = "friends"     // 好友圈
	VisibilityPrivate     Visibility = "private"     // 私密
)

// Author 是作者模型，获取博文时的作者信息快照。
type Author struct {
	UID         string `json:"uid" gorm:"index:idx_blogs"` // 作者标识符
	Name        string `json:"name"`                       // 作者昵称
	Avatar      string `json:"avatar"`                     // 头像链接
	Banner      string `json:"banner"`                     // 头图链接
	Follower    string `json:"follower"`                   // 粉丝数量
	Following   string `json:"following"`                  // 关注数量
	Description string `json:"description"`                // 个人简介
}

// Post 是单条博文模型，其中博文标识符、发布网站、类型和编辑版本是必须的。
type Post struct {
	Author
	MID        string         `json:"mid" gorm:"column:mid;index:idx_match"`       // 博文标识符
	URL        string         `json:"url"`                                         // 博文链接
	Site       string         `json:"site" gorm:"index:idx_blogs;index:idx_match"` // 发布网站
	Type       Type           `json:"type" gorm:"index:idx_match"`                 // 博文类型
	Time       time.Time      `json:"time" gorm:"index:idx_blogs,sort:desc"`       // 发布时间
	Title      string         `json:"title"`                                       // 博文标题
	Version    string         `json:"version" gorm:"index:idx_match"`              // 编辑版本
	Content    string         `json:"content"`                                     // 原始内容
	Plaintext  string         `json:"plaintext"`                                   // 纯文本内容
	Visibility Visibility     `json:"visibility"`                                  // 博文可见性
	Assets     []string       `json:"assets" gorm:"serializer:json"`               // 资源链接
	Extra      map[string]any `json:"extra" gorm:"serializer:json"`                // 扩展字段
}

// Blog 博文模型，包含单条博文的信息和它的点赞、转发或评论的博文，以及它的评论。
type Blog struct {
	ID      uint64    `json:"id" gorm:"primaryKey;autoIncrement"` // 数据库内标识符
	Created time.Time `json:"created" gorm:"autoCreateTime"`      // 记录创建时间
	Post
	Reply    *Blog   `json:"reply"`    // 本博文关联的博文，例如被点赞、被转发或被评论的博文
	ReplyID  *uint64 `json:"-"`        // 关联博文的外键
	Comments []*Blog `json:"comments"` // 本文的所有评论，包含多级评论
	BlogID   *uint64 `json:"-"`        // 评论所属的源博文的外键
}

// Match 用标识符、发布网站、类型和编辑版本匹配博文。
func (b *Blog) Match(tx *gorm.DB) *gorm.DB {
	return tx.Where("mid = ? AND site = ? AND type = ? AND version = ?", b.MID, b.Site, b.Type, b.Version)
}

// BeforeCreate 在向数据库创建记录前检查其关联的博文是否已保存。
// 如果已保存则复用 ID 作为外键，否则交给 gorm 嵌套插入。
func (b *Blog) BeforeCreate(tx *gorm.DB) error {
	b.ID = 0
	b.Created = time.Time{}
	if b.Reply != nil {
		// 查询关联博文是否已经保存过
		var replyID uint64
		result := tx.Select("id").Model(&Blog{}).Scopes(b.Reply.Match).Limit(1).Find(&replyID)
		if result.Error != nil {
			return result.Error
		}
		// 直接使用已保存的 ID 作为外键，否则原样入库
		if result.RowsAffected != 0 {
			b.ReplyID = &replyID
			b.Reply = nil
		}
	}
	return nil
}

// AfterCreate 在嵌套关联保存完成后清空当前 Blog 的 Reply，只保留 ReplyID。
// 需要完整链时用 Chain 按 ReplyID 从数据库重建。
func (b *Blog) AfterCreate(*gorm.DB) error {
	b.Reply = nil
	return nil
}

// String 将博文按照关联链转写成形如 @<name>:<text>[//@<name>:<text>...] 的字符串。
func (b Blog) String() string {
	text := "@" + b.Name + ":"
	if b.Plaintext != "" {
		text += b.Plaintext
	} else {
		text += b.Content
	}
	text = strings.TrimSpace(strings.ReplaceAll(text, "\n", " "))
	if b.Reply != nil {
		return text + "//" + b.Reply.String()
	}
	return text
}

// Chain 沿 ReplyID 逐级查库重建 Reply 链，值接收器不会修改调用方持有的 Blog。
// 下一条不存在或遇到环时停止。查库出错时返回已经找到的前缀和错误。
func (b Blog) Chain(db *gorm.DB) (*Blog, error) {
	cur := &b
	seen := map[uint64]bool{b.ID: true}

	for cur.ReplyID != nil {
		id := *cur.ReplyID
		if id == 0 || seen[id] {
			break
		}
		seen[id] = true

		var next Blog
		err := db.Where("id = ?", id).Limit(1).Find(&next).Error
		if err != nil {
			return &b, err
		}
		if next.ID == 0 {
			break
		}
		cur.Reply = &next
		cur = &next
	}
	return &b, nil
}
