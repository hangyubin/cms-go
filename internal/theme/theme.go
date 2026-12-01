// Package theme 前台主题管理: 主题目录扫描、内置主题释放、当前主题选择与运行时切换。
//
// 主题目录约定: 程序运行目录下 templates/<主题名>/，包含 vod/ 页面模板与 css/js/vendor/images 静态资源。
// 首次启动时若默认主题不存在, 从编译内置(embed)释放到 templates/mxone。
// 当前主题优先级: 环境变量 IYCMS_TEMPLATE_DIR > config template_dir > templates/selected 状态文件(后台切换) > 自动检测 templates/mxone > 内置兜底。
package theme

import (
	"fmt"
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
	Slide  SlideCfg  `yaml:"slide" json:"slide"`   // 轮播幻灯
	Latest ModuleCfg `yaml:"latest" json:"latest"` // 最新更新
	Hot    HotCfg    `yaml:"hot" json:"hot"`       // 热门推荐
	Types  TypesCfg  `yaml:"types" json:"types"`   // 分类专区
}

// SlideCfg 轮播幻灯配置
type SlideCfg struct {
	Enable    bool   `yaml:"enable" json:"enable"`       // 模块开关
	Recommend int    `yaml:"recommend" json:"recommend"` // 推荐度门槛(0=不限, 默认9)
	MaxNum    int    `yaml:"max_num" json:"max_num"`     // 展示最大数量(默认9)
	Sort      string `yaml:"sort" json:"sort"`           // 排序: recommend/time/hits/score
	Order     string `yaml:"order" json:"order"`         // 顺序: desc/asc
}

// ModuleCfg 通用视频模块配置(最新)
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
	Recommend int    `yaml:"recommend" json:"recommend"` // 推荐度门槛(1-8, 只展示推荐度该值~8 的影片; 9 为 Hero 幻灯专用)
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
			Slide:  SlideCfg{Enable: true, Recommend: 9, MaxNum: 9, Sort: "recommend", Order: "desc"},
			Latest: ModuleCfg{Enable: true, Title: "最新更新", Count: 18},
			Hot:    HotCfg{Enable: true, Title: "热门推荐", Count: 18, Recommend: 1},
			Types:  TypesCfg{Enable: true, Count: 12, Sort: "time"},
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
	webFS        fs.FS  // 内置主题(embed, 兜底与释放源)

	mu      sync.RWMutex
	current string // 当前主题名
	engine  *render.Engine
	fs      *SwapFS

	cfgMu    sync.RWMutex
	cfgDir   string  // 当前主题目录(配置读写目标, 空=内置兜底模式)
	cfgCache *Config // 配置内存缓存(nil=未加载)
}

// New 创建主题管理器:
//   - 首次运行时将内置默认主题释放到 root/mxone(已存在则不覆盖, 保护用户修改)
//   - 按优先级确定当前主题并初始化渲染引擎
func New(root, configDir string, webFS fs.FS) (*Manager, error) {
	m := &Manager{
		root:         root,
		selectedFile: filepath.Join(root, "selected"),
		configDir:    configDir,
		webFS:        webFS,
		fs:           NewSwapFS(webFS),
	}

	// 1. 释放内置默认主题(首次安装)
	if err := m.extractBuiltin(); err != nil {
		slog.Warn("释放内置默认主题失败", "err", err)
	}

	// 2. 确定当前主题
	name, dir, err := m.resolveCurrent()
	if err != nil {
		return nil, err
	}

	// 3. 初始化渲染引擎
	if dir == "" {
		// 内置兜底(embed 模式)
		engine, err := render.New(webFS, "builtin")
		if err != nil {
			return nil, fmt.Errorf("内置模板初始化失败: %w", err)
		}
		// 内置模式无磁盘配置, 注入默认配置保证模板 ThemeCfg 永不为 nil
		engine.SetThemeCfgFn(func() interface{} { return m.GetConfig() })
		m.engine = engine
		m.current = "builtin"
		slog.Info("未找到外部主题, 使用编译内置模板")
		return m, nil
	}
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

// activate 激活主题: 切换渲染引擎与静态资源
func (m *Manager) activate(name, dir string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.engine == nil || m.current == "builtin" {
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
		"幻灯数量": c.Home.Slide.MaxNum, "最新数量": c.Home.Latest.Count,
		"热门数量": c.Home.Hot.Count, "分类数量": c.Home.Types.Count,
		"幻灯推荐度": c.Home.Slide.Recommend, "热门推荐度": c.Home.Hot.Recommend,
	} {
		if n < 0 || n > 100 {
			return fmt.Errorf("%s超出范围(0-100): %d", name, n)
		}
	}
	return nil
}

// resolveCurrent 按优先级确定当前主题: configDir > selected 状态文件 > templates/mxone > 内置兜底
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
	// 4. 内置兜底
	return "builtin", "", nil
}

