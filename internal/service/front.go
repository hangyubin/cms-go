package service

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"iycms/internal/cache"
	"iycms/internal/model"
	"iycms/internal/theme"
)

// PublicError 标记可安全暴露给前台访客的错误消息。
// handler 对前台公开接口使用 FailErr: 命中 PublicError 时展示其消息,
// 其余(数据库/内部)错误记录日志并返回通用提示, 避免泄露表名/SQL 等内部细节。
type PublicError struct {
	Msg string
}

func (e *PublicError) Error() string { return e.Msg }

// NewPublic 构造一条可公开的错误消息
func NewPublic(msg string) error { return &PublicError{Msg: msg} }

// FrontService 前台业务服务
type FrontService struct {
	db    *gorm.DB
	cache *cache.Cache
}

func NewFrontService(db *gorm.DB) *FrontService {
	return &FrontService{db: db, cache: cache.Default}
}

// TypeAccessible 判断视频分类是否可访问(存在 / 视频模块 / 已启用)。
// 用于详情/播放页直链防护, 实时查库不走缓存, 与列表页拦截语义一致。
func (s *FrontService) TypeAccessible(typeID int) bool {
	if typeID <= 0 {
		return false
	}
	var t model.Type
	return s.db.Where("type_id = ? AND type_mid = 1 AND type_status = 1", typeID).First(&t).Error == nil
}

// GetVodBrief 取视频简要信息(仅 id/名称), 用于播放上报等轻量场景
func (s *FrontService) GetVodBrief(id int) (*model.Vod, error) {
	var vod model.Vod
	if err := s.db.Model(&model.Vod{}).Select("vod_id, vod_name").First(&vod, id).Error; err != nil {
		return nil, err
	}
	return &vod, nil
}

// TypePageMeta 列表页分类元信息(供 SSR 渲染, 避免 handler 直连 DB)
type TypePageMeta struct {
	TypeName       string
	ParentID       int
	ResolvedTypeID int
	Children       []model.Type
	Disabled       bool // 分类被禁用(handler 应重定向到首页); 分类不存在时按"全部影片"展示
}

// GetTypePageMeta 解析列表页所需的分类信息: 名称 / 父子归属 / 启用子分类。
func (s *FrontService) GetTypePageMeta(typeID int) TypePageMeta {
	meta := TypePageMeta{TypeName: "全部影片"}
	if typeID <= 0 {
		return meta
	}
	var t model.Type
	if err := s.db.First(&t, typeID).Error; err != nil {
		return meta // 分类不存在: 保持原行为, 按"全部影片"展示不重定向
	}
	// 禁用分类不允许通过直链访问, 与前台导航隐藏的行为保持一致
	if t.TypeStatus == 0 {
		meta.Disabled = true
		return meta
	}
	meta.TypeName = t.TypeName
	if t.TypePid != 0 {
		meta.ParentID = t.TypePid
		meta.ResolvedTypeID = typeID
	} else {
		meta.ParentID = typeID
		meta.ResolvedTypeID = typeID
		s.db.Where("type_pid = ? AND type_status = 1", typeID).
			Order("type_sort ASC").Find(&meta.Children)
	}
	return meta
}

// PlayerConfig 前台播放器配置(公开读取)
type PlayerConfig struct {
	JxURL    string `json:"jx_url"`    // 兜底解析接口地址
	JxEnable bool   `json:"jx_enable"` // 是否启用兜底解析
	AutoNext bool   `json:"auto_next"` // 默认自动连播
	Preload  string `json:"preload"`   // 预加载策略
}

