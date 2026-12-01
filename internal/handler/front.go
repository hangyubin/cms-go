package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	qrcode "github.com/skip2/go-qrcode"

	"iycms/internal/model"
	"iycms/internal/render"
	"iycms/internal/service"
	"iycms/internal/theme"
)

// FrontHandler 前台 API
type FrontHandler struct {
	svc      *service.FrontService
	render   *render.Engine
	themeMgr *theme.Manager // 主题管理器(首页数据按当前主题配置查询)
}

func NewFrontHandler(svc *service.FrontService, r *render.Engine, mgr *theme.Manager) *FrontHandler {
	return &FrontHandler{svc: svc, render: r, themeMgr: mgr}
}

// homeCfg 当前主题的首页配置(JSON API 与 SSR 共用)
func (h *FrontHandler) homeCfg() *theme.Config {
	if h.themeMgr != nil {
		return h.themeMgr.GetConfig()
	}
	return nil // nil = 默认配置
}

// Home 首页数据(JSON API)
func (h *FrontHandler) Home(c *gin.Context) {
	data, err := h.svc.GetHome(h.homeCfg())
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, data)
}

// HomeHTML 首页(SSR 模板渲染)
func (h *FrontHandler) HomeHTML(c *gin.Context) {
	if h.render == nil {
		// 未配置模板引擎时回退到 JSON
		h.Home(c)
		return
	}
	home, err := h.svc.GetHome(h.homeCfg())
	if err != nil {
		Fail(c, err.Error())
		return
	}
	navTypes, err := h.svc.GetTypes()
	if err != nil {
		Fail(c, err.Error())
		return
	}
	ctx := &render.Context{
		Data:     home,
		BuildTag: "",
		Year:     0, // makeContext 会覆盖
		Title:    "首页",
		IsHome:   true,
		NavTypes: navTypes,
	}
	h.render.RenderCtx(c, "home", ctx)
}

// Types 分类列表
func (h *FrontHandler) Types(c *gin.Context) {
	data, err := h.svc.GetTypes()
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, data)
}

// List 视频列表
func (h *FrontHandler) List(c *gin.Context) {
	q := service.ListQuery{
		TypeID:   intQuery(c, "type_id"),
		ParentID: intQuery(c, "parent_id"),
		Page:     intQuery(c, "page"),
		PageSize: intQuery(c, "pagesize"),
		Sort:     c.Query("sort"),
		Class:    c.Query("class"),
		Year:     c.Query("year"),
		Area:     c.Query("area"),
		Lang:     c.Query("lang"),
		Letter:   c.Query("letter"),
	}
	pd, list, err := h.svc.ListVod(q)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	PageResult(c, pd, list)
}

// Detail 视频详情(JSON API)
func (h *FrontHandler) Detail(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		Fail(c, "参数错误")
		return
	}
	vod, groups, err := h.svc.Detail(id)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, gin.H{"vod": vod, "play_groups": groups, "relate": h.svc.Relate(id, vod.TypeID, 12)})
}

// htmlParam 解析 .html 后缀路由中的 ID。gin 将 ":id.html" 路由的整个路径段
// (如 "1001566.html") 作为参数值，需先去掉 .html 后缀再转数字。
func htmlParam(c *gin.Context) string {
	return strings.TrimSuffix(c.Param("id.html"), ".html")
}

// DetailHTML 详情页(SSR 模板渲染)
func (h *FrontHandler) DetailHTML(c *gin.Context) {
	if h.render == nil {
		c.Redirect(302, "/")
		return
	}
	id, err := strconv.Atoi(htmlParam(c))
	if err != nil {
		Fail(c, "参数错误")
		return
	}
	vod, groups, err := h.svc.Detail(id)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	// 视频所属分类被禁用、已删除或非视频模块时, 禁止通过直链访问详情页,
	// 与列表页(修复3)的拦截行为保持一致, 实时查库不依赖缓存。
	var t model.Type
	if err := h.svc.DB().Where("type_id = ? AND type_mid = 1 AND type_status = 1", vod.TypeID).First(&t).Error; err != nil {
		c.Redirect(302, "/")
		return
	}
	relate := h.svc.Relate(id, vod.TypeID, 12)
	navTypes, _ := h.svc.GetTypes()

	h.render.RenderCtx(c, "detail", &render.Context{
		Data:      gin.H{"Vod": vod, "Groups": groups, "Relate": relate},
		Title:     vod.VodName,
		BodyClass: "page detail view",
		NavTypes:  navTypes,
	})
}

