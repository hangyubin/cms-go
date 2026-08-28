package config

import (
	"fmt"
	"os"
	"strconv"

	"gopkg.in/yaml.v3"
)

// Config 全局配置
type Config struct {
	Server  ServerConfig  `yaml:"server"`
	DB      DBConfig      `yaml:"db"`
	Collect CollectConfig `yaml:"collect"`
	Cache   CacheConfig   `yaml:"cache"`

	// TemplateDir 前台主题模板目录(绝对或相对路径, 如 templates/mxone)。
	// 为空时自动检测项目根下 templates/mxone 目录, 都不存在则使用编译内置模板(单文件模式)。
	TemplateDir string `yaml:"template_dir"`

	// UsedFile 标记是否加载了外部配置文件(仅用于启动日志)
	UsedFile bool `yaml:"-"`
}

type ServerConfig struct {
	Port         int    `yaml:"port"`
	JWTSecret    string `yaml:"jwt_secret"`
	AdminUser    string `yaml:"admin_user"`
	AdminPass    string `yaml:"admin_pass"`
	SiteName     string `yaml:"site_name"`
	SiteLogo     string `yaml:"site_logo"`
	SiteKeywords string `yaml:"site_keywords"`
	SiteDesc     string `yaml:"site_desc"`
	// CacheType 已废弃, 保留字段仅为旧 config.yaml 兼容解析, 实际使用 Cache.Type
	CacheType    string `yaml:"cache_type"`
	CORSOrigins  string `yaml:"cors_origins"` // CORS 允许的来源域名, 逗号分隔(如 "https://a.com,https://b.com")
}

type DBConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	Name     string `yaml:"name"`
	Prefix   string `yaml:"prefix"`
	Charset  string `yaml:"charset"`
}

type CollectConfig struct {
	WorkerCount int `yaml:"worker_count"`  // 并发 worker 数
	PageSize    int `yaml:"page_size"`     // 每次请求页大小
	MaxPages    int `yaml:"max_pages"`     // 单任务最大采集页数, 0 不限制
	TimeoutSec  int `yaml:"timeout_sec"`   // 单请求超时秒数
	IntervalMs int `yaml:"interval_ms"`   // 两次请求的固定间隔毫秒数(如 500 = 每 500ms 一个请求)
	RetryCount  int `yaml:"retry_count"`   // 失败重试次数
	SyncPics    bool `yaml:"sync_pics"`    // 是否同步图片到本地
}

type CacheConfig struct {
	Type string `yaml:"type"` // memory / file
}

// Default 内置默认配置 —— 单文件模式, 无需任何外部文件即可启动
func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Port:         8080,
			JWTSecret:    "iycms-single-file-secret-change-me",
			AdminUser:    "admin",
			AdminPass:    "admin888",
			SiteName:     "苹果CMS Go版",
			SiteKeywords: "电影,电视剧,动漫",
			SiteDesc:     "基于 maccms 改造的 Go 视频站",
		},
		DB: DBConfig{
			Host:     "127.0.0.1",
			Port:     3306,
			User:     "root",
			Password: "root",
			Name:     "maccms10",
			Prefix:   "mac_",
			Charset:  "utf8mb4",
		},
		Collect: CollectConfig{
			WorkerCount: 10,
			PageSize:    20,
			MaxPages:    0,
			TimeoutSec:  30,
			IntervalMs: 500,
			RetryCount:  2,
			SyncPics:    false,
		},
		Cache: CacheConfig{}, // setDefaults 会填充默认值
	}
}

// Load 加载配置。
// 优先读取 path 指定的 yaml 文件; 文件不存在时静默使用内置默认配置(单文件模式)。
// 无论哪种方式, 环境变量(IYCMS_ 前缀)优先覆盖关键配置, 便于宝塔面板设置。
func Load(path string) (*Config, error) {
	cfg := Default()

	if data, err := os.ReadFile(path); err == nil {
		cfg.UsedFile = true
		if err := yaml.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("解析配置文件 %s 失败: %w", path, err)
		}
	}
	cfg.setDefaults()
	cfg.applyEnv()
	return cfg, nil
}

