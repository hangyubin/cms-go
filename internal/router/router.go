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
)

// FrontWebFS 前端静态资源(embed.FS)
type FrontWebFS interface {
	fs.FS
}

// Setup 注册全部路由
func Setup(r *gin.Engine, webFS FrontWebFS, db *gorm.DB, collectM *collector.Manager) {
	r.Use(middleware.CORS())

	// 前台服务
	frontSvc := service.NewFrontService(db)
	frontH := handler.NewFrontHandler(frontSvc)

	// 后台服务
	adminSvc := service.NewAdminService(db)
	adminH := handler.NewAdminHandler(adminSvc, collectM)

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

		// 后台
		a := api.Group("/admin")
		{
			a.POST("/login", adminH.Login)
			auth := a.Group("", middleware.AuthRequired())
			{
				auth.GET("/me", adminH.Me)
				auth.GET("/dashboard", adminH.Dashboard)

				auth.GET("/types", adminH.ListTypes)
				auth.POST("/type", adminH.SaveType)
				auth.POST("/types/batch", adminH.BatchSaveTypes)
				auth.GET("/types/pinyin", adminH.TypePinyin)
				auth.DELETE("/type/:id", adminH.DeleteType)
				auth.POST("/types/import-remote", adminH.ImportRemoteTypes)

				auth.GET("/vods", adminH.ListVods)
				auth.GET("/vod/:id", adminH.GetVod)
				auth.POST("/vod", adminH.SaveVod)
				auth.DELETE("/vod/:id", adminH.DeleteVod)
				auth.DELETE("/vods/by-type", adminH.DeleteVodsByType)
				auth.DELETE("/vods/clear", adminH.ClearVods)
				auth.POST("/vods/batch-update", adminH.BatchUpdateVods)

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

	// 前端静态资源
	if webFS != nil {
		serveFrontend(r, webFS)
	}

	// 健康检查
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "ok"})
	})
}

// serveFrontend 托管内嵌前端
func serveFrontend(r *gin.Engine, webFS fs.FS) {
	fileServer := http.FileServer(http.FS(webFS))

	r.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path
		// API 未匹配返回 JSON 404
		if strings.HasPrefix(path, "/api/") {
			c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "接口不存在"})
			return
		}
		// 尝试直接访问静态文件
		if path == "/" {
			path = "/index.html"
		}
		name := strings.TrimPrefix(path, "/")
		if f, err := webFS.Open(name); err == nil {
			f.Close()
			setCacheHeaders(c, name)
			fileServer.ServeHTTP(c.Writer, c.Request)
			return
		}
		// 前端路由回退到 index.html
		if f, err := webFS.Open("index.html"); err == nil {
			f.Close()
			c.Request.URL.Path = "/index.html"
			setCacheHeaders(c, "index.html")
			fileServer.ServeHTTP(c.Writer, c.Request)
			return
		}
		c.String(http.StatusNotFound, "404 not found")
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