// PlayHTML 播放页(SSR 模板渲染)
func (h *FrontHandler) PlayHTML(c *gin.Context) {
	if h.render == nil {
		c.Redirect(302, "/")
		return
	}
	id, err := strconv.Atoi(htmlParam(c))
	if err != nil || id <= 0 {
		Fail(c, "参数错误")
		return
	}
	vod, groups, err := h.svc.Detail(id)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	// 视频所属分类被禁用、已删除或非视频模块时禁止直链访问播放页,
	// 与列表页、详情页的拦截行为保持一致, 实时查库不依赖缓存。
	var t model.Type
	if err := h.svc.DB().Where("type_id = ? AND type_mid = 1 AND type_status = 1", vod.TypeID).First(&t).Error; err != nil {
		c.Redirect(302, "/")
		return
	}

	from, _ := strconv.Atoi(c.Query("from"))
	nid, _ := strconv.Atoi(c.Query("nid"))
	// 线路已按「是否配置启用播放器」过滤, 可能为空; 空时播放页展示提示, 不初始化播放器
	var currentGroup *model.PlayGroup
	var currentEp *model.PlayEp
	if len(groups) > 0 {
		if from < 0 || from >= len(groups) {
			from = 0
		}
		g := groups[from]
		if nid < 0 || nid >= len(g.URLs) {
			nid = 0
		}
		currentGroup = &g
		if len(g.URLs) > 0 {
			currentEp = &g.URLs[nid]
		}
	}

	playerCfg := h.svc.GetPlayerConfig()
	relate := h.svc.Relate(id, vod.TypeID, 12)
	navTypes, _ := h.svc.GetTypes()

	h.render.RenderCtx(c, "play", &render.Context{
		Data: gin.H{
			"Vod":          vod,
			"Groups":       groups,
			"From":         from,
			"Nid":          nid,
			"CurrentGroup": currentGroup,
			"CurrentEp":    currentEp,
			"PlayerConfig": playerCfg,
			"Relate":       relate,
		},
		Title:     vod.VodName + " - 播放",
		BodyClass: "page play player",
		NavTypes:  navTypes,
	})
}

// Search 搜索
func (h *FrontHandler) Search(c *gin.Context) {
	q := service.ListQuery{
		Page:     intQuery(c, "page"),
		PageSize: intQuery(c, "pagesize"),
	}
	pd, list, err := h.svc.Search(c.Query("wd"), q)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	PageResult(c, pd, list)
}

// Letters 字母列表
func (h *FrontHandler) Letters(c *gin.Context) {
	OK(c, h.svc.Letters())
}

// Years 年份列表
func (h *FrontHandler) Years(c *gin.Context) {
	OK(c, h.svc.Years())
}

// Filters 筛选选项(地区/语言)
func (h *FrontHandler) Filters(c *gin.Context) {
	OK(c, h.svc.Filters())
}

// PlayerConfig 播放器配置(公开读取, 供前台播放页使用)
func (h *FrontHandler) PlayerConfig(c *gin.Context) {
	OK(c, h.svc.GetPlayerConfig())
}

// Play 播放上报(记录日志含进度; 轻量接口, 不重复计播放量)
func (h *FrontHandler) Play(c *gin.Context) {
	id, err := strconv.Atoi(c.Query("id"))
	if err != nil || id <= 0 {
		Fail(c, "参数错误")
		return
	}
	var vod model.Vod
	if err := h.svc.DB().Model(&model.Vod{}).Select("vod_id, vod_name").First(&vod, id).Error; err != nil {
		Fail(c, "视频不存在")
		return
	}
	ep := c.Query("ep")
	if len(ep) > 100 { // 与 PlayLog.EpName 字段长度一致
		ep = ep[:100]
	}
	fromIdx := intQuery(c, "from")
	nid := intQuery(c, "nid")
	// 不阻塞响应
	go h.svc.AddPlayLog(vod.VodID, vod.VodName, c.ClientIP(), ep, fromIdx, nid)
	OK(c, gin.H{"ok": true})
}

