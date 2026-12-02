// Package theme 前台主题管理: 主题目录扫描、当前主题选择与运行时切换。
//
// 主题目录约定: 程序运行目录下 templates/<主题名>/，包含 vod/ 页面模板与 css/js/images 静态资源。
// 程序不再内置前台主题, 启动时仅从 templates/ 扫描已解压的主题; 无可用主题时启动失败并提示解压路径。
// 当前主题优先级: 环境变量 IYCMS_TEMPLATE_DIR > config template_dir > templates/selected 状态文件(后台切换) > templates/mxone > 任意有效主题。
package theme

import (
	"archive/zip"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"gopkg.in/yaml.v3"

	"iycms/internal/cache"
	"iycms/internal/render"
)

// Meta 主题元信息(theme.yaml)
type Meta struct {
	Name        string `yaml:"name"`
	Title       string `yaml:"title"`
	Author      string `yaml:"author"`
	Version     string `yaml:"version"`
	Description string `yaml:"description"`
}

// Config 主题配置(theme-config.yaml): 后台可视化编辑, 保存到主题目录, 前台模板实时生效。
// 缺失的字段在解析时保留默认值, 保证旧配置文件向后兼容。
type Config struct {
	Site SiteConfig `yaml:"site" json:"site"` // 站点信息(logo/标题/页脚)
	Home HomeConfig `yaml:"home" json:"home"` // 首页模块(幻灯/最新/热门/分类)
}

// SiteConfig 站点信息配置
type SiteConfig struct {
	Title             string `yaml:"title" json:"title"`                           // 站点标题(浏览器标题与文字logo)
	LogoLight         string `yaml:"logo_light" json:"logo_light"`                 // 浅色logo图片URL(空则用文字logo)
	LogoDark          string `yaml:"logo_dark" json:"logo_dark"`                   // 深色logo图片URL
	Favicon           string `yaml:"favicon" json:"favicon"`                       // 网页图标URL
	SearchPlaceholder string `yaml:"search_placeholder" json:"search_placeholder"` // 搜索框提示文字
	FooterText        string `yaml:"footer_text" json:"footer_text"`               // 底部声明(空则显示默认版权)
}

// HomeConfig 首页模块配置
type HomeConfig struct {
	Slide SlideCfg `yaml:"slide" json:"slide"` // 轮播幻灯
	Hot   HotCfg   `yaml:"hot" json:"hot"`     // 热门推荐
	Types TypesCfg `yaml:"types" json:"types"` // 分类专区
}

// SlideCfg 轮播幻灯配置
type SlideCfg struct {
	Enable    bool   `yaml:"enable" json:"enable"`       // 模块开关
	Recommend int    `yaml:"recommend" json:"recommend"` // 推荐度门槛(0=不限, 默认9)
	MaxNum    int    `yaml:"max_num" json:"max_num"`     // 展示最大数量(默认9)
	Sort      string `yaml:"sort" json:"sort"`           // 排序: recommend/time/hits/score
	Order     string `yaml:"order" json:"order"`         // 顺序: desc/asc
}

// ModuleCfg 通用视频模块配置(已废弃, 保留兼容旧配置文件解析)
type ModuleCfg struct {
	Enable bool   `yaml:"enable" json:"enable"` // 模块开关
	Title  string `yaml:"title" json:"title"`   // 模块标题
	Count  int    `yaml:"count" json:"count"`   // 展示数量(0=默认18)
}

// HotCfg 热门推荐配置
type HotCfg struct {
	Enable    bool   `yaml:"enable" json:"enable"`       // 模块开关
	Title     string `yaml:"title" json:"title"`         // 模块标题
	Count     int    `yaml:"count" json:"count"`         // 展示数量(0=默认18)
	Recommend int    `yaml:"recommend" json:"recommend"` // 推荐度(精确匹配: 只展示 vod_recommend = 该值的影片)
}