// extractBuiltin 首次安装时将内置默认主题释放到 root/mxone(已存在则跳过, 不覆盖用户修改)
func (m *Manager) extractBuiltin() error {
	dest := filepath.Join(m.root, "mxone")
	if st, err := os.Stat(filepath.Join(dest, "vod", "layout.html")); err == nil && !st.IsDir() {
		return nil // 已存在, 跳过
	}
	if m.webFS == nil {
		return fmt.Errorf("内置主题不可用")
	}
	// 注意: vendor(第三方库 swiper/vue/hls/element-plus)不释放到主题目录。
	// 它随程序版本发布, 由编译内置 webFS 统一提供; 静态资源路由在主题目录缺失时
	// 自动回退内置, 因此无需在每个主题下维护一份相同副本(避免升级时双份不一致)。
	for _, sub := range []string{"vod", "css", "js", "images"} {
		// 内置中不存在的目录(如 images)直接跳过
		if st, e := fs.Stat(m.webFS, sub); e != nil || !st.IsDir() {
			continue
		}
		if err := extractDir(m.webFS, sub, filepath.Join(dest, sub)); err != nil {
			return fmt.Errorf("释放 %s 失败: %w", sub, err)
		}
	}
	// 写默认主题元信息
	meta := "# 主题元信息(可选, 供模板分发与识别使用)\nname: mxone\ntitle: MXONE 主题(默认)\nauthor: iycms-go\nversion: 1.0.0\ndescription: 基于 mxone pro 移植的默认前台主题, 深色/浅色双模式\n"
	if err := os.WriteFile(filepath.Join(dest, "theme.yaml"), []byte(meta), 0644); err != nil {
		return err
	}
	slog.Info("已释放内置默认主题", "dir", dest)
	return nil
}

// SyncBuiltin 将内置主题快照(embed web/)覆盖同步到当前主题目录(vod/css/js/vendor/images)。
// 用于升级程序后刷新服务器上的模板文件; 保留 theme.yaml 与 theme-config.yaml。
// 磁盘模式下渲染引擎按指纹热重载, 静态资源由 SwapFS 直接读磁盘, 同步后立即生效。
func (m *Manager) SyncBuiltin() error {
	m.cfgMu.RLock()
	dir := m.cfgDir
	m.cfgMu.RUnlock()
	if dir == "" {
		return fmt.Errorf("当前为内置兜底主题, 无磁盘目录可同步")
	}
	if m.webFS == nil {
		return fmt.Errorf("内置主题不可用")
	}
	// vendor 不同步到主题目录(理由同 extractBuiltin): 统一由内置提供, 避免双份维护与升级不一致。
	for _, sub := range []string{"vod", "css", "js", "images"} {
		if st, e := fs.Stat(m.webFS, sub); e != nil || !st.IsDir() {
			continue // 内置中不存在的目录(如 images)直接跳过
		}
		if err := extractDir(m.webFS, sub, filepath.Join(dir, sub)); err != nil {
			return fmt.Errorf("同步 %s 失败: %w", sub, err)
		}
	}
	// 清理历史版本遗留在模板目录的后台资源副本(新版后台只从程序内置加载)
	removeLegacyAdminAssets(dir)
	// 清理旧版本同步遗留的 vendor 副本, 强制回退到内置 vendor(与 extractBuiltin 保持一致)
	_ = os.RemoveAll(filepath.Join(dir, "vendor"))
	slog.Info("已同步内置模板到当前主题", "dir", dir)
	return nil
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

// extractDir 将 srcFS 下的目录递归释放到磁盘目录。
// 后台专属资源(css/admin.css 与 js/admin-*.js)不释放到主题目录: 它们随程序版本发布,
// 若在模板目录留下副本, 升级后会被静态资源路由优先命中, 导致后台界面停留在旧版。
func extractDir(srcFS fs.FS, sub, dest string) error {
	return fs.WalkDir(srcFS, sub, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && isAdminThemeAsset(path) {
			return nil // 跳过后台专属资源
		}
		rel, err := filepath.Rel(sub, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		data, err := fs.ReadFile(srcFS, path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0644)
	})
}

// isAdminThemeAsset 判断内置资源是否为后台专属文件(统一使用 / 分隔的 FS 路径)
func isAdminThemeAsset(path string) bool {
	if path == "css/admin.css" {
		return true
	}
	base := path[strings.LastIndex(path, "/")+1:]
	return strings.HasPrefix(path, "js/") && strings.HasPrefix(base, "admin-")
}
