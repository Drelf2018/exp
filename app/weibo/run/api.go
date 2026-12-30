package run

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Drelf2018/exp/model"
	"github.com/Drelf2018/req"
	"gorm.io/gorm"
)

const Site string = "weibo.com"

var session = req.NewSession(
	req.ParseURL("https://weibo.com/"),
	req.SetUserAgent(req.UserAgent),
	req.SetHeaderMap(map[string]string{
		"Referer":          "https://weibo.com/",
		"X-Requested-With": "XMLHttpRequest",
	}),
)

// XSRF 是 GET 请求构造器，直接嵌入结构体使用。
//
// Token 零值时从 XSRF-TOKEN Cookie 取值，写进 X-Xsrf-Token 请求头。
type XSRF struct {
	http.CookieJar
	Token string `req:"header:X-Xsrf-Token,omitempty" cookie:"XSRF-TOKEN"`
}

func (XSRF) Method() string {
	return http.MethodGet
}

// ProfileInfo 用来获取博主信息。
type ProfileInfo struct {
	XSRF
	UID string `req:"query"` // 博主标识符
}

func (ProfileInfo) RawURL() string {
	return "/ajax/profile/info"
}

var _ req.API = ProfileInfo{}

// ProfileInfoResponse 是获取博主信息的响应结构体。
type ProfileInfoResponse struct {
	Ok   int `json:"ok"`
	Data struct {
		User struct {
			Idstr             string `json:"idstr"`
			AvatarHd          string `json:"avatar_hd"`
			ScreenName        string `json:"screen_name"`
			Description       string `json:"description"`
			FollowersCountStr string `json:"followers_count_str"`
			FriendsCount      int    `json:"friends_count"`
			CoverImagePhone   string `json:"cover_image_phone"`
		} `json:"user"`
	} `json:"data"`
}

func (r ProfileInfoResponse) Unwrap() error {
	if r.Ok != 1 {
		return fmt.Errorf("weibo: profile info (%d)", r.Ok)
	}
	return nil
}

var _ req.Unwrap = ProfileInfoResponse{}

// ToAuthor 将博主信息转成通用博文作者。
func (r ProfileInfoResponse) ToAuthor() model.Author {
	return model.Author{
		UID:         r.Data.User.Idstr,
		Name:        r.Data.User.ScreenName,
		Avatar:      r.Data.User.AvatarHd,
		Banner:      r.Data.User.CoverImagePhone,
		Follower:    r.Data.User.FollowersCountStr,
		Following:   strconv.Itoa(r.Data.User.FriendsCount),
		Description: r.Data.User.Description,
	}
}

// Mymlog 用来获取微博。
type Mymlog struct {
	XSRF
	UID     int `req:"query"`             // 博主标识符
	Page    int `req:"query" default:"1"` // 查询页数，默认第 1 页
	Feature int `req:"query" default:"0"` // 未知参数
}

func (Mymlog) RawURL() string {
	return "/ajax/statuses/mymblog"
}

var _ req.API = Mymlog{}

// PicInfo 是微博配图的链接。
type PicInfo struct {
	URL string `json:"url"`
}

// Visible 是微博的可见性对象。
type Visible struct {
	Type   int `json:"type"`
	ListID any `json:"list_id"`
}

// ToVisibility 把微博的 visible.type 转成通用可见性。
//
// type 0 公开、1 私密、3 指定分组、4 密友（2 也见写作密友）。
func (v Visible) ToVisibility() model.Visibility {
	switch v.Type {
	case 0:
		return model.VisibilityPublic
	case 1:
		return model.VisibilityPrivate
	case 2, 4:
		return model.VisibilityFriends
	case 3:
		return model.VisibilityGroup
	}
	return ""
}

