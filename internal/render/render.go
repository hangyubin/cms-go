package render

import (
	"fmt"
	"hash/fnv"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// Engine 模板渲染引擎
type Engine struct {
	pages    map[string]*template.Template // 每页独立模板克隆
	buildTag string

	// 磁盘模式(外部主题目录)字段: 支持模板文件修改后热重载
	fsys        fs.FS // 模板文件系统(embed 或 os.DirFS)
	disk        bool  // 是否为磁盘模式
	fingerprint string // 主题目录指纹(全部文件 mtime+size), 变化时热重载
	mu          sync.RWMutex

	themeCfgFn func() interface{} // 主题配置提供者(由 theme.Manager 注入, 渲染时填充 Context.ThemeCfg)
}

// SetThemeCfgFn 注入主题配置提供者(避免 render 包反向依赖 theme 包)
func (e *Engine) SetThemeCfgFn(fn func() interface{}) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.themeCfgFn = fn
}

// New 从 embed.FS 加载模板并缓存
// fs 应指向包含 vod/ 目录的文件系统(已 Sub 到 web/ 层级)
func New(webFS fs.FS, buildTag string) (*Engine, error) {
	e := &Engine{fsys: webFS, buildTag: buildTag}
	if err := e.load(); err != nil {
		return nil, err
	}
	return e, nil
}

// NewDisk 从磁盘主题目录加载模板, 支持热重载(模板或静态资源修改后无需重启)。
// dir 为主题根目录: 需包含 vod/layout.html 及各页面模板, 静态资源(css/js/vendor/images)可选。
func NewDisk(dir string) (*Engine, error) {
	if st, err := os.Stat(filepath.Join(dir, "vod", "layout.html")); err != nil || st.IsDir() {
		return nil, fmt.Errorf("主题目录无效(缺少 vod/layout.html): %s", dir)
	}
	e := &Engine{fsys: os.DirFS(dir), disk: true}
	fp, err := e.computeFingerprint()
	if err != nil {
		return nil, fmt.Errorf("计算主题指纹失败: %w", err)
	}
	e.fingerprint = fp
	e.buildTag = "theme-" + fp[:8]
	if err := e.load(); err != nil {
		return nil, err
	}
	return e, nil
}

// Fingerprint 返回当前主题指纹(仅磁盘模式有意义, 供 main 计算资源版本号)
func (e *Engine) Fingerprint() string {
	return e.fingerprint
}

// BuildTag 返回当前资源版本号(磁盘模式为 theme-指纹, 热重载后自动更新)
func (e *Engine) BuildTag() string {
	return e.currentBuildTag()
}