// GetPlayerConfig 读取播放器相关设置
func (s *FrontService) GetPlayerConfig() *PlayerConfig {
	var rows []model.SiteSetting
	s.db.Where("skey IN ?", []string{
		"player_jx_url", "player_jx_enable", "player_autonext", "player_preload",
	}).Find(&rows)
	m := map[string]string{}
	for _, r := range rows {
		m[r.SKey] = r.SValue
	}
	cfg := &PlayerConfig{
		JxURL:    m["player_jx_url"],
		JxEnable: m["player_jx_enable"] != "0",
		AutoNext: m["player_autonext"] != "0",
		Preload:  m["player_preload"],
	}
	if cfg.JxURL == "" {
		cfg.JxURL = "https://jx.xmflv.com/?url="
	}
	if cfg.Preload == "" {
		cfg.Preload = "auto"
	}
	return cfg
}

// PageData 分页数据
type PageData struct {
	Page      int   `json:"page"`
	PageCount int   `json:"pagecount"`
	Total     int64 `json:"total"`
	PageSize  int   `json:"pagesize"`
}

// buildPageData 构造分页数据(统一工具函数, 避免重复计算)
func buildPageData(page, pageSize int, total int64) *PageData {
	pageCount := int((total + int64(pageSize) - 1) / int64(pageSize))
	if pageCount == 0 {
		pageCount = 1
	}
	return &PageData{Page: page, PageCount: pageCount, Total: total, PageSize: pageSize}
}

// HomeData 首页数据
type HomeData struct {
	Types []TypeItem `json:"types"`
	Slides []model.Vod `json:"slides"`
	Latest []model.Vod `json:"latest"`
	Hot    []model.Vod `json:"hot"`
}

type TypeItem struct {
	model.Type
	Children []model.Type `json:"children"`
	Vods     []model.Vod  `json:"vods,omitempty"`
}

// GetHome 首页: 按主题配置查询(幻灯/最新/热门/分类专区)。
// cfg 为 nil 时使用默认配置; 配置变化后由 SaveConfig 主动清缓存, 下次请求重建。
func (s *FrontService) GetHome(cfg *theme.Config) (*HomeData, error) {
	if cfg == nil {
		cfg = theme.DefaultConfig()
	}
	if v, ok := s.cache.Get(cache.KeyHome); ok {
		if home, ok := v.(*HomeData); ok {
			return home, nil
		}
		// 缓存类型异常时删除并重新构建, 避免断言失败 panic
		s.cache.InvalidateHome()
	}
	home := &HomeData{}

	// ---- 分类专区 -------
	if cfg.Home.Types.Enable {
		var parents []model.Type
		if err := s.db.Where("type_mid = ? AND type_pid = 0 AND type_status = 1", 1).
			Order("type_sort ASC").Find(&parents).Error; err != nil {
			return nil, err
		}
		// 批量加载全部子分类(1 条 SQL 代替 N 条)
		parentIDs := make([]int, 0, len(parents))
		for _, p := range parents {
			parentIDs = append(parentIDs, p.TypeID)
		}
		allChildren := map[int][]model.Type{}
		if len(parentIDs) > 0 {
			var children []model.Type
			s.db.Where("type_pid IN ? AND type_status = 1", parentIDs).
				Order("type_sort ASC").Find(&children)
			for _, c := range children {
				allChildren[c.TypePid] = append(allChildren[c.TypePid], c)
			}
		}
		// 预加载 type_id -> 子分类 IDs 映射(避免 TypeAndChildren 逐条查询)
		typeChildIDs := map[int][]int{}
		for _, p := range parents {
			ids := []int{p.TypeID}
			for _, c := range allChildren[p.TypeID] {
				ids = append(ids, c.TypeID)
			}
			typeChildIDs[p.TypeID] = ids
		}
		sortSQL := typesSortSQL(cfg.Home.Types.Sort)
		limit := cfg.Home.Types.Count
		if limit <= 0 {
			limit = 12
		}
		for i := range parents {
			item := TypeItem{Type: parents[i]}
			item.Children = allChildren[parents[i].TypeID]
			// 顶级分类专区同时展示其二级分类下的视频
			s.db.Where("type_id IN ? AND vod_status = 1", typeChildIDs[parents[i].TypeID]).
				Order(sortSQL).Limit(limit).Find(&item.Vods)
			home.Types = append(home.Types, item)
		}
	}

	// ---- 最新更新 -------
	if cfg.Home.Latest.Enable {
		q := s.db.Where("vod_status = 1").Order("vod_time DESC")
		if n := cfg.Home.Latest.Count; n > 0 {
			q = q.Limit(n)
		} else {
			q = q.Limit(18)
		}
		q.Find(&home.Latest)
	}

	// ---- 热门推荐(推荐度 1-8, 9 为 Hero 幻灯专用, 0=未推荐不显示) -------
	if cfg.Home.Hot.Enable {
		q := s.db.Where("vod_status = 1")
		n := cfg.Home.Hot.Recommend
		if n < 1 {
			n = 1 // 未推荐(推荐度 0)的不展示
		}
		q = q.Where("vod_recommend BETWEEN ? AND 8", n)
		q = q.Order("vod_hits DESC")
		if n := cfg.Home.Hot.Count; n > 0 {
			q = q.Limit(n)
		} else {
			q = q.Limit(18)
		}
		q.Find(&home.Hot)
	}

	// ---- 轮播幻灯(推荐度门槛可配) -------
	if cfg.Home.Slide.Enable {
		q := s.db.Where("vod_status = 1")
		if n := cfg.Home.Slide.Recommend; n > 0 {
			q = q.Where("vod_recommend >= ?", n)
		}
		col, dir := slideSortSQL(cfg.Home.Slide.Sort, cfg.Home.Slide.Order)
		q = q.Order(col + " " + dir)
		if cfg.Home.Slide.Sort == "recommend" || cfg.Home.Slide.Sort == "" {
			q = q.Order("vod_hits DESC") // 推荐度相同时按人气
		}
		if n := cfg.Home.Slide.MaxNum; n > 0 {
			q = q.Limit(n)
		} else {
			q = q.Limit(9)
		}
		q.Find(&home.Slides)
	}

	s.cache.Set(cache.KeyHome, home)
	return home, nil
}