// Mblog 是单条微博结构体。
type Mblog struct {
	CreatedAt string `json:"created_at"`
	Mid       string `json:"mid"`
	Mblogid   string `json:"mblogid"`
	User      struct {
		Idstr      string `json:"idstr"`
		ScreenName string `json:"screen_name"`
		AvatarHd   string `json:"avatar_hd"`
	} `json:"user"`
	EditCount int      `json:"edit_count"`
	Source    string   `json:"source"`
	PicIds    []string `json:"pic_ids"`
	PicInfos  map[string]struct {
		Largest PicInfo `json:"largest"`
	} `json:"pic_infos,omitempty"`
	IsTop           int      `json:"isTop,omitempty"`
	IsLongText      bool     `json:"isLongText"`
	TextLength      int      `json:"textLength"`
	Text            string   `json:"text"`
	TextRaw         string   `json:"text_raw"`
	RegionName      string   `json:"region_name"`
	Visible         *Visible `json:"visible"`
	RetweetedStatus *Mblog   `json:"retweeted_status,omitempty"`
	PageInfo        struct {
		MediaInfo struct {
			Mp4720PMp4 string `json:"mp4_720p_mp4"`
		} `json:"media_info"`
	} `json:"page_info"`
	Title struct {
		Text string `json:"text"`
	} `json:"title"`
}

// Type 判断微博类型。
func (m *Mblog) Type() model.Type {
	switch {
	case strings.Contains(m.Title.Text, "赞过的"):
		return model.TypeLike
	case m.RetweetedStatus != nil:
		return model.TypeRepost
	default:
		return model.TypeBlog
	}
}

// Match 用标识符、发布网站、类型和编辑版本匹配博文。
func (m *Mblog) Match(tx *gorm.DB) *gorm.DB {
	return tx.Where("mid = ? AND site = ? AND type = ? AND version = ?", m.Mid, Site, m.Type(), strconv.Itoa(m.EditCount))
}

// 微博对于用户点赞的微博，会把原微博直接返回，不带有本博主的信息，
// 这会导致读者理解成其他博主的动态，所以我们需要获取本博主信息，将点赞包装一层
func (m *Mblog) toLikeBlog(ctx context.Context, jar http.CookieJar, me string) *model.Blog {
	// 清除错误设置在原微博上的标题
	blog := m.toContentBlog(ctx, jar)
	blog.Title = ""
	wrapper := &model.Blog{
		UID:        me,
		MID:        blog.MID,
		URL:        blog.URL,
		Site:       blog.Site,
		Type:       model.TypeLike,
		Time:       blog.Time,
		Version:    blog.Version,
		Plaintext:  m.Title.Text,
		Visibility: blog.Visibility,
		Extra:      map[string]any{},
		Reply:      blog,
	}
	// 完善本博主信息
	var r ProfileInfoResponse
	err := session.ResultWithContext(ctx, ProfileInfo{CookieJar: jar, UID: me}, &r)
	if err != nil {
		wrapper.Extra["profile"] = map[string]any{
			"error": err,
		}
	} else {
		wrapper.Author = r.ToAuthor()
	}
	return wrapper
}

func (m *Mblog) toContentBlog(ctx context.Context, jar http.CookieJar) *model.Blog {
	blog := &model.Blog{
		UID:       m.User.Idstr,
		Name:      m.User.ScreenName,
		Avatar:    m.User.AvatarHd,
		MID:       m.Mid,
		URL:       fmt.Sprintf("https://weibo.com/%s/%s", m.User.Idstr, m.Mblogid),
		Site:      Site,
		Title:     m.Title.Text,
		Version:   strconv.Itoa(m.EditCount),
		Content:   m.Text,
		Plaintext: m.TextRaw,
		Extra: map[string]any{
			"device":   m.Source,
			"pinned":   m.IsTop == 1,
			"location": m.RegionName,
		},
	}
	// 解析时间，如果出错则把原值和错误信息保存在拓展字段
	var parseErr error
	blog.Time, parseErr = time.Parse(time.RubyDate, m.CreatedAt)
	if parseErr != nil {
		blog.Extra["time"] = map[string]any{
			"error":    parseErr,
			"original": m.CreatedAt,
		}
	}
	// 判断可见性
	if m.Visible != nil {
		blog.Visibility = m.Visible.ToVisibility()
	}
	// 添加配图
	for _, picID := range m.PicIds {
		if pic, ok := m.PicInfos[picID]; ok && pic.Largest.URL != "" {
			blog.Assets = append(blog.Assets, pic.Largest.URL)
		}
	}
	// 添加视频
	if m.PageInfo.MediaInfo.Mp4720PMp4 != "" {
		blog.Assets = append(blog.Assets, m.PageInfo.MediaInfo.Mp4720PMp4)
	}
	// 长微博补全
	if m.IsLongText {
		resp, longErr := GetLongText(ctx, jar, m.Mid)
		if longErr != nil {
			blog.Extra["long"] = map[string]any{
				"error": longErr,
			}
		} else {
			text, raw := resp.Data.LongTextContent, resp.Data.LongTextContentRaw
			if text != "" || raw != "" {
				if text == "" {
					text = raw
				}
				if raw == "" {
					raw = text
				}
				blog.Extra["short"] = map[string]any{
					"content":   blog.Content,
					"plaintext": blog.Plaintext,
				}
				blog.Content, blog.Plaintext = text, raw
			}
		}
	}
	// 完善博主信息
	var r ProfileInfoResponse
	profileErr := session.ResultWithContext(ctx, ProfileInfo{CookieJar: jar, UID: blog.UID}, &r)
	if profileErr != nil {
		blog.Extra["profile"] = map[string]any{
			"error": profileErr,
		}
	} else {
		blog.Author = r.ToAuthor()
	}
	// 递归转换关联博文
	if m.RetweetedStatus != nil {
		blog.Type = model.TypeRepost
		blog.Reply = m.RetweetedStatus.toContentBlog(ctx, jar)
	} else {
		blog.Type = model.TypeBlog
	}
	return blog
}