// SwitchTheme 运行时切换到新的磁盘主题目录(后台切换模板)。
// 切换失败时保留旧主题继续服务。
func (e *Engine) SwitchTheme(dir string) error {
	newFS := os.DirFS(dir)
	if st, err := fs.Stat(newFS, "vod/layout.html"); err != nil || st.IsDir() {
		return fmt.Errorf("主题目录无效(缺少 vod/layout.html): %s", dir)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	oldFS, oldDisk, oldFP, oldTag := e.fsys, e.disk, e.fingerprint, e.buildTag
	e.fsys = newFS
	e.disk = true
	fp, err := e.computeFingerprint()
	if err != nil {
		e.fsys, e.disk, e.fingerprint, e.buildTag = oldFS, oldDisk, oldFP, oldTag
		return fmt.Errorf("计算主题指纹失败: %w", err)
	}
	if err := e.load(); err != nil {
		e.fsys, e.disk, e.fingerprint, e.buildTag = oldFS, oldDisk, oldFP, oldTag
		return err
	}
	e.fingerprint = fp
	e.buildTag = "theme-" + fp[:8]
	return nil
}

// load 从 e.fsys 解析布局模板与全部页面模板
func (e *Engine) load() error {
	funcMap := template.FuncMap{
		"plainText": plainText,
		"fmtTime":   fmtTime,
		"picUrl":    picUrl,
		"slidePic":  slidePic,
		"safeHTML":  safeHTML,
		"add":       func(a, b int) int { return a + b },
		"sub":       func(a, b int) int { return a - b },
		"mul":       func(a, b int) int { return a * b },
		"seq":       seq,
		"firstN":    firstN,
		"splitStr":  splitStr,
		"hasPrefix": strings.HasPrefix,
		"contains":  strings.Contains,
		"now":       func() int { return time.Now().Year() },
		"buildTag":  func() string { return e.currentBuildTag() },
		"navIcon":   navIconFunc,
		"vodTime":   vodTime,
		"len":       lenFunc,
	}

	// 1. 解析基础布局(含 layout 模板 + 空 content/scripts 默认块)
	base, err := template.New("").Funcs(funcMap).ParseFS(e.fsys, "vod/layout.html")
	if err != nil {
		return fmt.Errorf("解析布局模板失败: %w", err)
	}

	// 2. 为每个页面克隆基础模板, 避免同名 define 互相覆盖
	pageFiles := []string{"home", "detail", "play", "list", "search", "actor"}
	pages := make(map[string]*template.Template, len(pageFiles))
	for _, name := range pageFiles {
		clone, err := base.Clone()
		if err != nil {
			return fmt.Errorf("克隆模板失败(%s): %w", name, err)
		}
		_, err = clone.ParseFS(e.fsys, "vod/"+name+".html")
		if err != nil {
			return fmt.Errorf("解析页面模板失败(%s): %w", name, err)
		}
		pages[name] = clone
	}

	e.pages = pages
	return nil
}

// computeFingerprint 计算主题目录指纹(全部文件 mtime+size 的 fnv 哈希)。
// 模板或静态资源任何文件修改后指纹变化, 用于触发热重载与浏览器缓存失效(?v=)。
func (e *Engine) computeFingerprint() (string, error) {
	h := fnv.New64a()
	err := fs.WalkDir(e.fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s|%d|%d;", path, info.ModTime().UnixNano(), info.Size())
		return nil
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum64()), nil
}

// currentBuildTag 返回当前版本号(加读锁)
func (e *Engine) currentBuildTag() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.buildTag
}