// slideSortSQL 幻灯排序字段白名单映射(recommend/time/hits/score)与方向(desc/asc)
func slideSortSQL(sort, order string) (string, string) {
	col := map[string]string{
		"recommend": "vod_recommend", "time": "vod_time", "hits": "vod_hits", "score": "vod_score",
	}[sort]
	if col == "" {
		col = "vod_recommend"
	}
	dir := "DESC"
	if order == "asc" {
		dir = "ASC"
	}
	return col, dir
}

// typesSortSQL 分类专区排序字段白名单映射(time/hits/score)
func typesSortSQL(sort string) string {
	switch sort {
	case "hits":
		return "vod_hits DESC"
	case "score":
		return "vod_score DESC"
	default:
		return "vod_time DESC"
	}
}

// GetTypes 分类树(带缓存)
func (s *FrontService) GetTypes() ([]TypeItem, error) {
	if v, ok := s.cache.Get(cache.KeyTypesTree); ok {
		if list, ok := v.([]TypeItem); ok {
			return list, nil
		}
		s.cache.InvalidateTypes()
	}
	var parents []model.Type
	if err := s.db.Where("type_mid = ? AND type_pid = 0 AND type_status = 1", 1).
		Order("type_sort ASC").Find(&parents).Error; err != nil {
		return nil, err
	}
	result := make([]TypeItem, 0, len(parents))
	for i := range parents {
		item := TypeItem{Type: parents[i]}
		s.db.Where("type_pid = ? AND type_status = 1", parents[i].TypeID).
			Order("type_sort ASC").Find(&item.Children)
		result = append(result, item)
	}
	s.cache.Set(cache.KeyTypesTree, result)
	return result, nil
}

// ListQuery 列表查询参数
type ListQuery struct {
	TypeID  int
	ParentID int
	Page    int
	PageSize int
	Sort    string // new/hits/score
	Class   string // 剧情(vod_class 标签, 模糊匹配, 与 maccms 一致)
	Year    string
	Area    string
	Lang    string
	Letter  string
}

