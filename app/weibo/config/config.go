package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Drelf2018/dingtalk"
	"github.com/Drelf2018/exp/qiniu"
	"github.com/glebarez/sqlite"
	"github.com/go-viper/mapstructure/v2"
	"github.com/pelletier/go-toml/v2"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"
	"gorm.io/gorm"
)

// DefaultPushURL 默认的推送微博接口地址。
const DefaultPushURL = "https://api.nana7mi.link:8080/blog"

type Logger struct {
	Level    string `json:"level" yaml:"level" toml:"level" long:"level"`
	Filename string `json:"filename" yaml:"filename" toml:"filename" long:"filename"`
}

type Database string

func (d Database) Open(dst ...any) (*gorm.DB, error) {
	db, err := gorm.Open(sqlite.Open(string(d)))
	if err != nil {
		return nil, err
	}
	return db, db.AutoMigrate(dst...)
}

type Options struct {
	Weibo    int           `json:"weibo" yaml:"weibo" toml:"weibo" long:"weibo" description:"微博 UID"`
	State    string        `json:"state" yaml:"state" toml:"state" long:"state" description:"浏览器用户数据文件名"`
	Crontab  string        `json:"crontab" yaml:"crontab" toml:"crontab" long:"crontab" description:"刷新 Cookie 任务"`
	Database Database      `json:"database" yaml:"database" toml:"database" long:"database" description:"数据库文件路径"`
	PushURL  string        `json:"push" yaml:"push" toml:"push" long:"push" description:"推送微博的接口地址"`
	Logger   Logger        `json:"Logger" yaml:"Logger" toml:"Logger" group:"Logger" description:"日志等级和文件名格式"`
	DingTalk *dingtalk.Bot `json:"DingTalk" yaml:"DingTalk" toml:"DingTalk" group:"DingTalk" description:"钉钉机器人"`
	Qiniu    *qiniu.Bucket `json:"Qiniu" yaml:"Qiniu" toml:"Qiniu" group:"Qiniu" description:"七牛云凭证"`
}

func Default() *Options {
	return &Options{
		Weibo:    123456,
		State:    "state.json",
		Crontab:  "0 4/6 * * *",
		Database: "blogs.db",
		PushURL:  DefaultPushURL,
		Logger: Logger{
			Level:    "INFO",
			Filename: "logs/2006-01-02.log",
		},
		DingTalk: &dingtalk.Bot{
			Name:   "Bot",
			Token:  "***",
			Secret: "***",
		},
		Qiniu: &qiniu.Bucket{
			Name:      "***",
			AccessKey: "***",
			SecretKey: "***",
		},
	}
}

// Load 按扩展名读取配置文件。文件不存在时先写入一份默认配置，再返回错误让调用者
// 知道还需要用户改完重来，而不是带着一份空配置继续跑下去。
func Load(path string) (*Options, error) {
	// 判断文件格式是否支持
	ext := filepath.Ext(path)
	var tagName string
	switch strings.ToLower(ext) {
	case ".yaml", ".yml":
		tagName = "yaml"
	case ".json":
		tagName = "json"
	case ".toml":
		tagName = "toml"
	default:
		return nil, fmt.Errorf("不支持的配置文件格式: %q", ext)
	}
	// 检查配置文件是否存在，不存在则输出一份默认配置文件
	_, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			if err := Write(path, Default()); err != nil {
				return nil, fmt.Errorf("无法创建默认配置文件: %w", err)
			}
			return nil, fmt.Errorf("配置文件不存在，已创建默认配置文件: %q ，请修改后重新运行", path)
		}
		return nil, err
	}
	// 读取配置文件
	v := viper.New()
	v.SetConfigFile(path)
	if err := v.ReadInConfig(); err != nil {
		return nil, err
	}
	var opts Options
	err = v.Unmarshal(&opts, viper.DecoderConfigOption(func(dc *mapstructure.DecoderConfig) {
		dc.TagName = tagName
	}))
	if err != nil {
		return nil, err
	}
	// 旧配置文件没有 push 时沿用默认地址，避免把推送地址变成空串。
	if opts.PushURL == "" {
		opts.PushURL = DefaultPushURL
	}
	// qiniu.Bucket 现在叫 name；兼容旧配置里的 bucket 键。
	if opts.Qiniu != nil && opts.Qiniu.Name == "" {
		if legacy := v.GetString("Qiniu.bucket"); legacy != "" {
			opts.Qiniu.Name = legacy
		}
	}
	return &opts, nil
}

func Write(path string, opts *Options) error {
	switch ext := filepath.Ext(path); strings.ToLower(ext) {
	case ".yaml", ".yml":
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		encoder := yaml.NewEncoder(f)
		encoder.SetIndent(2)
		defer encoder.Close()
		return encoder.Encode(opts)
	case ".json":
		data, err := json.MarshalIndent(opts, "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(path, data, 0o644)
	case ".toml":
		data, err := toml.Marshal(opts)
		if err != nil {
			return err
		}
		return os.WriteFile(path, data, 0o644)
	default:
		return fmt.Errorf("不支持的配置文件格式: %q", ext)
	}
}
