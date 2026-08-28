package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"iycms/internal/collector"
	"iycms/internal/config"
	"iycms/internal/middleware"
	"iycms/internal/model"
	"iycms/internal/router"
	"iycms/internal/task"
	"iycms/internal/theme"
)

//go:embed web
var webFS embed.FS

func main() {
	// 初始化日志: 同时输出到控制台和文件
	initLogging()

	// 加载配置: 无 config.yaml 时使用内置默认配置(单文件模式), 可用环境变量 IYCMS_* 覆盖
	cfg, err := config.Load("config.yaml")
	if err != nil {
		slog.Error("加载配置失败", "err", err)
		os.Exit(1)
	}
	if !cfg.UsedFile {
		slog.Info("未找到 config.yaml, 使用内置默认配置(单文件模式); 可用环境变量 IYCMS_DB_HOST / IYCMS_DB_PASSWORD 等覆盖")
	}

	// 安全警告: JWT 密钥为默认值时提示
	if cfg.Server.JWTSecret == "iycms-single-file-secret-change-me" || cfg.Server.JWTSecret == "please-change-me-to-a-random-secret" {
		slog.Warn("JWT 密钥使用默认值, 生产环境请务必通过 IYCMS_JWT_SECRET 或 config.yaml 设置随机密钥")
	}

	// 初始化 JWT
	middleware.InitJWT(cfg.Server.JWTSecret)

	// 初始化数据库
	if err := model.Init(&cfg.DB); err != nil {
		slog.Error("数据库初始化失败", "err", err)
		os.Exit(1)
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

	// 主题管理器: 首次运行释放内置默认主题到 templates/mxone,
	// 支持第三方模板(解压到 templates/)与后台运行时切换, 模板修改热重载无需重启。
	themeMgr, err := theme.New("templates", cfg.TemplateDir, webSub)
	if err != nil {
		slog.Error("主题管理器初始化失败", "err", err)
		os.Exit(1)
	}

	router.Setup(r, webSub, themeMgr, model.DB, collectMgr, cfg.Server.CORSOrigins)

	// 启动 HTTP 服务
	addr := fmt.Sprintf(":%d", cfg.Server.Port)
	srv := &http.Server{
		Addr:         addr,
		Handler:      r,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 60 * time.Second,
	}

	// 优雅停机: 监听系统信号, 等待在途请求完成
	go func() {
		slog.Info("iycms-go 已启动", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("服务启动失败", "err", err)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	sig := <-quit
	slog.Info("收到信号, 正在关闭服务", "signal", sig)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		slog.Error("服务关闭异常", "err", err)
	}
	slog.Info("服务已安全退出")
}

// initLogging 初始化日志: 同时输出到控制台和文件(logs/iycms.log)
// 日志文件按天轮转: 每天生成新文件, 保留最近 30 天
func initLogging() {
	logDir := "logs"
	if err := os.MkdirAll(logDir, 0755); err != nil {
		// 日志目录创建失败时仅输出到控制台
		slog.Warn("无法创建日志目录, 仅输出到控制台", "err", err)
		return
	}
	// 日志文件名包含日期
	logFile := fmt.Sprintf("%s/iycms-%s.log", logDir, time.Now().Format("2006-01-02"))
	f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		slog.Warn("无法打开日志文件, 仅输出到控制台", "err", err)
		return
	}
	// 同时输出到控制台和文件
	multiHandler := &multiLogHandler{
		handlers: []slog.Handler{
			slog.NewTextHandler(os.Stdout, nil),
			slog.NewTextHandler(f, nil),
		},
	}
	slog.SetDefault(slog.New(multiHandler))
	// 异步清理 30 天前的日志文件
	go cleanOldLogs(logDir, 30)
}

// cleanOldLogs 清理指定天数前的日志文件
func cleanOldLogs(logDir string, keepDays int) {
	cutoff := time.Now().AddDate(0, 0, -keepDays)
	entries, err := os.ReadDir(logDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			os.Remove(fmt.Sprintf("%s/%s", logDir, e.Name()))
		}
	}
}

// multiLogHandler 多目标日志处理器(同时写入多个 slog.Handler)
type multiLogHandler struct {
	handlers []slog.Handler
}

func (h *multiLogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, handler := range h.handlers {
		if handler.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

func (h *multiLogHandler) Handle(ctx context.Context, r slog.Record) error {
	for _, handler := range h.handlers {
		if handler.Enabled(ctx, r.Level) {
			if err := handler.Handle(ctx, r); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *multiLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	handlers := make([]slog.Handler, len(h.handlers))
	for i, handler := range h.handlers {
		handlers[i] = handler.WithAttrs(attrs)
	}
	return &multiLogHandler{handlers: handlers}
}

func (h *multiLogHandler) WithGroup(name string) slog.Handler {
	handlers := make([]slog.Handler, len(h.handlers))
	for i, handler := range h.handlers {
		handlers[i] = handler.WithGroup(name)
	}
	return &multiLogHandler{handlers: handlers}
}