// ListVod 视频列表(支持分类/筛选/排序/分页)
func (s *FrontService) ListVod(q ListQuery) (*PageData, []model.Vod, error) {
	if q.Page <= 0 {
		q.Page = 1
	}
	if q.PageSize <= 0 {
		q.PageSize = 20
	}
	if q.PageSize > 100 {
		q.PageSize = 100
	}

	db := s.db.Model(&model.Vod{}).Where("vod_status = 1")

	// 分类: 传入父分类时包含子分类; 传顶级分类时自动包含其二级分类, 解决二级分类未归属问题
	if q.ParentID > 0 {
		db = db.Where("type_id IN ?", s.TypeAndChildren(q.ParentID))
	} else if q.TypeID > 0 {
		db = db.Where("type_id IN ?", s.TypeAndChildren(q.TypeID))
	}
	if q.Year != "" {
		db = db.Where("vod_year = ?", q.Year)
	}
	if q.Area != "" {
		db = db.Where("vod_area = ?", q.Area)
	}
	if q.Class != "" {
		db = db.Where("vod_class LIKE ?", "%"+q.Class+"%")
	}
	if q.Lang != "" {
		db = db.Where("vod_lang = ?", q.Lang)
	}
	if q.Letter != "" && q.Letter != "0" {
		db = db.Where("vod_letter = ?", q.Letter)
	}

	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, nil, err
	}

	switch q.Sort {
	case "hits":
		db = db.Order("vod_hits DESC")
	case "score":
		db = db.Order("vod_score DESC")
	default:
		db = db.Order("vod_time DESC")
	}

	var list []model.Vod
	if err := db.Offset((q.Page - 1) * q.PageSize).Limit(q.PageSize).Find(&list).Error; err != nil {
		return nil, nil, err
	}

	return buildPageData(q.Page, q.PageSize, total), list, nil
}

// TypeAndChildren 返回分类自身及全部二级分类 ID(若自身已是二级则仅返回自身)
func (s *FrontService) TypeAndChildren(typeID int) []int {
	var t model.Type
	if err := s.db.First(&t, typeID).Error; err != nil {
		return []int{typeID}
	}
	if t.TypePid != 0 {
		return []int{typeID}
	}
	var ids []int
	s.db.Model(&model.Type{}).Where("type_pid = ? AND type_status = 1", typeID).
		Pluck("type_id", &ids)
	return append(ids, typeID)
}

// Filters 筛选选项(与 maccms 一致): 剧情/地区/语言/年份/字母
// 均取库内实际出现的数据, 按出现次数/常用度排序并截断, 避免筛选项过长
func (s *FrontService) Filters() map[string][]string {
	var years, letters, rawClasses []string
	s.db.Model(&model.Vod{}).Where("vod_status = 1 AND vod_year != ''").
		Distinct().Pluck("vod_year", &years)
	sort.Slice(years, func(i, j int) bool { return years[i] > years[j] })
	s.db.Model(&model.Vod{}).Where("vod_status = 1 AND vod_letter != ''").
		Distinct().Pluck("vod_letter", &letters)
	sort.Strings(letters)
	s.db.Model(&model.Vod{}).Where("vod_status = 1 AND vod_class != ''").
		Distinct().Pluck("vod_class", &rawClasses)
	return map[string][]string{
		"classes": splitClassTags(rawClasses, 40),
		"areas":   s.topByCount("vod_area", 30),
		"langs":   s.topByCount("vod_lang", 30),
		"years":   capSlice(years, 30),
		"letters": letters,
	}
}

// topByCount 按字段值出现次数降序取前 limit 个(用于地区/语言等维度的常用项)
func (s *FrontService) topByCount(column string, limit int) []string {
	var rows []struct {
		Val string
		N   int
	}
	s.db.Model(&model.Vod{}).
		Select(column + " AS val, COUNT(*) AS n").
		Where("vod_status = 1 AND "+column+" != ''").
		Group(column).
		Order("n DESC").
		Limit(limit).
		Scan(&rows)
	values := make([]string, 0, len(rows))
	for _, r := range rows {
		values = append(values, r.Val)
	}
	return values
}

