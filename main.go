package main

import (
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"iycms/internal/collector"
	"iycms/internal/config"
	"iycms/internal/middleware"
	"iycms/internal/model"
	"iycms/internal/router"
	"iycms/internal/task"
)

//go:embed web
var webFS embed.FS

func main() {
	// 加载配置: 无 config.yaml 时使用内置默认配置(单文件模式), 可用环境变量 IYCMS_* 覆盖
	cfg, err := config.Load("config.yaml")
	if err != nil {
		log.Fatalf("加载配置失败: %v", err)
	}
	if !cfg.UsedFile {
		log.Printf("[配置] 未找到 config.yaml, 使用内置默认配置(单文件模式); 可用环境变量 IYCMS_DB_HOST / IYCMS_DB_PASSWORD 等覆盖")
	}

	// 初始化 JWT
	middleware.InitJWT(cfg.Server.JWTSecret)

	// 初始化数据库
	if err := model.Init(&cfg.DB); err != nil {
		log.Fatalf("数据库初始化失败: %v", err)
	}

	// 采集引擎
	fetcher := collector.NewFetcher(cfg.Collect.IntervalMs, cfg.Collect.TimeoutSec, cfg.Collect.RetryCount)
	pipeline := collector.NewPipeline(model.DB)
	pool := collector.NewPool(fetcher, pipeline, cfg.Collect.WorkerCount)
	collectMgr := collector.NewManager(model.DB, pool, cfg.Collect.MaxPages)

	// 定时调度
	scheduler := task.NewScheduler(model.DB, collectMgr)
	scheduler.Start()
	defer scheduler.Stop()

	// 路由
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())
	webSub, _ := fs.Sub(webFS, "web")
	router.Setup(r, webSub, model.DB, collectMgr)

	// 启动
	addr := fmt.Sprintf(":%d", cfg.Server.Port)
	srv := &http.Server{
		Addr:         addr,
		Handler:      r,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 60 * time.Second,
	}
	log.Printf("iycms-go 已启动, 监听 %s", addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("服务启动失败: %v", err)
	}
}
