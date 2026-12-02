package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"iycms/internal/collector"
	"iycms/internal/config"
	"iycms/internal/middleware"
	"iycms/internal/model"
	"iycms/internal/router"
	"iycms/internal/setup"
	"iycms/internal/task"
	"iycms/internal/theme"
)

// 仅内置后台管理页与公共第三方库(vendor); 前台主题模板/样式/脚本不再打入二进制,
// 统一从运行目录 templates/<主题名>/ 读取, 主题文件单独下载解压即可生效。
//
//go:embed web/admin.html web/setup.html web/css/admin.css web/js/admin-*.js web/vendor
var webFS embed.FS

func main() {
	// 初始化日志: 同时输出到控制台和文件
	initLogging()

	const cfgPath = "config.yaml"
	cfg, err := config.Load(cfgPath)
	if err != nil {
		slog.Error("加载配置失败", "err", err)
		os.Exit(1)
	}

	// 命令行端口优先: 兼容 -port/--port/-p <端口>(如宝塔面板自定义启动命令)
	cfg.Server.Port = resolvePortArg(cfg.Server.Port)

	// 先绑定监听端口: 首选端口被占用时自动回退到下一个可用端口,
	// 避免因端口冲突导致进程崩溃-重启循环(如宝塔默认 8080 被其它服务占用)。
	// 绑定成功后再构建 handler, 确保启动日志打印的是实际监听端口。
	ln, actualPort, err := listenWithFallback(cfg.Server.Port, 100)
	if err != nil {
		slog.Error("服务启动失败", "err", err)
		os.Exit(1)
	}
	cfg.Server.Port = actualPort

	webSub, _ := fs.Sub(webFS, "web")

	// 可切换的 handler: 安装引导完成后热切换为正式站点, 无需重启进程
	sw := &switchHandler{}

	// 是否需要安装引导: 无 config.yaml 且未通过环境变量提供数据库配置(如宝塔面板)
	needSetup := !cfg.UsedFile && os.Getenv("IYCMS_DB_HOST") == "" && os.Getenv("IYCMS_DB_NAME") == ""

	var app *appRuntime
	if needSetup {
		slog.Info("未检测到配置, 已进入安装引导模式; 请在浏览器打开安装向导完成初始化", "port", cfg.Server.Port)
		sw.Set(setup.NewEngine(setup.Options{
			ConfigPath: cfgPath,
			WebFS:      webSub,
			BaseCfg:    cfg,
			OnInstalled: func(newCfg *config.Config) error {
				a, err := buildApp(newCfg, webSub)
				if err != nil {
					return err
				}
				app = a
				sw.Set(a.handler)
				return nil
			},
		}))
	} else {
		// 安全警告: JWT 密钥为默认值时提示
		if cfg.Server.JWTSecret == "iycms-single-file-secret-change-me" || cfg.Server.JWTSecret == "please-change-me-to-a-random-secret" {
			slog.Warn("JWT 密钥使用默认值, 生产环境请务必通过 IYCMS_JWT_SECRET 或 config.yaml 设置随机密钥")
		}
		a, err := buildApp(cfg, webSub)
		if err != nil {
			slog.Error("服务启动失败", "err", err)
			os.Exit(1)
		}
		app = a
		sw.Set(a.handler)
	}

	addr := fmt.Sprintf(":%d", actualPort)
	srv := &http.Server{
		Handler:      sw,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 60 * time.Second,
	}

	// 优雅停机: 监听系统信号, 等待在途请求完成
	go func() {
		slog.Info("iycms-go 已启动", "addr", addr)
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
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
	if app != nil && app.stop != nil {
		app.stop()
	}
	slog.Info("服务已安全退出")
}

// resolvePortArg 手动解析命令行端口参数(支持 -port / --port / -p <端口>)。
// 仅识别端口参数并忽略其它未知参数, 避免与宝塔等面板的启动脚本参数冲突。
func resolvePortArg(def int) int {
	for i := 1; i < len(os.Args); i++ {
		a := os.Args[i]
		if a == "-port" || a == "--port" || a == "-p" {
			if i+1 < len(os.Args) {
				if n, err := strconv.Atoi(os.Args[i+1]); err == nil && n > 0 && n < 65536 {
					return n
				}
			}
		}
	}
	return def
}

// listenWithFallback 绑定首选端口; 若该端口被占用(EADDRINUSE), 则依次尝试
// preferred+1, preferred+2 ... 直到找到可用端口或达到 maxTry 次。
// 仅对 "端口占用" 错误回退, 其它错误(如权限不足)直接返回, 便于定位真实问题。
// 返回已绑定的监听器与实际使用的端口。
func listenWithFallback(preferred, maxTry int) (net.Listener, int, error) {
	if maxTry < 1 {
		maxTry = 1
	}
	for i := 0; i < maxTry; i++ {
		port := preferred + i
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err == nil {
			if i > 0 {
				slog.Warn("首选端口被占用, 已自动切换到可用端口", "preferred", preferred, "actual", port)
			}
			return ln, port, nil
		}
		if !isAddrInUse(err) {
			return nil, 0, err
		}
		slog.Warn("端口被占用, 尝试下一个端口", "port", port, "trying", port+1)
	}
	return nil, 0, fmt.Errorf("在 %d~%d 范围内未找到可用端口", preferred, preferred+maxTry-1)
}

// isAddrInUse 判断错误是否为 "地址/端口已被占用"(兼容不同系统的错误包装)
func isAddrInUse(err error) bool {
	var ne *net.OpError
	if errors.As(err, &ne) {
		if errors.Is(ne.Err, syscall.EADDRINUSE) {
			return true
		}
		var se *os.SyscallError
		if errors.As(ne.Err, &se) {
			return errors.Is(se.Err, syscall.EADDRINUSE)
		}
	}
	return strings.Contains(err.Error(), "address already in use")
}

// switchHandler 允许在运行期原子替换底层 http.Handler(安装引导 -> 正式站点)
type switchHandler struct {
	mu sync.RWMutex
	h  http.Handler
}

func (s *switchHandler) Set(h http.Handler) {
	s.mu.Lock()
	s.h = h
	s.mu.Unlock()
}

func (s *switchHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	h := s.h
	s.mu.RUnlock()
	h.ServeHTTP(w, r)
}

// appRuntime 正式站点运行体: 路由 handler 与停机清理函数
type appRuntime struct {
	handler http.Handler
	stop    func()
}

// buildApp 用给定配置构建正式站点(数据库/采集/调度/主题/路由)。
// 安装引导完成后也会调用它完成激活, 因此这里集中所有正式启动逻辑。
func buildApp(cfg *config.Config, webSub fs.FS) (*appRuntime, error) {
	middleware.InitJWT(cfg.Server.JWTSecret)

	if err := model.Init(cfg); err != nil {
		return nil, fmt.Errorf("数据库初始化失败: %w", err)
	}

	// 采集引擎
	fetcher := collector.NewFetcher(cfg.Collect.IntervalMs, cfg.Collect.TimeoutSec, cfg.Collect.RetryCount)
	pipeline := collector.NewPipeline(model.DB)
	pool := collector.NewPool(fetcher, pipeline, cfg.Collect.WorkerCount)
	collectMgr := collector.NewManager(model.DB, pool, cfg.Collect.MaxPages)

	// 定时调度
	scheduler := task.NewScheduler(model.DB, collectMgr)
	scheduler.Start()

	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())

	// 主题管理器: 从 templates/ 目录读取已解压的主题, 支持后台运行时切换,
	// 模板/配置修改热重载无需重启。程序不再内置前台主题, 需将主题文件解压到 templates/<主题名>/。
	themeMgr, err := theme.New("templates", cfg.TemplateDir)
	if err != nil {
		scheduler.Stop()
		return nil, fmt.Errorf("主题管理器初始化失败: %w", err)
	}

	router.Setup(r, webSub, themeMgr, model.DB, collectMgr, cfg.Server.CORSOrigins)

	return &appRuntime{handler: r, stop: scheduler.Stop}, nil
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
