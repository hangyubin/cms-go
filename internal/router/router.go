package router

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"iycms/internal/collector"
	"iycms/internal/handler"
	"iycms/internal/middleware"
	"iycms/internal/service"
	"iycms/internal/theme"
)

// BuildTag 编译指纹，由构建时 ldflags -X 注入（如: 202608230659 或 git commit）
// 浏览器会对 ?v=BuildTag 的资源请求永久缓存但 URL 变化时会重新下载，
// 从而解决升级二进制后用户仍拿到旧版 CSS/JS 的缓存问题。
var BuildTag = "dev"

// FrontWebFS 前端静态资源(embed.FS)
type FrontWebFS interface {
	fs.FS
}

// Setup 注册全部路由
// webFS: 编译内置前端(后台 SPA + 内置主题兜底); themeMgr: 主题管理器(前台模板与静态资源, 支持运行时切换)。
func Setup(r *gin.Engine, webFS FrontWebFS, themeMgr *theme.Manager, db *gorm.DB, collectM *collector.Manager, corsOrigins string) {
	r.Use(middleware.CORS(corsOrigins))

	// 前台服务
	frontSvc := service.NewFrontService(db)
	frontH := handler.NewFrontHandler(frontSvc, themeMgr.Engine(), themeMgr)

	// 后台服务
	adminSvc := service.NewAdminService(db)
	adminH := handler.NewAdminHandler(adminSvc, collectM)
	themeH := handler.NewThemeHandler(themeMgr)

	api := r.Group("/api")
	{
		// 前台
		f := api.Group("/vod")
		{
			f.GET("/home", frontH.Home)
			f.GET("/types", frontH.Types)
			f.GET("/list", frontH.List)
			f.GET("/detail/:id", frontH.Detail)
			f.GET("/search", frontH.Search)
			f.GET("/letters", frontH.Letters)
			f.GET("/years", frontH.Years)
			f.GET("/filters", frontH.Filters)
			f.GET("/player-config", frontH.PlayerConfig)
			f.GET("/play", frontH.Play)
			f.GET("/history", frontH.History)
			f.GET("/progress/:id", frontH.Progress)
			f.GET("/actor/:id", frontH.Actor)
			f.GET("/search-hot", frontH.SearchHot)
		}

		// 前台工具
		t := api.Group("/tools")
		{
			t.GET("/qrcode", frontH.Qrcode) // 播放页"手机看"二维码
		}

		// 后台
		a := api.Group("/admin")
		{
			a.POST("/login", middleware.RateLimiter(10), adminH.Login)
			a.GET("/login-config", adminH.LoginConfig) // 登录页外观配置(公开)
			auth := a.Group("", middleware.AuthRequired())
			{
				auth.GET("/me", adminH.Me)
				auth.GET("/dashboard", adminH.Dashboard)
				auth.GET("/system/info", adminH.SystemInfo)

				auth.GET("/types", adminH.ListTypes)
				auth.POST("/type", adminH.SaveType)
				auth.POST("/types/batch", adminH.BatchSaveTypes)
				auth.GET("/types/pinyin", adminH.TypePinyin)
				auth.DELETE("/type/:id", adminH.DeleteType)
				auth.POST("/types/import-remote", adminH.ImportRemoteTypes)

				auth.GET("/vods", adminH.ListVods)
				auth.GET("/vods/filter-options", adminH.VodFilterOptions)
				auth.GET("/vod/:id", adminH.GetVod)
				auth.POST("/vod", adminH.SaveVod)
				auth.DELETE("/vod/:id", adminH.DeleteVod)
				auth.DELETE("/vods/by-type", adminH.DeleteVodsByType)
				auth.DELETE("/vods/clear", adminH.ClearVods)
				auth.POST("/vods/batch-update", adminH.BatchUpdateVods)
				auth.POST("/vods/batch", adminH.BatchVods)

				auth.GET("/players", adminH.ListPlayers)
				auth.POST("/player", adminH.SavePlayer)
				auth.DELETE("/player/:id", adminH.DeletePlayer)

				auth.GET("/collects", adminH.ListCollects)
				auth.POST("/collect", adminH.SaveCollect)
				auth.DELETE("/collect/:id", adminH.DeleteCollect)
				auth.POST("/collect/:id/start", adminH.StartCollect)
				auth.POST("/collect/:id/stop", adminH.StopCollect)
				auth.GET("/collect/:id/types", adminH.RemoteTypes)
				auth.POST("/collect/types/preview", adminH.PreviewRemoteTypes)
				auth.POST("/collect/bind", adminH.BindType)
				auth.GET("/collect/binds", adminH.ListBinds)
				auth.POST("/collect/binds/clear", adminH.ClearBinds)

				auth.GET("/tasks", adminH.ListTasks)
				auth.GET("/task/:id", adminH.TaskProgress)
				auth.POST("/task/:id/resume", adminH.ResumeCollect)
				auth.POST("/tasks/clear", adminH.ClearTasks)

				auth.GET("/settings", adminH.GetSettings)
				auth.POST("/settings", adminH.SaveSettings)

				// 前台主题管理
				auth.GET("/themes", themeH.List)
				auth.POST("/theme/switch", themeH.Switch)
				auth.GET("/theme/config", themeH.GetConfig)
				auth.POST("/theme/config", themeH.SaveConfig)
				auth.POST("/theme/sync", themeH.Sync)

				// 演员管理
				auth.GET("/actors", adminH.ListActors)
				auth.POST("/actor", adminH.SaveActor)
				auth.DELETE("/actor/:id", adminH.DeleteActor)

				// 采集日志
				auth.GET("/collect-logs", adminH.ListCollectLogs)
				auth.POST("/collect-logs/clear", adminH.ClearCollectLogs)
				
				// 用户管理
				auth.POST("/password", adminH.ChangePassword)

				// 数据库管理
				auth.GET("/database/tables", adminH.ListTables)
				auth.POST("/database/optimize", adminH.OptimizeTable)
				auth.POST("/database/optimize-all", adminH.OptimizeAllTables)
			}
		}
	}

	// SEO: sitemap / robots
	r.GET("/sitemap.xml", frontH.Sitemap)
	r.GET("/robots.txt", func(c *gin.Context) {
		scheme := "http"
		if c.Request.TLS != nil {
			scheme = "https"
		}
		c.Header("Content-Type", "text/plain; charset=utf-8")
		c.String(200, "User-agent: *\nAllow: /\nSitemap: "+scheme+"://"+c.Request.Host+"/sitemap.xml\n")
	})

	// SSR 前台路由(模板渲染)
	if themeMgr.Engine() != nil {
		r.GET("/", frontH.HomeHTML)
		r.GET("/vod/:id.html", frontH.DetailHTML)
		r.GET("/play/:id.html", frontH.PlayHTML)
		r.GET("/list/:id.html", frontH.ListHTML)
		r.GET("/search.html", frontH.SearchHTML)
		r.GET("/actor/:id.html", frontH.ActorHTML)
	}

	// 后台单页入口: 注入 BuildTag 使 admin.html 引用的静态资源携带编译指纹(防浏览器缓存旧版 JS/CSS)
	if webFS != nil {
		r.GET("/admin.html", func(c *gin.Context) {
			data, err := fs.ReadFile(webFS, "admin.html")
			if err != nil {
				c.String(http.StatusNotFound, "404 page not found")
				return
			}
			c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
			c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(strings.ReplaceAll(string(data), "__BUILD_TAG__", BuildTag)))
		})
	}

	// 前端静态资源
	if webFS != nil {
		serveFrontend(r, webFS, themeMgr.FS())
	}

	// 健康检查
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "ok"})
	})
}