// TypesCfg 分类专区配置
type TypesCfg struct {
	Enable bool   `yaml:"enable" json:"enable"` // 模块开关
	Count  int    `yaml:"count" json:"count"`   // 每分类展示数量(0=默认12)
	Sort   string `yaml:"sort" json:"sort"`     // 排序: time/hits/score
}

// DefaultConfig 返回默认主题配置(与模板硬编码行为保持一致)
func DefaultConfig() *Config {
	return &Config{
		Site: SiteConfig{
			Title:             "影视Go",
			SearchPlaceholder: "搜索影片 / 演员 / 导演",
		},
		Home: HomeConfig{
			Slide: SlideCfg{Enable: true, Recommend: 9, MaxNum: 9, Sort: "recommend", Order: "desc"},
			Hot:   HotCfg{Enable: true, Title: "热门推荐", Count: 18, Recommend: 1},
			Types: TypesCfg{Enable: true, Count: 12, Sort: "time"},
		},
	}
}

// Info 主题列表项
type Info struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Author      string `json:"author"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Current     bool   `json:"current"`
}

// SwapFS 可动态替换底层文件系统的 fs.FS(用于主题静态资源热切换)
type SwapFS struct {
	cur atomic.Pointer[fs.FS]
}

// NewSwapFS 创建初始底层为 f 的可变文件系统
func NewSwapFS(f fs.FS) *SwapFS {
	s := &SwapFS{}
	s.Set(f)
	return s
}

// Open 从当前底层文件系统打开文件
func (s *SwapFS) Open(name string) (fs.File, error) {
	return (*s.cur.Load()).Open(name)
}

// Set 原子替换底层文件系统
func (s *SwapFS) Set(f fs.FS) {
	s.cur.Store(&f)
}

// Manager 主题管理器
type Manager struct {
	root         string // 主题根目录(默认 templates/)
	selectedFile string // 状态文件(记录后台选择的主题名)
	configDir    string // 显式配置的主题目录(env/config.yaml), 优先级最高

	mu      sync.RWMutex
	current string // 当前主题名
	engine  *render.Engine
	fs      *SwapFS

	cfgMu    sync.RWMutex
	cfgDir   string  // 当前主题目录(配置读写目标)
	cfgCache *Config // 配置内存缓存(nil=未加载)
}

// New 创建主题管理器:
//   - 扫描 templates/ 确定当前主题(程序不再内置/释放前台主题)
//   - 按优先级确定当前主题并初始化渲染引擎
//   - templates/ 下无有效主题时返回错误, 提示主题解压路径
func New(root, configDir string) (*Manager, error) {
	m := &Manager{
		root:         root,
		selectedFile: filepath.Join(root, "selected"),
		configDir:    configDir,
		fs:           NewSwapFS(os.DirFS(root)),
	}

	// 1. 确定当前主题
	name, dir, err := m.resolveCurrent()
	if err != nil {
		return nil, err
	}

	// 2. 初始化渲染引擎
	if err := m.activate(name, dir); err != nil {
		return nil, err
	}
	return m, nil
}

// Engine 返回渲染引擎(供 router 注入 handler)
func (m *Manager) Engine() *render.Engine {
	return m.engine
}

// FS 返回静态资源文件系统(可动态切换, 供 http.FileServer 包装)
func (m *Manager) FS() *SwapFS {
	return m.fs
}

// BuildTag 返回当前资源版本号(热重载/切换后自动变化)
func (m *Manager) BuildTag() string {
	if m.engine == nil {
		return "dev"
	}
	return m.engine.BuildTag()
}

// Current 返回当前主题名
func (m *Manager) Current() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.current
}

// List 扫描主题目录, 返回全部有效主题(含当前标记)
func (m *Manager) List() []Info {
	m.mu.RLock()
	cur := m.current
	m.mu.RUnlock()

	entries, err := os.ReadDir(m.root)
	if err != nil {
		return nil
	}
	list := make([]Info, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(m.root, e.Name())
		if st, err := os.Stat(filepath.Join(dir, "vod", "layout.html")); err != nil || st.IsDir() {
			continue // 不是有效主题目录
		}
		info := Info{Name: e.Name(), Title: e.Name(), Current: e.Name() == cur}
		if data, err := os.ReadFile(filepath.Join(dir, "theme.yaml")); err == nil {
			var meta Meta
			if yaml.Unmarshal(data, &meta) == nil && meta.Name != "" {
				if meta.Title != "" {
					info.Title = meta.Title
				}
				info.Author = meta.Author
				info.Version = meta.Version
				info.Description = meta.Description
			}
		}
		list = append(list, info)
	}
	return list
}

// Switch 切换到指定主题(运行时生效, 无需重启), 并持久化到状态文件
func (m *Manager) Switch(name string) error {
	// 校验主题名不含路径分隔符, 防止目录穿越
	if name == "" || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return fmt.Errorf("非法主题名: %s", name)
	}
	dir := filepath.Join(m.root, name)
	if st, err := os.Stat(filepath.Join(dir, "vod", "layout.html")); err != nil || st.IsDir() {
		return fmt.Errorf("主题不存在或无效: %s", name)
	}
	if err := m.activate(name, dir); err != nil {
		return err
	}
	// 持久化选择(忽略写入失败, 仅本次会话生效)
	if err := os.WriteFile(m.selectedFile, []byte(name), 0644); err != nil {
		slog.Warn("写入主题状态文件失败(仅本次会话生效)", "err", err)
	}
	return nil
}

// InstallTheme 上传主题 zip 包并解压到 templates/ 目录。
// zip 内可以有一层嵌套目录(如 mytheme/vod/...), 也可以直接是 vod/... 结构。
// 返回安装后的主题名。
func (m *Manager) InstallTheme(reader io.ReaderAt, size int64) (string, error) {
	zr, err := zip.NewReader(reader, size)
	if err != nil {
		return "", fmt.Errorf("无效的 zip 文件: %w", err)
	}

	// 检测主题根目录: zip 内必须有一层主题目录(如 mytheme/vod/layout.html)
	themeRoot := detectZipThemeRoot(zr)
	if themeRoot == "" {
		return "", fmt.Errorf("zip 中未找到 <主题名>/vod/layout.html, 请将主题文件放在单独的目录后再压缩")
	}
	themeName := themeRoot
	// 安全检查
	if strings.ContainsAny(themeName, `/\`) || themeName == ".." {
		return "", fmt.Errorf("非法主题名: %s", themeName)
	}

	destDir := filepath.Join(m.root, themeName)

	// 如果目标已存在, 先备份再覆盖(备份目录以 . 开头, 不会出现在主题列表中)
	if _, err := os.Stat(destDir); err == nil {
		backup := filepath.Join(m.root, "."+themeName+".bak")
		_ = os.RemoveAll(backup)
		if err := os.Rename(destDir, backup); err != nil {
			return "", fmt.Errorf("备份旧主题失败: %w", err)
		}
		slog.Info("旧主题已备份", "dir", backup)
	}

	// 解压
	count := 0
	prefix := themeRoot + "/"
	for _, f := range zr.File {
		// 路径安全检查: 禁止目录穿越
		if strings.Contains(f.Name, "..") {
			continue
		}
		// 只解压主题根目录下的文件
		if !strings.HasPrefix(f.Name, prefix) {
			continue
		}
		// 计算相对路径(保留 css/js/theme.yaml/vod 等子目录结构)
		rel := strings.TrimPrefix(f.Name, prefix)
		if rel == "" {
			continue
		}
		target := filepath.Join(destDir, rel)
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(target, 0755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return "", fmt.Errorf("创建目录失败: %w", err)
		}
		if err := extractZipFile(f, target); err != nil {
			return "", fmt.Errorf("解压 %s 失败: %w", rel, err)
		}
		count++
	}

	if count == 0 {
		return "", fmt.Errorf("zip 中没有有效文件")
	}
	slog.Info("主题安装完成", "name", themeName, "files", count, "dir", destDir)
	return themeName, nil
}

// detectZipThemeRoot 检测 zip 文件中包含 vod/layout.html 的根路径前缀。
// 返回形如 "mytheme/vod" 或 "vod" 的路径。
func detectZipThemeRoot(zr *zip.Reader) string {
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		// 匹配 <主题名>/vod/layout.html, 返回主题目录名
		if strings.HasSuffix(f.Name, "/vod/layout.html") {
			return strings.TrimSuffix(f.Name, "/vod/layout.html")
		}
	}
	return ""
}

// extractZipFile 解压单个 zip 文件到目标路径
func extractZipFile(f *zip.File, target string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	w, err := os.Create(target)
	if err != nil {
		return err
	}
	defer w.Close()
	_, err = io.Copy(w, rc)
	return err
}

// activate 激活主题: 切换渲染引擎与静态资源
func (m *Manager) activate(name, dir string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.engine == nil {
		engine, err := render.NewDisk(dir)
		if err != nil {
			return fmt.Errorf("加载主题 %s 失败: %w", name, err)
		}
		m.engine = engine
	} else if err := m.engine.SwitchTheme(dir); err != nil {
		return fmt.Errorf("切换主题 %s 失败: %w", name, err)
	}
	// 渲染引擎自动注入主题配置(站点信息/首页模块)
	m.engine.SetThemeCfgFn(func() interface{} { return m.GetConfig() })
	m.fs.Set(os.DirFS(dir))
	m.current = name

	// 清理历史版本遗留在主题目录的后台资源副本(后台资源只从程序内置加载)
	removeLegacyAdminAssets(dir)

	// 主题目录变更, 配置缓存与读写目标随之更新
	m.cfgMu.Lock()
	m.cfgDir = dir
	m.cfgCache = nil
	m.cfgMu.Unlock()

	slog.Info("已切换主题", "theme", name, "tag", m.engine.BuildTag())
	return nil
}

// GetConfig 读取当前主题配置(theme-config.yaml)。
// 文件不存在或解析失败时返回默认配置; 首次读取后内存缓存, 保存时更新。
func (m *Manager) GetConfig() *Config {
	m.cfgMu.RLock()
	cached := m.cfgCache
	dir := m.cfgDir
	m.cfgMu.RUnlock()
	if cached != nil {
		return cached
	}

	m.cfgMu.Lock()
	defer m.cfgMu.Unlock()
	if m.cfgCache != nil {
		return m.cfgCache
	}
	cfg := DefaultConfig()
	if dir != "" {
		if data, err := os.ReadFile(filepath.Join(dir, "theme-config.yaml")); err == nil {
			// 解析到默认值之上, 未出现的字段保留默认值
			if err := yaml.Unmarshal(data, cfg); err != nil {
				slog.Warn("主题配置文件解析失败, 使用默认配置", "err", err)
			}
		}
	}
	m.cfgCache = cfg
	return cfg
}

// SaveConfig 保存当前主题配置(写入 theme-config.yaml, 立即生效)。
// 内置兜底模式(无磁盘主题目录)不支持保存。
func (m *Manager) SaveConfig(cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("配置不能为空")
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	m.cfgMu.RLock()
	dir := m.cfgDir
	m.cfgMu.RUnlock()
	if dir == "" {
		return fmt.Errorf("当前为内置兜底主题, 无磁盘目录可保存配置")
	}

	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("序列化配置失败: %w", err)
	}
	path := filepath.Join(dir, "theme-config.yaml")
	// 先写临时文件再原子替换, 避免写一半被前台读到
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return fmt.Errorf("写入配置失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("保存配置失败: %w", err)
	}

	// 更新内存缓存, 并清首页数据缓存(排序/数量可能变化)
	m.cfgMu.Lock()
	m.cfgCache = cfg
	m.cfgMu.Unlock()
	cache.Default.InvalidateHome()
	slog.Info("已保存主题配置", "dir", dir)
	return nil
}

// Validate 校验配置合法性(排序字段白名单, 数量范围), 防止注入与异常值
func (c *Config) Validate() error {
	// 排序字段白名单(直接拼接 SQL ORDER BY, 必须严格校验)
	validSort := map[string]bool{"recommend": true, "time": true, "hits": true, "score": true, "": true}
	if !validSort[c.Home.Slide.Sort] {
		return fmt.Errorf("幻灯排序字段非法: %s", c.Home.Slide.Sort)
	}
	if !validSort[c.Home.Types.Sort] {
		return fmt.Errorf("分类排序字段非法: %s", c.Home.Types.Sort)
	}
	if c.Home.Slide.Order != "asc" && c.Home.Slide.Order != "desc" && c.Home.Slide.Order != "" {
		return fmt.Errorf("幻灯排序方向非法: %s", c.Home.Slide.Order)
	}
	// 数量范围 0-100(0=使用默认值)
	for name, n := range map[string]int{
		"幻灯数量": c.Home.Slide.MaxNum,
		"热门数量": c.Home.Hot.Count, "分类数量": c.Home.Types.Count,
		"幻灯推荐度": c.Home.Slide.Recommend, "热门推荐度": c.Home.Hot.Recommend,
	} {
		if n < 0 || n > 100 {
			return fmt.Errorf("%s超出范围(0-100): %d", name, n)
		}
	}
	return nil
}

// resolveCurrent 按优先级确定当前主题: configDir > selected 状态文件 > templates/mxone > 任意有效主题
func (m *Manager) resolveCurrent() (name, dir string, err error) {
	// 1. 显式配置(env/config.yaml)
	if m.configDir != "" {
		if st, e := os.Stat(filepath.Join(m.configDir, "vod", "layout.html")); e == nil && !st.IsDir() {
			return filepath.Base(m.configDir), m.configDir, nil
		}
		slog.Warn("配置的主题目录无效, 尝试其他来源", "dir", m.configDir)
	}
	// 2. 后台选择的状态文件
	if data, e := os.ReadFile(m.selectedFile); e == nil {
		n := strings.TrimSpace(string(data))
		d := filepath.Join(m.root, n)
		if n != "" && !strings.ContainsAny(n, `/\`) {
			if st, e2 := os.Stat(filepath.Join(d, "vod", "layout.html")); e2 == nil && !st.IsDir() {
				return n, d, nil
			}
		}
	}
	// 3. 默认主题目录
	d := filepath.Join(m.root, "mxone")
	if st, e := os.Stat(filepath.Join(d, "vod", "layout.html")); e == nil && !st.IsDir() {
		return "mxone", d, nil
	}
	// 4. 任意有效主题(按目录名排序取第一个)
	entries, e := os.ReadDir(m.root)
	if e == nil {
		for _, ent := range entries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			td := filepath.Join(m.root, ent.Name())
			if st, e2 := os.Stat(filepath.Join(td, "vod", "layout.html")); e2 == nil && !st.IsDir() {
				return ent.Name(), td, nil
			}
		}
	}
	// 5. 无可用主题: 程序不再内置主题, 明确提示解压路径
	return "", "", fmt.Errorf("未找到可用主题, 请将主题文件解压到 %s/<主题名>/ (需包含 vod/layout.html)", m.root)
}

// removeLegacyAdminAssets 删除模板目录中残留的后台专属资源副本, 避免升级后占用磁盘与误用
func removeLegacyAdminAssets(dir string) {
	_ = os.Remove(filepath.Join(dir, "css", "admin.css"))
	if entries, err := os.ReadDir(filepath.Join(dir, "js")); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasPrefix(e.Name(), "admin-") {
				_ = os.Remove(filepath.Join(dir, "js", e.Name()))
			}
		}
	}
}