// maybeReload 磁盘模式下检测主题目录指纹变化, 变化则重新解析模板
func (e *Engine) maybeReload() {
	if !e.disk {
		return
	}
	fp, err := e.computeFingerprint()
	if err != nil || fp == e.fingerprint {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.load(); err != nil {
		slog.Warn("主题模板热重载失败, 继续使用旧模板", "err", err)
		return
	}
	e.fingerprint = fp
	e.buildTag = "theme-" + fp[:8]
	slog.Info("主题模板已热重载", "tag", e.buildTag)
}

// Render 渲染模板并返回 HTML
func (e *Engine) Render(c *gin.Context, name string, data interface{}) {
	// 注入通用数据
	ctx := makeContext(data, e.buildTag)
	e.RenderCtx(c, name, ctx)
}

// RenderCtx 使用预构建的 Context 渲染模板
func (e *Engine) RenderCtx(c *gin.Context, name string, ctx *Context) {
	// 磁盘模式: 检测模板文件变更并热重载
	e.maybeReload()

	// 填充引擎级字段
	if ctx.BuildTag == "" {
		ctx.BuildTag = e.currentBuildTag()
	}
	if ctx.Year == 0 {
		ctx.Year = time.Now().Year()
	}
	// 主题配置(站点信息/首页模块), 未显式指定时由引擎注入
	if ctx.ThemeCfg == nil && e.themeCfgFn != nil {
		ctx.ThemeCfg = e.themeCfgFn()
	}

	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	c.Header("Pragma", "no-cache")

	e.mu.RLock()
	tmpl, ok := e.pages[name]
	e.mu.RUnlock()
	if !ok {
		c.String(http.StatusInternalServerError, "模板不存在: %s", name)
		return
	}
	if err := tmpl.ExecuteTemplate(c.Writer, "layout", ctx); err != nil {
		c.String(http.StatusInternalServerError, "模板渲染错误: %v", err)
	}
}

// Context 传递给模板的通用上下文
type Context struct {
	Data     interface{} // 页面特定数据
	BuildTag string      // 资源版本号
	Year     int         // 当前年份(页脚版权)
	Title     string      // 页面标题
	IsHome    bool        // 是否首页(侧边栏高亮)
	NavTypes  interface{} // 导航分类(侧边栏)
	BodyClass string      // body/mxpro 额外 CSS 类名
	Extra     map[string]interface{} // 页面额外数据(侧边栏高亮等)
	ThemeCfg  interface{} // 主题配置(站点信息/首页模块, 由引擎自动注入)
}

func makeContext(data interface{}, buildTag string) *Context {
	return &Context{
		Data:     data,
		BuildTag: buildTag,
		Year:     time.Now().Year(),
		Title:    "首页",
	}
}

// ---------- 模板函数 ----------

// plainText 去除 HTML 标签并截断
func plainText(s string, max int) string {
	if s == "" {
		return ""
	}
	// 简单去标签
	result := make([]rune, 0, len(s))
	inTag := false
	for _, r := range s {
		if r == '<' {
			inTag = true
			continue
		}
		if r == '>' {
			inTag = false
			continue
		}
		if !inTag {
			result = append(result, r)
		}
	}
	t := string(result)
	// 替换 HTML 实体
	t = strings.ReplaceAll(t, "&nbsp;", " ")
	t = strings.TrimSpace(t)
	runes := []rune(t)
	if len(runes) > max {
		return string(runes[:max]) + "..."
	}
	return t
}

// fmtTime Unix 时间戳 → 可读日期
func fmtTime(ts int64) string {
	if ts == 0 {
		return ""
	}
	t := time.Unix(ts, 0)
	return t.Format("2006-01-02")
}

// picUrl 图片 URL 兜底(空图返回占位)
func picUrl(url string) string {
	if url == "" {
		return ""
	}
	return url
}

// slidePic 轮播图: 优先 vod_pic_slide, 回退 vod_pic
func slidePic(vod interface{}) string {
	// 通过 map 访问(模板传入 map[string]interface{})
	if m, ok := vod.(map[string]interface{}); ok {
		if s, _ := m["vod_pic_slide"].(string); s != "" {
			return s
		}
		if s, _ := m["vod_pic"].(string); s != "" {
			return s
		}
	}
	return ""
}

// safeHTML 输出不转义的 HTML(用于已清洗的内容)
func safeHTML(s string) template.HTML {
	return template.HTML(s)
}

// seq 生成 1..n 的整数切片
func seq(n int) []int {
	s := make([]int, n)
	for i := range s {
		s[i] = i + 1
	}
	return s
}

// firstN 取切片前 N 个元素
func firstN(items interface{}, n int) interface{} {
	// 简化处理: 在模板中用 range + 条件判断代替
	return items
}

// navIconFunc 根据分类名称返回对应的 iconfont 图标名(不含 icon- 前缀)
func navIconFunc(typeName string) string {
	switch {
	case strings.Contains(typeName, "电影"):
		return "dy-o"
	case strings.Contains(typeName, "电视剧") || strings.Contains(typeName, "剧集"):
		return "tv-o"
	case strings.Contains(typeName, "综艺"):
		return "zy-o"
	case strings.Contains(typeName, "动漫") || strings.Contains(typeName, "动画"):
		return "dm-o"
	default:
		return "jl-o"
	}
}

// splitStr 分割字符串
func splitStr(s, sep string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, sep)
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// vodTime Unix 时间戳 → 日期字符串
func vodTime(ts int64) string {
	if ts == 0 {
		return ""
	}
	return time.Unix(ts, 0).Format("2006-01-02")
}

// lenFunc 返回切片长度(模板中用于任意切片类型)
func lenFunc(v interface{}) int {
	if v == nil {
		return 0
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array {
		return rv.Len()
	}
	return 0
}