// splitClassTags 拆分逗号分隔的剧情标签并按出现次数降序(次数相同按名称), 截断为 limit 个
func splitClassTags(raw []string, limit int) []string {
	count := map[string]int{}
	for _, s := range raw {
		for _, tag := range strings.Split(s, ",") {
			tag = strings.TrimSpace(tag)
			if tag != "" {
				count[tag]++
			}
		}
	}
	tags := make([]string, 0, len(count))
	for tag := range count {
		tags = append(tags, tag)
	}
	sort.Slice(tags, func(i, j int) bool {
		if count[tags[i]] != count[tags[j]] {
			return count[tags[i]] > count[tags[j]]
		}
		return tags[i] < tags[j]
	})
	return capSlice(tags, limit)
}

// capSlice 截断切片至最多 limit 个元素
func capSlice(list []string, limit int) []string {
	if limit > 0 && len(list) > limit {
		return list[:limit]
	}
	return list
}

// Detail 视频详情
func (s *FrontService) Detail(id int) (*model.Vod, []model.PlayGroup, error) {
	var vod model.Vod
	if err := s.db.First(&vod, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, NewPublic("视频不存在")
		}
		return nil, nil, err
	}
	// 浏览量+1(异步, 忽略错误)
	s.db.Model(&model.Vod{}).Where("vod_id = ?", id).
		UpdateColumn("vod_hits", gorm.Expr("vod_hits + 1"))

	groups := vod.ParsePlayURL()
	groups = filterPlayableGroups(groups)
	return &vod, groups, nil
}

// filterPlayableGroups 过滤未配置启用播放器的线路。
// 与苹果CMS一致: 线路 flag 必须在播放器表中存在且启用, 否则前台不展示、不可播放。
func filterPlayableGroups(groups []model.PlayGroup) []model.PlayGroup {
	if len(groups) == 0 {
		return groups
	}
	out := make([]model.PlayGroup, 0, len(groups))
	for _, g := range groups {
		if model.IsPlayerEnabled(g.From) {
			out = append(out, g)
		}
	}
	return out
}

// Relate 相关推荐: 同大类(type_id_1)随机取若干条, 排除自身; 不足时按最新补齐
func (s *FrontService) Relate(vodID, typeID int, limit int) []model.Vod {
	if limit <= 0 {
		limit = 12
	}
	var list []model.Vod
	// 找到所属大类
	parentID := typeID
	var t model.Type
	if err := s.db.First(&t, typeID).Error; err == nil && t.TypePid != 0 {
		parentID = t.TypePid
	}
	ids := s.TypeAndChildren(parentID)
	s.db.Where("vod_status = 1 AND vod_id <> ? AND type_id IN ?", vodID, ids).
		Order("RAND()").Limit(limit).Find(&list)
	if len(list) < limit { // 随机结果不足(如分类过小)时用最新数据补齐
		var extra []model.Vod
		s.db.Where("vod_status = 1 AND vod_id <> ? AND type_id IN ?", vodID, ids).
			Order("vod_time DESC").Limit(limit * 2).Find(&extra)
		seen := map[int]bool{vodID: true}
		for _, v := range list {
			seen[v.VodID] = true
		}
		for _, v := range extra {
			if len(list) >= limit {
				break
			}
			if !seen[v.VodID] {
				list = append(list, v)
				seen[v.VodID] = true
			}
		}
	}
	return list
}

