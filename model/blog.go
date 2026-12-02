package model

import (
	"strings"
	"time"

	"gorm.io/gorm"
)

// Post 单条博文模型
type Post struct {
	UID       string         `json:"uid" gorm:"index:idx_blogs"`                  // 博主标识符
	Name      string         `json:"name"`                                        // 博主昵称
	Desc      string         `json:"desc"`                                        // 个人简介
	Avatar    string         `json:"avatar"`                                      // 头像链接
	Banner    string         `json:"banner"`                                      // 头图链接
	Follower  string         `json:"follower"`                                    // 粉丝数量
	Following string         `json:"following"`                                   // 关注数量
	MID       string         `json:"mid" gorm:"column:mid;index:idx_match"`       // 博文标识符
	URL       string         `json:"url"`                                         // 博文链接
	Site      string         `json:"site" gorm:"index:idx_blogs;index:idx_match"` // 发布网站
	Type      string         `json:"type" gorm:"index:idx_match"`                 // 博文类型
	Time      time.Time      `json:"time" gorm:"index:idx_blogs,sort:desc"`       // 发布时间
	Title     string         `json:"title"`                                       // 博文标题
	Source    string         `json:"source"`                                      // 博文来源
	Version   string         `json:"version" gorm:"index:idx_match"`              // 编辑版本
	Content   string         `json:"content"`                                     // 原始内容
	Plaintext string         `json:"plaintext"`                                   // 纯文本内容
	Assets    []string       `json:"assets" gorm:"serializer:json"`               // 资源链接
	Extra     map[string]any `json:"extra" gorm:"serializer:json"`                // 扩展字段
}

// Blog 博文模型，包含单条博文的信息和它的回复和评论
type Blog struct {
	Post
	ID       uint64    `json:"id" gorm:"primaryKey;autoIncrement"` // 数据库内标识符
	Created  time.Time `json:"created" gorm:"autoCreateTime"`      // 记录创建时间
	Reply    *Blog     `json:"reply"`                              // 被本文回复的博文
	ReplyID  *uint64   `json:"-"`                                  // 被回复博文的外键
	Comments []*Blog   `json:"comments"`                           // 本文的所有评论，包含多级评论
	BlogID   *uint64   `json:"-"`                                  // 评论所属的源博文的外键
}

// Match 匹配当前博文
func (b *Blog) Match(tx *gorm.DB) *gorm.DB {
	return tx.Where("mid = ? AND site = ? AND type = ? AND version = ?", b.MID, b.Site, b.Type, b.Version)
}

func (b *Blog) BeforeCreate(tx *gorm.DB) error {
	b.ID = 0
	b.Created = time.Time{}
	if b.Reply != nil {
		// 查询被回复博文是否已经保存过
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