// serveFrontend 托管前端静态资源: 外部主题目录(themeFS)优先, 缺失回退编译内置(webFS)
func serveFrontend(r *gin.Engine, webFS fs.FS, themeFS fs.FS) {
	fileServer := http.FileServer(http.FS(webFS))
	var themeServer http.Handler
	if themeFS != nil {
		themeServer = http.FileServer(http.FS(themeFS))
	}

	r.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path
		// API 未匹配返回 JSON 404
		if strings.HasPrefix(path, "/api/") {
			c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "接口不存在"})
			return
		}
		name := strings.TrimPrefix(path, "/")
		// 静态资源（css/js/img/fonts）：优先外部主题目录, 缺失回退内置
		if themeServer != nil {
			if f, err := themeFS.Open(name); err == nil {
				f.Close()
				setCacheHeaders(c, name)
				themeServer.ServeHTTP(c.Writer, c.Request)
				return
			}
		}
		if f, err := webFS.Open(name); err == nil {
			f.Close()
			setCacheHeaders(c, name)
			fileServer.ServeHTTP(c.Writer, c.Request)
			return
		}
		// 前台为 SSR, 无 SPA 回退, 未匹配路径返回 404
		c.String(http.StatusNotFound, "404 page not found")
	})
}

// setCacheHeaders 设置缓存控制头:
//   - HTML 页面禁用缓存, 防止浏览器长期缓存旧版页面导致前端无法更新
//   - 其余静态资源(js/css/图片)允许浏览器缓存一天
func setCacheHeaders(c *gin.Context, name string) {
	if strings.HasSuffix(name, ".html") {
		c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
		c.Header("Pragma", "no-cache")
		c.Header("Expires", "0")
	} else {
		c.Header("Cache-Control", "public, max-age=86400")
	}
}