// Search 搜索(名称模糊 + 演员/导演/简介)
func (s *FrontService) Search(keyword string, q ListQuery) (*PageData, []model.Vod, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, nil, NewPublic("搜索关键词不能为空")
	}
	if q.Page <= 0 {
		q.Page = 1
	}
	if q.PageSize <= 0 {
		q.PageSize = 20
	}
	like := "%" + keyword + "%"
	db := s.db.Model(&model.Vod{}).
		Where("vod_status = 1").
		Where("vod_name LIKE ? OR vod_actor LIKE ? OR vod_director LIKE ? OR vod_en LIKE ?",
			like, like, like, like)

	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, nil, err
	}
	var list []model.Vod
	if err := db.Order("vod_time DESC").Offset((q.Page - 1) * q.PageSize).
		Limit(q.PageSize).Find(&list).Error; err != nil {
		return nil, nil, err
	}
	return buildPageData(q.Page, q.PageSize, total), list, nil
}

// AddPlayLog 记录播放(含线路/集数进度, 用于记忆播放)
func (s *FrontService) AddPlayLog(vodID int, vodName, ip, ep string, fromIdx, nid int) {
	s.db.Create(&model.PlayLog{
		VodID: vodID, VodName: vodName, IP: ip, EpName: ep,
		FromIdx: fromIdx, Nid: nid,
		CreatedAt: now(),
	})
}

// HistoryItem 观看历史条目
type HistoryItem struct {
	VodID     int    `json:"vod_id"`
	VodName   string `json:"vod_name"`
	VodPic    string `json:"vod_pic"`
	VodRemarks string `json:"vod_remarks"`
	EpName    string `json:"ep_name"`
	FromIdx   int    `json:"from_idx"`
	Nid       int    `json:"nid"`
	CreatedAt int64  `json:"created_at"`
}

// GetHistory 观看历史: 按 IP 取最近播放, 同视频取最新一条(含进度)
func (s *FrontService) GetHistory(ip string, limit int) ([]HistoryItem, error) {
	if limit <= 0 {
		limit = 30
	}
	var logs []model.PlayLog
	// 每个视频只保留最新一条播放记录
	if err := s.db.Raw(`
		SELECT l.* FROM go_play_log l
		INNER JOIN (
			SELECT vod_id, MAX(created_at) AS mca FROM go_play_log WHERE ip = ? GROUP BY vod_id
		) t ON l.vod_id = t.vod_id AND l.created_at = t.mca AND l.ip = ?
		ORDER BY l.created_at DESC LIMIT ?`, ip, ip, limit).Scan(&logs).Error; err != nil {
		return nil, err
	}
	items := make([]HistoryItem, 0, len(logs))
	// 批量查询视频海报/备注(避免 N+1 查询)
	vodIDs := make([]int, 0, len(logs))
	for _, l := range logs {
		vodIDs = append(vodIDs, l.VodID)
	}
	vodMap := make(map[int]*model.Vod, len(vodIDs))
	if len(vodIDs) > 0 {
		var vods []model.Vod
		s.db.Model(&model.Vod{}).Select("vod_id, vod_pic, vod_remarks").
			Where("vod_id IN ?", vodIDs).Find(&vods)
		for i := range vods {
			vodMap[vods[i].VodID] = &vods[i]
		}
	}
	for _, l := range logs {
		it := HistoryItem{
			VodID: l.VodID, VodName: l.VodName, EpName: l.EpName,
			FromIdx: l.FromIdx, Nid: l.Nid, CreatedAt: l.CreatedAt,
		}
		if v, ok := vodMap[l.VodID]; ok {
			it.VodPic = v.VodPic
			it.VodRemarks = v.VodRemarks
		}
		items = append(items, it)
	}
	return items, nil
}

// GetProgress 获取某视频的播放进度(记忆播放): 返回最近一次的线路/集数下标
func (s *FrontService) GetProgress(ip string, vodID int) *model.PlayLog {
	var l model.PlayLog
	if err := s.db.Where("ip = ? AND vod_id = ?", ip, vodID).
		Order("created_at DESC").First(&l).Error; err != nil {
		return nil
	}
	return &l
}

// Letters 获取字母列表
func (s *FrontService) Letters() []string {
	var letters []string
	s.db.Model(&model.Vod{}).Where("vod_status = 1 AND vod_letter != ''").
		Distinct().Pluck("vod_letter", &letters)
	sort.Strings(letters)
	return letters
}