// History 观看历史列表
func (h *FrontHandler) History(c *gin.Context) {
	limit := intQuery(c, "limit")
	items, err := h.svc.GetHistory(c.ClientIP(), limit)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, items)
}

// Progress 某视频播放进度(记忆播放)
func (h *FrontHandler) Progress(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		Fail(c, "参数错误")
		return
	}
	p := h.svc.GetProgress(c.ClientIP(), id)
	if p == nil {
		OK(c, gin.H{"found": false})
		return
	}
	OK(c, gin.H{"found": true, "from_idx": p.FromIdx, "nid": p.Nid, "ep_name": p.EpName})
}

// Actor 演员详情 + 参演作品
func (h *FrontHandler) Actor(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		Fail(c, "参数错误")
		return
	}
	actor, err := h.svc.ActorDetail(id)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	pd, vods, err := h.svc.ActorVods(actor.ActorName, intQuery(c, "page"), intQuery(c, "pagesize"))
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, gin.H{"actor": actor, "list": vods, "page": pd})
}

// SearchHot 搜索热词
func (h *FrontHandler) SearchHot(c *gin.Context) {
	OK(c, h.svc.SearchHot(intQuery(c, "limit")))
}

// ListHTML 分类列表页(SSR)
func (h *FrontHandler) ListHTML(c *gin.Context) {
	if h.render == nil {
		c.Redirect(302, "/")
		return
	}
	typeID, _ := strconv.Atoi(htmlParam(c))
	page, _ := strconv.Atoi(c.Query("page"))
	if page <= 0 {
		page = 1
	}

	// 查找分类信息
	var typeName, sort string
	var parentID, resolvedTypeID int
	var children []model.Type
	sort = c.Query("sort")

	if typeID > 0 {
		var t model.Type
		if err := h.svc.DB().First(&t, typeID).Error; err == nil {
			// 禁用分类不允许通过直链访问, 与前台导航隐藏的行为保持一致
			if t.TypeStatus == 0 {
				c.Redirect(302, "/")
				return
			}
			typeName = t.TypeName
			if t.TypePid != 0 {
				parentID = t.TypePid
				resolvedTypeID = typeID
			} else {
				parentID = typeID
				resolvedTypeID = typeID
				h.svc.DB().Where("type_pid = ? AND type_status = 1", typeID).
					Order("type_sort ASC").Find(&children)
			}
		}
	}
	if typeName == "" {
		typeName = "全部影片"
	}

	q := service.ListQuery{
		TypeID: resolvedTypeID,
		Page:   page,
		Sort:   sort,
	}
	if q.PageSize <= 0 {
		q.PageSize = 20
	}
	pd, list, _ := h.svc.ListVod(q)

	// 生成页码数组
	pageNums := buildPageNums(pd.Page, pd.PageCount)

	navTypes, _ := h.svc.GetTypes()
	h.render.RenderCtx(c, "list", &render.Context{
		Data: gin.H{
			"TypeID":   resolvedTypeID,
			"ParentID": parentID,
			"TypeName": typeName,
			"Children": children,
			"Sort":     sort,
			"List":     list,
			"Page":     pd.Page,
			"PageCount": pd.PageCount,
			"Total":    pd.Total,
			"PageNums": pageNums,
		},
		Title:     typeName + " - 影片列表",
		BodyClass: "page list",
		NavTypes:  navTypes,
		Extra:     map[string]interface{}{"typeID": parentID},
	})
}