// 补齐缺失项的默认值(针对外部配置文件缺字段的情况)
func (c *Config) setDefaults() {
	def := Default()
	if c.Server.Port == 0 {
		c.Server.Port = def.Server.Port
	}
	if c.Server.JWTSecret == "" {
		c.Server.JWTSecret = def.Server.JWTSecret
	}
	if c.Server.AdminUser == "" {
		c.Server.AdminUser = def.Server.AdminUser
	}
	if c.Server.AdminPass == "" {
		c.Server.AdminPass = def.Server.AdminPass
	}
	if c.Server.SiteName == "" {
		c.Server.SiteName = def.Server.SiteName
	}
	if c.Server.SiteKeywords == "" {
		c.Server.SiteKeywords = def.Server.SiteKeywords
	}
	if c.Server.SiteDesc == "" {
		c.Server.SiteDesc = def.Server.SiteDesc
	}
	// 兼容旧配置: 若 server.cache_type 有值但 cache.type 未设置, 则迁移
	if c.Cache.Type == "" && c.Server.CacheType != "" {
		c.Cache.Type = c.Server.CacheType
	}
	if c.Cache.Type == "" {
		c.Cache.Type = "memory"
	}
	if c.DB.Host == "" {
		c.DB.Host = def.DB.Host
	}
	if c.DB.Port == 0 {
		c.DB.Port = def.DB.Port
	}
	if c.DB.User == "" {
		c.DB.User = def.DB.User
	}
	if c.DB.Password == "" {
		c.DB.Password = def.DB.Password
	}
	if c.DB.Name == "" {
		c.DB.Name = def.DB.Name
	}
	if c.DB.Prefix == "" {
		c.DB.Prefix = def.DB.Prefix
	}
	if c.DB.Charset == "" {
		c.DB.Charset = def.DB.Charset
	}
	if c.Collect.WorkerCount == 0 {
		c.Collect.WorkerCount = def.Collect.WorkerCount
	}
	if c.Collect.PageSize == 0 {
		c.Collect.PageSize = def.Collect.PageSize
	}
	if c.Collect.MaxPages < 0 {
		c.Collect.MaxPages = 0
	}
	if c.Collect.TimeoutSec == 0 {
		c.Collect.TimeoutSec = def.Collect.TimeoutSec
	}
	if c.Collect.IntervalMs == 0 {
		c.Collect.IntervalMs = def.Collect.IntervalMs
	}
	if c.Collect.RetryCount == 0 {
		c.Collect.RetryCount = def.Collect.RetryCount
	}
}

// 环境变量覆盖: 宝塔面板 Go 项目管理器可直接配置
func (c *Config) applyEnv() {
	if v := os.Getenv("IYCMS_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Server.Port = n
		}
	}
	if v := os.Getenv("IYCMS_JWT_SECRET"); v != "" {
		c.Server.JWTSecret = v
	}
	if v := os.Getenv("IYCMS_ADMIN_USER"); v != "" {
		c.Server.AdminUser = v
	}
	if v := os.Getenv("IYCMS_ADMIN_PASS"); v != "" {
		c.Server.AdminPass = v
	}
	if v := os.Getenv("IYCMS_SITE_NAME"); v != "" {
		c.Server.SiteName = v
	}
	if v := os.Getenv("IYCMS_SITE_KEYWORDS"); v != "" {
		c.Server.SiteKeywords = v
	}
	if v := os.Getenv("IYCMS_SITE_DESC"); v != "" {
		c.Server.SiteDesc = v
	}
	if v := os.Getenv("IYCMS_DB_HOST"); v != "" {
		c.DB.Host = v
	}
	if v := os.Getenv("IYCMS_DB_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.DB.Port = n
		}
	}
	if v := os.Getenv("IYCMS_DB_USER"); v != "" {
		c.DB.User = v
	}
	if v := os.Getenv("IYCMS_DB_PASSWORD"); v != "" {
		c.DB.Password = v
	}
	if v := os.Getenv("IYCMS_DB_NAME"); v != "" {
		c.DB.Name = v
	}
	if v := os.Getenv("IYCMS_DB_PREFIX"); v != "" {
		c.DB.Prefix = v
	}
	if v := os.Getenv("IYCMS_WORKERS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			c.Collect.WorkerCount = n
		}
	}
	if v := os.Getenv("IYCMS_INTERVAL_MS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			c.Collect.IntervalMs = n
		}
	}
	if v := os.Getenv("IYCMS_TEMPLATE_DIR"); v != "" {
		c.TemplateDir = v
	}
}