// ToBlog 将微博转换成通用博文模型
func (m *Mblog) ToBlog(ctx context.Context, jar http.CookieJar, me string) *model.Blog {
	if strings.Contains(m.Title.Text, "赞过的") {
		return m.toLikeBlog(ctx, jar, me)
	}
	return m.toContentBlog(ctx, jar)
}

// MymlogResponse 是获取微博的响应结构体。
type MymlogResponse struct {
	Ok      int    `json:"ok"`
	Message string `json:"message"`
	Data    struct {
		SinceID           any     `json:"since_id"`
		List              []Mblog `json:"list"`
		StatusVisible     int     `json:"status_visible"`
		BottomTipsVisible bool    `json:"bottom_tips_visible"`
		BottomTipsText    string  `json:"bottom_tips_text"`
		TopicList         []any   `json:"topicList"`
		Total             int     `json:"total"`
	} `json:"data"`
}

func (r MymlogResponse) Unwrap() error {
	if r.Ok != 1 {
		return fmt.Errorf("weibo: mymlog %q (%d)", r.Message, r.Ok)
	}
	return nil
}

var _ req.Unwrap = (*MymlogResponse)(nil)

// GetMymlog 获取博主最新一页的微博。
func GetMymlog(ctx context.Context, jar http.CookieJar, uid int) (r MymlogResponse, err error) {
	err = session.ResultWithContext(ctx, Mymlog{CookieJar: jar, UID: uid}, &r)
	return
}

// FetchLevel 是获取评论时的等级。
type FetchLevel int

const (
	LevelBlog    FetchLevel = 0 // 获取一级评论的等级
	LevelComment FetchLevel = 1 // 获取子评论的等级
)

// LongText 用来获取长文全文。mymlog 里 isLongText=true 时 text / text_raw 只是摘要。
type LongText struct {
	XSRF
	ID string `json:"id" req:"query"` // 博文标识符
}

func (LongText) RawURL() string {
	return "/ajax/statuses/longtext"
}

var _ req.API = LongText{}

// LongTextResponse 是长文接口的响应。
type LongTextResponse struct {
	Ok   int `json:"ok"`
	Data struct {
		LongTextContent    string `json:"longTextContent"`
		LongTextContentRaw string `json:"longTextContent_raw"`
	} `json:"data"`
}

func (r LongTextResponse) Unwrap() error {
	if r.Ok != 1 {
		return fmt.Errorf("weibo: longtext (%d)", r.Ok)
	}
	return nil
}

var _ req.Unwrap = LongTextResponse{}

// GetLongText 获取一条长文的全文。
func GetLongText(ctx context.Context, jar http.CookieJar, id string) (r LongTextResponse, err error) {
	err = session.ResultWithContext(ctx, LongText{CookieJar: jar, ID: id}, &r)
	return
}

