// Package setup 提供首次部署的安装引导: 未找到 config.yaml 时启动一个引导页,
// 由用户在网页填写数据库与管理员信息, 服务端校验并初始化后写入配置, 再热切换到正式站点。
package setup

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"regexp"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"iycms/internal/config"
)

// Options 安装引导的运行参数
type Options struct {
	ConfigPath  string                     // 配置写入路径(如 config.yaml)
	WebFS       fs.FS                      // 前端静态资源(web 目录), 用于读取 setup.html
	BaseCfg     *config.Config             // 当前启动配置(安装时复制并覆盖用户输入)
	OnInstalled func(*config.Config) error // 安装完成回调: 用新配置构建并激活正式站点
}

var identRe = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// installReq 安装表单请求
type installReq struct {
	DBHost     string `json:"db_host"`
	DBPort     int    `json:"db_port"`
	DBUser     string `json:"db_user"`
	DBPassword string `json:"db_password"`
	DBName     string `json:"db_name"`
	DBPrefix   string `json:"db_prefix"`
	AdminUser  string `json:"admin_user"`
	AdminPass  string `json:"admin_pass"`
	SiteName   string `json:"site_name"`
}

// NewEngine 构建安装引导路由
func NewEngine(o Options) http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())

	// 引导页
	r.GET("/", func(c *gin.Context) {
		data, err := fs.ReadFile(o.WebFS, "setup.html")
		if err != nil {
			c.String(http.StatusInternalServerError, "安装引导页缺失: %v", err)
			return
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", data)
	})
	r.GET("/favicon.ico", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	r.POST("/api/setup/test", func(c *gin.Context) {
		var req installReq
		if err := c.ShouldBindJSON(&req); err != nil {
			respond(c, http.StatusOK, 1, "参数格式错误", nil)
			return
		}
		if msg := validateDB(req); msg != "" {
			respond(c, http.StatusOK, 1, msg, nil)
			return
		}
		db, err := openServer(req)
		if err != nil {
			respond(c, http.StatusOK, 1, "连接失败: "+err.Error(), nil)
			return
		}
		sqlDB, err := db.DB()
		if err != nil {
			respond(c, http.StatusOK, 1, "连接失败: "+err.Error(), nil)
			return
		}
		defer sqlDB.Close()
		respond(c, http.StatusOK, 0, "数据库连接成功", nil)
	})

	r.POST("/api/setup/install", func(c *gin.Context) {
		var req installReq
		if err := c.ShouldBindJSON(&req); err != nil {
			respond(c, http.StatusOK, 1, "参数格式错误", nil)
			return
		}
		if msg := validateAll(req); msg != "" {
			respond(c, http.StatusOK, 1, msg, nil)
			return
		}
		// 1. 连接 MySQL 并创建数据库(不存在则建)
		db, err := openServer(req)
		if err != nil {
			respond(c, http.StatusOK, 1, "连接数据库失败: "+err.Error(), nil)
			return
		}
		if err := db.Exec(fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci", req.DBName)).Error; err != nil {
			respond(c, http.StatusOK, 1, "创建数据库失败: "+err.Error(), nil)
			return
		}
		if sqlDB, e := db.DB(); e == nil {
			sqlDB.Close()
		}

		// 2. 组装最终配置(以启动配置为底, 覆盖安装输入)
		cfg := *o.BaseCfg
		cfg.DB.Host = req.DBHost
		cfg.DB.Port = req.DBPort
		cfg.DB.User = req.DBUser
		cfg.DB.Password = req.DBPassword
		cfg.DB.Name = req.DBName
		cfg.DB.Prefix = req.DBPrefix
		if cfg.DB.Charset == "" {
			cfg.DB.Charset = "utf8mb4"
		}
		cfg.Server.AdminUser = req.AdminUser
		cfg.Server.AdminPass = req.AdminPass
		if req.SiteName != "" {
			cfg.Server.SiteName = req.SiteName
		}
		cfg.Server.JWTSecret = randomSecret()
		cfg.UsedFile = true

		// 3. 持久化配置
		if err := config.Save(o.ConfigPath, &cfg); err != nil {
			respond(c, http.StatusOK, 1, "写入配置失败: "+err.Error(), nil)
			return
		}

		// 4. 激活正式站点(建表/初始化管理员/切换路由)
		if err := o.OnInstalled(&cfg); err != nil {
			slog.Error("安装后激活失败", "err", err)
			respond(c, http.StatusOK, 1, "初始化失败: "+err.Error(), nil)
			return
		}
		slog.Info("安装完成, 已切换至正式站点")
		respond(c, http.StatusOK, 0, "安装成功", gin.H{"redirect": "/admin.html"})
	})

	return r
}

// openServer 连接 MySQL 服务器(不指定具体库, 用于测试连接与建库)
func openServer(req installReq) (*gorm.DB, error) {
	charset := "utf8mb4"
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/?charset=%s&parseTime=True&loc=Local&timeout=8s",
		req.DBUser, req.DBPassword, req.DBHost, req.DBPort, charset)
	return gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
}

func validateDB(req installReq) string {
	switch {
	case req.DBHost == "":
		return "请填写数据库地址"
	case req.DBPort <= 0 || req.DBPort > 65535:
		return "数据库端口无效"
	case req.DBUser == "":
		return "请填写数据库用户名"
	case req.DBName == "":
		return "请填写数据库名"
	case !identRe.MatchString(req.DBName):
		return "数据库名只能包含字母、数字和下划线"
	case req.DBPrefix != "" && !identRe.MatchString(req.DBPrefix):
		return "表前缀只能包含字母、数字和下划线"
	}
	return ""
}

func validateAll(req installReq) string {
	if msg := validateDB(req); msg != "" {
		return msg
	}
	switch {
	case req.AdminUser == "":
		return "请填写管理员账号"
	case len(req.AdminPass) < 6:
		return "管理员密码至少 6 位"
	}
	return ""
}

// randomSecret 生成 32 字节随机 JWT 密钥
func randomSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "iycms-" + hex.EncodeToString([]byte(fmt.Sprint(len(b))))
	}
	return hex.EncodeToString(b)
}

func respond(c *gin.Context, status, code int, msg string, data interface{}) {
	c.JSON(status, gin.H{"code": code, "msg": msg, "data": data})
}
