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
)

var session = req.NewSession(
	req.ParseURL("https://weibo.com/"),
	req.SetUserAgent(req.UserAgent),
	req.SetHeaderMap(map[string]string{
		"Referer":          "https://weibo.com/",
		"X-Requested-With": "XMLHttpRequest",
	}),
)

// XSRF 是 GET 请求构造器，直接嵌入结构体使用
type XSRF struct {
	http.CookieJar

	// Token 零值时从 XSRF-TOKEN Cookie 取值，写进 X-Xsrf-Token 请求头。
	Token string `req:"header:X-Xsrf-Token,omitempty" cookie:"XSRF-TOKEN"`
}

func (XSRF) Method() string {
	return http.MethodGet
}

// ProfileInfo 获取博主信息
type ProfileInfo struct {
	XSRF
	UID string `req:"query"` // 博主标识符
}

func (ProfileInfo) RawURL() string {
	return "/ajax/profile/info"
}

var _ req.API = ProfileInfo{}

type ProfileInfoResponse struct {
	Ok   int `json:"ok"`
	Data struct {
		User struct {
			IDStr             string `json:"idstr"`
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
		return fmt.Errorf("weibo: get profile info: %d", r.Ok)
	}
	return nil
}

var _ req.Unwrap = ProfileInfoResponse{}

func (r ProfileInfoResponse) ToAuthor() model.Author {
	banner, _, _ := strings.Cut(r.Data.User.CoverImagePhone, ";")
	return model.Author{
		UID:       r.Data.User.IDStr,
		Name:      r.Data.User.ScreenName,
		Desc:      r.Data.User.Description,
		Avatar:    r.Data.User.AvatarHd,
		Banner:    banner,
		Follower:  r.Data.User.FollowersCountStr,
		Following: strconv.Itoa(r.Data.User.FriendsCount),
	}
}

// SetProfileInfo 完善博主信息
func SetProfileInfo(ctx context.Context, blog *model.Blog, jar http.CookieJar) {
	var r ProfileInfoResponse
	err := session.ResultWithContext(ctx, ProfileInfo{CookieJar: jar, UID: blog.UID}, &r)
	if err != nil {
		blog.Extra["profile_info_error"] = err
	} else {
		blog.Author = r.ToAuthor()
	}
	if blog.Reply != nil {
		SetProfileInfo(ctx, blog.Reply, jar)
	}
}

// Mymlog 获取博文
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

type PicInfo struct {
	URL string `json:"url"`
}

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
	IsTop           int    `json:"isTop,omitempty"`
	Text            string `json:"text"`
	TextRaw         string `json:"text_raw"`
	RegionName      string `json:"region_name"`
	RetweetedStatus *Mblog `json:"retweeted_status,omitempty"`
	PageInfo        struct {
		MediaInfo struct {
			Mp4720PMp4 string `json:"mp4_720p_mp4"`
		} `json:"media_info"`
	} `json:"page_info,omitempty"`
	Title struct {
		Text string `json:"text"`
	} `json:"title,omitempty"`
}

// ToBlog 将微博转换成通用博文模型
func (mblog *Mblog) ToBlog() *model.Blog {
	blog := &model.Blog{
		UID:       mblog.User.Idstr,
		Name:      mblog.User.ScreenName,
		Avatar:    mblog.User.AvatarHd,
		MID:       mblog.Mid,
		URL:       fmt.Sprintf("https://weibo.com/%s/%s", mblog.User.Idstr, mblog.Mblogid),
		Site:      "weibo.com",
		Type:      "blog",
		Title:     mblog.Title.Text,
		Source:    mblog.RegionName,
		Version:   strconv.Itoa(mblog.EditCount),
		Content:   mblog.Text,
		Plaintext: mblog.TextRaw,
		Extra: map[string]any{
			"device": mblog.Source,
			"is_top": mblog.IsTop == 1,
		},
	}
	// 判断是否为点赞了微博
	if strings.Contains(blog.Title, "赞过的") {
		blog.Type = "like"
	}
	// 解析时间
	blog.Time, blog.Extra["time_parse_error"] = time.Parse(time.RubyDate, mblog.CreatedAt)
	// 添加配图
	for _, picID := range mblog.PicIds {
		if pic, ok := mblog.PicInfos[picID]; ok {
			blog.Assets = append(blog.Assets, pic.Largest.URL)
		}
	}
	// 添加视频
	if mblog.PageInfo.MediaInfo.Mp4720PMp4 != "" {
		blog.Assets = append(blog.Assets, mblog.PageInfo.MediaInfo.Mp4720PMp4)
	}
	// 解析被回复博文
	if mblog.RetweetedStatus != nil {
		blog.Reply = mblog.RetweetedStatus.ToBlog()
	}
	return blog
}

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
		return fmt.Errorf("failed to get mymlog: %s (%d)", r.Message, r.Ok)
	}
	return nil
}

var _ req.Unwrap = (*MymlogResponse)(nil)

func GetMymlog(ctx context.Context, uid int, jar http.CookieJar) (r MymlogResponse, err error) {
	err = session.ResultWithContext(ctx, Mymlog{XSRF: XSRF{CookieJar: jar}, UID: uid}, &r)
	return
}