// Comments 用来获取微博评论。
//
// FetchLevel 为 0 时，ID 是博文标识符，取一级评论。为 1 时，ID 是评论标识符，取子评论。
type Comments struct {
	XSRF
	ID             string     `req:"query"`              // 博文标识符或评论标识符
	UID            string     `req:"query"`              // 博主标识符
	MaxID          int64      `req:"query" default:"0"`  // 翻页游标，0 表示第一页
	Count          int        `req:"query" default:"20"` // 每页数量
	Flow           int        `req:"query" default:"0"`  // 0 按热度，1 按时间
	IsMix          int        `req:"query" default:"0"`  // 0 不混合热门评论，1 混合
	FetchLevel     FetchLevel `req:"query" default:"0"`  // 0 一级评论，1 子评论
	IsShowBulletin int        `req:"query" default:"2"`  // 必填，缺少时接口返回 400
}

func (Comments) RawURL() string {
	return "/ajax/statuses/buildComments"
}

var _ req.API = Comments{}

// CommentUser 是评论者信息。
type CommentUser struct {
	ID                int64  `json:"id"`
	Idstr             string `json:"idstr"`
	ScreenName        string `json:"screen_name"`
	AvatarHd          string `json:"avatar_hd"`
	AvatarLarge       string `json:"avatar_large"`
	Description       string `json:"description"`
	CoverImagePhone   string `json:"cover_image_phone"`
	FollowersCount    int    `json:"followers_count"`
	FollowersCountStr string `json:"followers_count_str"`
	FriendsCount      int    `json:"friends_count"`
}

// ToAuthor 将评论者信息转成通用博文作者。
func (u *CommentUser) ToAuthor() model.Author {
	uid := u.Idstr
	if uid == "" && u.ID != 0 {
		uid = strconv.FormatInt(u.ID, 10)
	}
	avatar := u.AvatarHd
	if avatar == "" {
		avatar = u.AvatarLarge
	}
	follower := u.FollowersCountStr
	if follower == "" && u.FollowersCount > 0 {
		follower = strconv.Itoa(u.FollowersCount)
	}
	return model.Author{
		UID:         uid,
		Name:        u.ScreenName,
		Avatar:      avatar,
		Banner:      u.CoverImagePhone,
		Follower:    follower,
		Following:   strconv.Itoa(u.FriendsCount),
		Description: u.Description,
	}
}

// CommentReply 是子评论所回复的那条评论，只有部分字段。
type CommentReply struct {
	Idstr     string       `json:"idstr"`
	Mid       string       `json:"mid"`
	Rootidstr string       `json:"rootidstr"`
	CreatedAt string       `json:"created_at"`
	Text      string       `json:"text"`
	User      *CommentUser `json:"user"`
}

func (r *CommentReply) key() string {
	if r == nil {
		return ""
	}
	if r.Idstr != "" {
		return r.Idstr
	}
	return r.Mid
}

// CommentPic 是评论配图的链接。
type CommentPic struct {
	URL string `json:"url"`
}

// CommentPicInfo 是评论配图的不同尺寸。
type CommentPicInfo struct {
	Woriginal CommentPic `json:"woriginal"`
	Large     CommentPic `json:"large"`
}

// CommentVipGif 是评论配图的归属信息。回复的 url_struct 里也可能带着被回复评论的配图，
// 这时 comment_id 指向真正的评论。
type CommentVipGif struct {
	CommentID int64 `json:"comment_id"`
}

// CommentURL 是评论配图分组。
type CommentURL struct {
	PicIds   []string                  `json:"pic_ids"`
	PicInfos map[string]CommentPicInfo `json:"pic_infos"`
	VipGif   CommentVipGif             `json:"vip_gif"`
}

// Comment 是评论结构体。
type Comment struct {
	ID           int64         `json:"id"`
	Idstr        string        `json:"idstr"`
	Mid          string        `json:"mid"`
	Rootidstr    string        `json:"rootidstr"`
	CreatedAt    string        `json:"created_at"`
	Text         string        `json:"text"`
	TextRaw      string        `json:"text_raw"`
	LikeCounts   int           `json:"like_counts"`
	TotalNumber  int           `json:"total_number"` // 回复数量
	FloorNumber  int           `json:"floor_number"`
	Source       string        `json:"source"`
	User         CommentUser   `json:"user"`
	ReplyComment *CommentReply `json:"reply_comment"` // 被回复的评论，子评论才有该字段
	Comments     []*Comment    `json:"comments"`      // 内嵌的少量子回复
	URLStruct    []CommentURL  `json:"url_struct"`    // 评论配图
}