// SearchHTML 搜索页(SSR)
func (h *FrontHandler) SearchHTML(c *gin.Context) {
	if h.render == nil {
		c.Redirect(302, "/")
		return
	}
	wd := c.Query("wd")
	page, _ := strconv.Atoi(c.Query("page"))
	if page <= 0 {
		page = 1
	}

	q := service.ListQuery{Page: page, PageSize: 20}
	pd, list, err := h.svc.Search(wd, q)
	if err != nil {
		// 搜索失败时显示空结果
		pd = &service.PageData{Page: 1, PageCount: 1}
		list = nil
	}

	pageNums := buildPageNums(pd.Page, pd.PageCount)
	navTypes, _ := h.svc.GetTypes()
	h.render.RenderCtx(c, "search", &render.Context{
		Data: gin.H{
			"Keyword":   wd,
			"List":      list,
			"Total":     pd.Total,
			"Page":      pd.Page,
			"PageCount": pd.PageCount,
			"PageNums":  pageNums,
		},
		Title:     "搜索: " + wd,
		BodyClass: "page list",
		NavTypes:  navTypes,
	})
}

// ActorHTML 演员页(SSR)
func (h *FrontHandler) ActorHTML(c *gin.Context) {
	if h.render == nil {
		c.Redirect(302, "/")
		return
	}
	id, err := strconv.Atoi(htmlParam(c))
	if err != nil || id <= 0 {
		Fail(c, "参数错误")
		return
	}
	actor, err := h.svc.ActorDetail(id)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	_, vods, _ := h.svc.ActorVods(actor.ActorName, 1, 48)
	navTypes, _ := h.svc.GetTypes()
	h.render.RenderCtx(c, "actor", &render.Context{
		Data: gin.H{
			"Actor": actor,
			"Vods":  vods,
		},
		Title:     actor.ActorName + " - 演员资料",
		BodyClass: "page detail",
		NavTypes:  navTypes,
	})
}

// buildPageNums 生成页码数组(最多显示 7 个)
func buildPageNums(current, total int) []int {
	if total <= 0 {
		return []int{1}
	}
	if total <= 7 {
		nums := make([]int, total)
		for i := range nums {
			nums[i] = i + 1
		}
		return nums
	}
	start := current - 3
	if start < 1 {
		start = 1
	}
	end := start + 6
	if end > total {
		end = total
		start = end - 6
		if start < 1 {
			start = 1
		}
	}
	nums := make([]int, 0, end-start+1)
	for i := start; i <= end; i++ {
		nums = append(nums, i)
	}
	return nums
}

// Sitemap 站点地图(XML)
func (h *FrontHandler) Sitemap(c *gin.Context) {
	baseURL := c.Query("base") // 可选, 默认取请求 host
	if baseURL == "" {
		scheme := "http"
		if c.Request.TLS != nil {
			scheme = "https"
		}
		baseURL = scheme + "://" + c.Request.Host
	}
	urls := h.svc.SitemapURLs(baseURL, 5000)
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")
	for _, u := range urls {
		b.WriteString("  <url>\n")
		b.WriteString("    <loc>" + xmlEscape(u.Loc) + "</loc>\n")
		b.WriteString("    <lastmod>" + u.Lastmod + "</lastmod>\n")
		b.WriteString("  </url>\n")
	}
	b.WriteString(`</urlset>`)
	c.Header("Content-Type", "application/xml; charset=utf-8")
	c.String(200, b.String())
}

// xmlEscape 转义 XML 特殊字符
func xmlEscape(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, "\"", "&quot;")
	s = strings.ReplaceAll(s, "'", "&apos;")
	return s
}

// Qrcode 生成二维码 PNG(前台播放页"手机看"功能, 公开接口)
func (h *FrontHandler) Qrcode(c *gin.Context) {
	text := c.Query("text")
	if text == "" || len(text) > 2048 {
		c.Status(http.StatusBadRequest)
		return
	}
	png, err := qrcode.Encode(text, qrcode.Medium, 256)
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Header("Content-Type", "image/png")
	c.Header("Cache-Control", "public, max-age=3600")
	c.Writer.Write(png)
}

func intQuery(c *gin.Context, key string) int {
	v, _ := strconv.Atoi(c.Query(key))
	return v
}