// Years 获取年份列表
func (s *FrontService) Years() []string {
	var years []string
	s.db.Model(&model.Vod{}).Where("vod_status = 1 AND vod_year != ''").
		Distinct().Pluck("vod_year", &years)
	sort.Slice(years, func(i, j int) bool { return years[i] > years[j] })
	return years
}

// ActorDetail 演员详情(含基本信息)
func (s *FrontService) ActorDetail(id int) (*model.Actor, error) {
	var actor model.Actor
	if err := s.db.First(&actor, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, NewPublic("演员不存在")
		}
		return nil, err
	}
	// 浏览量+1(异步)
	s.db.Model(&model.Actor{}).Where("actor_id = ?", id).
		UpdateColumn("actor_hits", gorm.Expr("actor_hits + 1"))
	return &actor, nil
}

// ActorVods 演员参演作品(名称模糊匹配演员名)
func (s *FrontService) ActorVods(actorName string, page, pageSize int) (*PageData, []model.Vod, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	like := "%" + strings.TrimSpace(actorName) + "%"
	db := s.db.Model(&model.Vod{}).
		Where("vod_status = 1 AND vod_actor LIKE ?", like)
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, nil, err
	}
	var list []model.Vod
	if err := db.Order("vod_time DESC").Offset((page - 1) * pageSize).
		Limit(pageSize).Find(&list).Error; err != nil {
		return nil, nil, err
	}
	return buildPageData(page, pageSize, total), list, nil
}

// SearchHot 搜索热词: 播放量最高的视频名称(近似的热门搜索), 带缓存
func (s *FrontService) SearchHot(limit int) []string {
	if limit <= 0 {
		limit = 10
	}
	if limit > 30 {
		limit = 30
	}
	if v, ok := s.cache.Get(cache.KeySearchHot); ok {
		if list, ok := v.([]string); ok {
			return list
		}
	}
	var names []string
	s.db.Model(&model.Vod{}).
		Where("vod_status = 1 AND vod_name != ''").
		Order("vod_hits DESC").
		Limit(limit * 3).
		Pluck("vod_name", &names)
	// 去重 + 截断
	seen := map[string]bool{}
	out := make([]string, 0, limit)
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
		if len(out) >= limit {
			break
		}
	}
	s.cache.Set(cache.KeySearchHot, out)
	return out
}

// RankList 排行榜: 按分类取播放量最高的视频(对标苹果CMS get_rank)
// SitemapURL 站点地图 URL
type SitemapURL struct {
	Loc string `json:"loc"`
	Lastmod string `json:"lastmod"`
}

// SitemapURLs 生成站点地图 URL(分类页 + 视频详情页)
func (s *FrontService) SitemapURLs(baseURL string, maxVod int) []SitemapURL {
	if maxVod <= 0 || maxVod > 10000 {
		maxVod = 5000
	}
	out := []SitemapURL{
		{Loc: baseURL + "/#/", Lastmod: time.Now().Format("2006-01-02")},
	}
	// 分类页
	var types []model.Type
	s.db.Where("type_mid = 1 AND type_status = 1").Find(&types)
	for _, t := range types {
		out = append(out, SitemapURL{
			Loc:     baseURL + "/#/list?type_id=" + strconv.Itoa(t.TypeID),
			Lastmod: time.Now().Format("2006-01-02"),
		})
	}
	// 视频详情页
	var vods []model.Vod
	s.db.Model(&model.Vod{}).Where("vod_status = 1").
		Order("vod_time DESC").Limit(maxVod).
		Select("vod_id, vod_time_add").Find(&vods)
	for _, v := range vods {
		out = append(out, SitemapURL{
			Loc:     baseURL + "/#/detail/" + strconv.Itoa(v.VodID),
			Lastmod: time.Unix(v.VodTimeAdd, 0).Format("2006-01-02"),
		})
	}
	return out
}

func now() int64 {
	return time.Now().Unix()
}