// Key 评论标识符，优先 idstr，其次 mid，最后才是转字符串的 id。
func (c *Comment) Key() string {
	if c == nil {
		return ""
	}
	if c.Idstr != "" {
		return c.Idstr
	}
	if c.Mid != "" {
		return c.Mid
	}
	if c.ID != 0 {
		return strconv.FormatInt(c.ID, 10)
	}
	return ""
}

// ToBlog 把评论转成通用博文模型。
//
// root 是评论所属的博文，必须已入库。
//
// reply 是它回复的博文或评论，一级评论传 root，子评论传对应的父评论。
func (c *Comment) ToBlog(root, reply *model.Blog) *model.Blog {
	uri := root.URL
	if uri != "" {
		uri += "?type=comment"
	}
	comment := &model.Blog{
		Author:     c.User.ToAuthor(),
		MID:        c.Key(),
		URL:        uri,
		Site:       root.Site,
		Type:       model.TypeComment,
		Version:    "0",
		Content:    c.Text,
		Plaintext:  c.TextRaw,
		Visibility: root.Visibility,
		Extra: map[string]any{
			"like_counts":  c.LikeCounts,
			"floor_number": c.FloorNumber,
			"reply_count":  c.TotalNumber,
			"location":     c.Source,
		},
		Reply:  reply,
		BlogID: &root.ID,
	}
	var parseErr error
	comment.Time, parseErr = time.Parse(time.RubyDate, c.CreatedAt)
	if parseErr != nil {
		comment.Extra["time_parse"] = map[string]any{
			"error":    parseErr,
			"original": c.CreatedAt,
		}
	}
	if rc := c.ReplyComment; rc != nil {
		comment.Extra["reply_to_mid"] = rc.key()
		if rc.User != nil {
			comment.Extra["reply_to_uid"] = rc.User.Idstr
			comment.Extra["reply_to_name"] = rc.User.ScreenName
		}
	}
	for _, u := range c.URLStruct {
		// 回复的 url_struct 会附上被回复评论的配图，只有 vip_gif.comment_id 指向自己
		// 的才是这条评论配的图。
		if c.ID == 0 || u.VipGif.CommentID != c.ID {
			continue
		}
		for _, id := range u.PicIds {
			pic, ok := u.PicInfos[id]
			if !ok {
				continue
			}
			url := pic.Woriginal.URL
			if url == "" {
				url = pic.Large.URL
			}
			if url != "" {
				comment.Assets = append(comment.Assets, url)
			}
		}
	}
	return comment
}

// CommentsResponse 是获取评论的响应结构体。
type CommentsResponse struct {
	Ok          int        `json:"ok"`
	Data        []*Comment `json:"data"`
	MaxID       int64      `json:"max_id"`
	TotalNumber int        `json:"total_number"`
	TrendsText  string     `json:"trendsText"`
}

func (r CommentsResponse) Unwrap() error {
	if r.Ok != 1 {
		return fmt.Errorf("weibo: comments (%d)", r.Ok)
	}
	return nil
}

var _ req.Unwrap = (*CommentsResponse)(nil)

// GetComments 获取按时间倒序一页评论。
//
// fetchLevel 为 0 时 id 是博文标识符，为 1 时 id 是评论标识符。
//
// maxID 为 0 表示第一页。
func GetComments(ctx context.Context, jar http.CookieJar, uid, id string, fetchLevel FetchLevel, maxID int64) (r CommentsResponse, err error) {
	api := Comments{
		CookieJar:  jar,
		ID:         id,
		UID:        uid,
		MaxID:      maxID,
		Flow:       1,
		FetchLevel: fetchLevel,
	}
	if fetchLevel == LevelComment {
		api.IsMix = 1
	}
	err = session.ResultWithContext(ctx, api, &r)
	return
}
