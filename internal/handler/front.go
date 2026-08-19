package handler

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"iycms/internal/model"
	"iycms/internal/service"
)

// FrontHandler 前台 API
type FrontHandler struct {
	svc *service.FrontService
}

func NewFrontHandler(svc *service.FrontService) *FrontHandler {
	return &FrontHandler{svc: svc}
}

// Home 首页数据
func (h *FrontHandler) Home(c *gin.Context) {
	data, err := h.svc.GetHome()
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, data)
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

// Detail 视频详情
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

func intQuery(c *gin.Context, key string) int {
	v, _ := strconv.Atoi(c.Query(key))
	return v
}
