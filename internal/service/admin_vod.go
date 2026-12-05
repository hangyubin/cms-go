package service

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"iycms/internal/model"
	"iycms/internal/util"
)

// ---------- 视频 ----------

// AdminVodQuery 后台视频查询
type AdminVodQuery struct {
	TypeID    int
	Keyword   string
	Status    int // 0 全部 1已审 2待审
	Recommend int // -1 全部, 0-9 按推荐度精确筛选
	IsEnd     int // 0 全部 1完结 2连载
	Sort      string
	Area      string
	Year      string
	Lang      string
	Player    string // 播放器 flag; no 表示无播放器
	HasPlay   int    // 0 全部 1 有播放地址 2 无播放地址
	Pic       int    // 0 全部 1 无海报 2 远程海报 3 本地海报
	Page      int
	PageSize  int
}

// ListVods 后台视频列表
func (s *AdminService) ListVods(q AdminVodQuery) (*PageData, []model.Vod, error) {
	if q.Page <= 0 {
		q.Page = 1
	}
	if q.PageSize <= 0 {
		q.PageSize = 20
	}
	if q.PageSize > 200 {
		q.PageSize = 200
	}
	db := s.db.Model(&model.Vod{})
	if q.TypeID > 0 {
		db = db.Where("type_id IN ?", s.typeAndChildIDs(q.TypeID))
	}
	if q.Keyword != "" {
		kw := "%" + strings.TrimSpace(q.Keyword) + "%"
		db = db.Where("vod_name LIKE ? OR vod_sub LIKE ? OR vod_actor LIKE ?", kw, kw, kw)
	}
	if q.Status == 1 {
		db = db.Where("vod_status = 1")
	} else if q.Status == 2 {
		db = db.Where("vod_status = 0")
	}
	if q.Recommend >= 0 {
		db = db.Where("vod_recommend = ?", q.Recommend)
	}
	if q.IsEnd == 1 {
		db = db.Where("vod_isend = 1")
	} else if q.IsEnd == 2 {
		db = db.Where("vod_isend = 0")
	}
	if q.Area != "" {
		db = db.Where("vod_area = ?", q.Area)
	}
	if q.Year != "" {
		db = db.Where("vod_year = ?", q.Year)
	}
	if q.Lang != "" {
		db = db.Where("vod_lang = ?", q.Lang)
	}
	if q.Player == "no" {
		db = db.Where("vod_play_from = '' OR vod_play_from IS NULL OR vod_play_from = 'no'")
	} else if q.Player != "" {
		// 按 $$$ 分组精确匹配 flag, 避免 ffm3u8 等标识因子串匹配而串线。
		db = db.Where("FIND_IN_SET(?, REPLACE(vod_play_from, '$$$', ',')) > 0", q.Player)
	}
	if q.HasPlay == 1 {
		db = db.Where("vod_play_url != ''")
	} else if q.HasPlay == 2 {
		db = db.Where("(vod_play_url = '' OR vod_play_url IS NULL)")
	}
	if q.Pic == 1 {
		db = db.Where("vod_pic = '' OR vod_pic IS NULL")
	} else if q.Pic == 2 {
		db = db.Where("vod_pic LIKE 'http://%' OR vod_pic LIKE 'https://%'")
	} else if q.Pic == 3 {
		db = db.Where("vod_pic != '' AND vod_pic NOT LIKE 'http://%' AND vod_pic NOT LIKE 'https://%'")
	}

	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, nil, err
	}
	order := "vod_time_add DESC, vod_id DESC"
	switch q.Sort {
	case "time":
		order = "vod_time DESC, vod_id DESC"
	case "id":
		order = "vod_id DESC"
	case "hits":
		order = "vod_hits DESC, vod_id DESC"
	case "hits_day":
		order = "vod_hits_day DESC, vod_id DESC"
	case "hits_week":
		order = "vod_hits_week DESC, vod_id DESC"
	case "hits_month":
		order = "vod_hits_month DESC, vod_id DESC"
	case "score":
		order = "vod_score DESC, vod_id DESC"
	}
	// 列表不读取简介、下载地址等大字段; 编辑时通过 GetVod 获取完整数据。
	const listFields = "vod_id, type_id, type_id_1, vod_name, vod_sub, vod_en, vod_status, vod_letter, vod_tag, vod_class, " +
		"vod_pic, vod_pic_thumb, vod_pic_slide, vod_actor, vod_director, vod_writer, vod_remarks, vod_area, vod_lang, vod_year, " +
		"vod_version, vod_state, vod_total, vod_serial, vod_isend, vod_hits, vod_hits_day, vod_hits_week, vod_hits_month, " +
		"vod_up, vod_down, vod_score, vod_score_all, vod_score_num, vod_recommend, vod_douban_id, " +
		"vod_play_from, vod_play_server, vod_play_note, vod_play_url, vod_time, vod_time_add"
	var list []model.Vod
	if err := db.Select(listFields).Order(order).Offset((q.Page - 1) * q.PageSize).
		Limit(q.PageSize).Find(&list).Error; err != nil {
		return nil, nil, err
	}
	return buildPageData(q.Page, q.PageSize, total), list, nil
}

// VodFilterOptions 视频筛选选项(地区/年份/语言, 从数据去重并清洗脏值)
func (s *AdminService) VodFilterOptions() (map[string][]string, error) {
	getList := func(col string) []string {
		var rows []string
		s.db.Model(&model.Vod{}).
			Where(col+" != ''").
			Distinct(col).
			Order(col+" ASC").
			Limit(200).
			Pluck(col, &rows)
		return rows
	}
	// 清洗: 地区/语言去掉多值拼接、超长与错位脏数据(纯数字/含反引号)
	clean := func(in []string, maxLen int) []string {
		out := make([]string, 0, len(in))
		for _, v := range in {
			v = strings.TrimSpace(v)
			if v == "" || len([]rune(v)) > maxLen || strings.ContainsAny(v, ",、/ `\"'") {
				continue
			}
			if _, err := strconv.Atoi(v); err == nil {
				continue // 纯数字是错位数据
			}
			out = append(out, v)
		}
		return out
	}
	// 年份: 仅保留 1900-2035 的 4 位数字
	years := make([]string, 0, 50)
	seen := map[string]bool{}
	for _, y := range getList("vod_year") {
		if n, err := strconv.Atoi(strings.TrimSpace(y)); err == nil && n >= 1900 && n <= 2035 && !seen[y] {
			years = append(years, y)
			seen[y] = true
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(years)))
	return map[string][]string{
		"areas": clean(getList("vod_area"), 8),
		"years": years,
		"langs": clean(getList("vod_lang"), 10),
	}, nil
}

// GetVod 视频详情(管理端)
func (s *AdminService) GetVod(id int) (*model.Vod, error) {
	var vod model.Vod
	if err := s.db.First(&vod, id).Error; err != nil {
		return nil, err
	}
	return &vod, nil
}

// normalizeVodPlayData 校验并对齐播放组, 保持苹果 CMS 的 $$$/#/$ 存储契约。
func normalizeVodPlayData(v *model.Vod) error {
	v.VodPlayFrom = strings.TrimSpace(v.VodPlayFrom)
	if v.VodPlayFrom == "" {
		if strings.TrimSpace(v.VodPlayURL) != "" {
			return errors.New("播放地址存在时, 请先选择对应播放器")
		}
		v.VodPlayServer, v.VodPlayNote, v.VodPlayURL = "", "", ""
		return nil
	}
	froms := strings.Split(v.VodPlayFrom, "$$$")
	urls := make([]string, len(froms))
	if strings.TrimSpace(v.VodPlayURL) != "" {
		urls = strings.Split(v.VodPlayURL, "$$$")
		if len(urls) != len(froms) {
			return errors.New("播放线路与播放地址分组数量不一致")
		}
	}
	servers := make([]string, len(froms))
	notes := make([]string, len(froms))
	if v.VodPlayServer != "" {
		copy(servers, strings.Split(v.VodPlayServer, "$$$"))
	}
	if v.VodPlayNote != "" {
		copy(notes, strings.Split(v.VodPlayNote, "$$$"))
	}
	seen := make(map[string]bool, len(froms))
	for i := range froms {
		froms[i] = strings.TrimSpace(froms[i])
		if froms[i] == "" {
			return errors.New("存在未选择播放器的线路")
		}
		if seen[froms[i]] {
			return errors.New("播放线路标识不能重复: " + froms[i])
		}
		seen[froms[i]] = true
		urls[i] = strings.ReplaceAll(urls[i], "\r\n", "#")
		urls[i] = strings.ReplaceAll(urls[i], "\r", "#")
		urls[i] = strings.ReplaceAll(urls[i], "\n", "#")
		servers[i], notes[i] = strings.TrimSpace(servers[i]), strings.TrimSpace(notes[i])
	}
	v.VodPlayFrom = strings.Join(froms, "$$$")
	v.VodPlayServer = strings.Join(servers, "$$$")
	v.VodPlayNote = strings.Join(notes, "$$$")
	v.VodPlayURL = strings.Join(urls, "$$$")
	return nil
}

// syncVodType 同步苹果 CMS 的一级分类字段, 顶级分类的 type_id_1 为 0。
func (s *AdminService) syncVodType(v *model.Vod) error {
	v.TypeID1 = 0
	if v.TypeID <= 0 {
		return nil
	}
	var t model.Type
	if err := s.db.Select("type_id", "type_pid").First(&t, v.TypeID).Error; err != nil {
		return errors.New("所选分类不存在")
	}
	v.TypeID1 = t.TypePid
	return nil
}

// SaveVod 新增/更新视频
func (s *AdminService) SaveVod(v *model.Vod) error {
	v.VodName = strings.TrimSpace(v.VodName)
	if err := normalizeVodPlayData(v); err != nil {
		return err
	}
	if err := s.syncVodType(v); err != nil {
		return err
	}
	if v.VodEn == "" {
		v.VodEn = util.Slugify(v.VodName)
	}
	if v.VodLetter == "" && v.VodEn != "" {
		v.VodLetter = strings.ToUpper(v.VodEn[:1])
	}
	now := time.Now().Unix()
	if v.VodID > 0 {
		v.VodTime = now
		// 使用 Updates(map) 确保所有字段(含零值)都能更新
		err := s.db.Model(&model.Vod{}).Where("vod_id = ?", v.VodID).
			Updates(map[string]interface{}{
				"type_id": v.TypeID, "type_id_1": v.TypeID1, "group_id": v.GroupID,
				"vod_name": v.VodName, "vod_sub": v.VodSub, "vod_en": v.VodEn,
				"vod_status": v.VodStatus, "vod_letter": v.VodLetter, "vod_color": v.VodColor,
				"vod_tag": v.VodTag, "vod_class": v.VodClass,
				"vod_pic": v.VodPic, "vod_pic_thumb": v.VodPicThumb, "vod_pic_slide": v.VodPicSlide,
				"vod_actor": v.VodActor, "vod_director": v.VodDirector, "vod_writer": v.VodWriter,
				"vod_blurb": v.VodBlurb, "vod_remarks": v.VodRemarks,
				"vod_area": v.VodArea, "vod_lang": v.VodLang, "vod_year": v.VodYear,
				"vod_version": v.VodVersion, "vod_state": v.VodState,
				"vod_total": v.VodTotal, "vod_serial": v.VodSerial, "vod_isend": v.VodIsend,
				"vod_points": v.VodPoints, "vod_up": v.VodUp, "vod_down": v.VodDown,
				"vod_hits": v.VodHits, "vod_hits_day": v.VodHitsDay, "vod_hits_week": v.VodHitsWeek, "vod_hits_month": v.VodHitsMonth,
				"vod_score": v.VodScore, "vod_score_all": v.VodScoreAll, "vod_score_num": v.VodScoreNum, "vod_recommend": v.VodRecommend,
				"vod_douban_id": v.VodDoubanID, "vod_content": v.VodContent,
				"vod_play_from": v.VodPlayFrom, "vod_play_server": v.VodPlayServer,
				"vod_play_note": v.VodPlayNote, "vod_play_url": v.VodPlayURL,
				"vod_down_from": v.VodDownFrom, "vod_down_url": v.VodDownURL,
				"vod_time_add": v.VodTimeAdd, "vod_time": v.VodTime,
			}).Error
		if err == nil {
			s.cache.InvalidateHome() // 清除首页缓存
		}
		return err
	}
	v.VodTime = now
	v.VodTimeAdd = now
	err := s.db.Create(v).Error
	if err == nil {
		s.cache.InvalidateHome() // 清除首页缓存
	}
	return err
}

// DeleteVod 删除视频
func (s *AdminService) DeleteVod(id int) error {
	err := s.db.Delete(&model.Vod{}, id).Error
	if err == nil {
		s.cache.InvalidateHome() // 清除首页缓存
	}
	return err
}

// ---------- 视频批量操作 ----------

// typeAndChildIDs 返回分类自身及其全部二级分类 ID(若自身已是二级则仅返回自身)。
// 用于后台按分类操作时覆盖整个分类子树, 避免顶级分类下子分类的视频/数据被遗漏。
func (s *AdminService) typeAndChildIDs(typeID int) []int {
	ids := []int{typeID}
	var t model.Type
	if err := s.db.First(&t, typeID).Error; err == nil && t.TypePid == 0 {
		var childIDs []int
		s.db.Model(&model.Type{}).Where("type_pid = ?", typeID).Pluck("type_id", &childIDs)
		ids = append(ids, childIDs...)
	}
	return ids
}

// DeleteVodsByType 按分类删除视频(可选限定状态), 返回删除数量。
// 删除范围覆盖所选分类及其全部二级子分类, 与前台列表的聚合语义保持一致。
func (s *AdminService) DeleteVodsByType(typeID, status int) (int64, error) {
	if typeID <= 0 {
		return 0, errors.New("请先选择分类")
	}
	db := s.db.Where("type_id IN ?", s.typeAndChildIDs(typeID))
	if status > 0 {
		db = db.Where("vod_status = ?", status-1) // 前端 1=已审 2=待审 -> DB 1/0
	}
	res := db.Delete(&model.Vod{})
	if res.Error != nil {
		return 0, res.Error
	}
	if res.RowsAffected > 0 {
		s.cache.InvalidateHome()
	}
	return res.RowsAffected, nil
}

// ClearVods 清空全部视频数据, 返回删除数量
func (s *AdminService) ClearVods() (int64, error) {
	res := s.db.Where("1 = 1").Delete(&model.Vod{})
	if res.Error != nil {
		return 0, res.Error
	}
	if res.RowsAffected > 0 {
		s.cache.InvalidateHome()
	}
	return res.RowsAffected, nil
}

// BatchUpdateVods 批量更新视频(按筛选条件 + 指定字段)
// 支持: 按分类/状态筛选, 批量改分类/状态/推荐/完结/年份/地区/语言
func (s *AdminService) BatchUpdateVods(filter map[string]int, update map[string]string) (int64, error) {
	db := s.db.Model(&model.Vod{})
	// 筛选条件
	if typeID, ok := filter["type_id"]; ok && typeID > 0 {
		db = db.Where("type_id IN ?", s.typeAndChildIDs(typeID))
	}
	if status, ok := filter["status"]; ok && status > 0 {
		db = db.Where("vod_status = ?", status-1)
	}
	// 更新字段(白名单, 防注入)
	updates := map[string]interface{}{}
	if v, ok := update["type_id"]; ok && v != "" && v != "0" {
		typeID, err := strconv.Atoi(v)
		if err != nil || typeID <= 0 {
			return 0, errors.New("目标分类无效")
		}
		var t model.Type
		if err := s.db.Select("type_id", "type_pid").First(&t, typeID).Error; err != nil {
			return 0, errors.New("目标分类不存在")
		}
		updates["type_id"], updates["type_id_1"] = typeID, t.TypePid
	}
	if v, ok := update["status"]; ok && v != "" {
		updates["vod_status"] = v
	}
	if v, ok := update["recommend"]; ok && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 9 {
			return 0, errors.New("推荐度必须为 0-9")
		}
		updates["vod_recommend"] = n
	}
	if v, ok := update["isend"]; ok && v != "" {
		if v != "0" && v != "1" {
			return 0, errors.New("完结状态无效")
		}
		updates["vod_isend"] = v
	}
	if v, ok := update["year"]; ok && v != "" {
		updates["vod_year"] = v
	}
	if v, ok := update["area"]; ok && v != "" {
		updates["vod_area"] = v
	}
	if v, ok := update["lang"]; ok && v != "" {
		updates["vod_lang"] = v
	}
	if len(updates) == 0 {
		return 0, errors.New("没有需要更新的字段")
	}
	res := db.Updates(updates)
	if res.Error != nil {
		return 0, res.Error
	}
	if res.RowsAffected > 0 {
		s.cache.InvalidateHome()
	}
	return res.RowsAffected, nil
}

// BatchVods 按选中 ID 批量操作视频: 删除/审核/移动分类/推荐度/完结状态。
func (s *AdminService) BatchVods(ids []int, action string, typeID int, value *int) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("请先选择视频")
	}
	var res = s.db
	switch action {
	case "delete":
		res = res.Where("vod_id IN ?", ids).Delete(&model.Vod{})
	case "audit", "unaudit":
		status := 1
		if action == "unaudit" {
			status = 0
		}
		res = res.Model(&model.Vod{}).Where("vod_id IN ?", ids).Update("vod_status", status)
	case "move":
		if typeID <= 0 {
			return 0, errors.New("请选择目标分类")
		}
		var t model.Type
		if err := s.db.Select("type_id", "type_pid").First(&t, typeID).Error; err != nil {
			return 0, errors.New("目标分类不存在")
		}
		res = res.Model(&model.Vod{}).Where("vod_id IN ?", ids).Updates(map[string]interface{}{
			"type_id": typeID, "type_id_1": t.TypePid,
		})
	case "recommend":
		if value == nil || *value < 0 || *value > 9 {
			return 0, errors.New("推荐度必须为 0-9")
		}
		res = res.Model(&model.Vod{}).Where("vod_id IN ?", ids).Update("vod_recommend", *value)
	case "finish", "unfinished":
		isEnd := 1
		if action == "unfinished" {
			isEnd = 0
		}
		res = res.Model(&model.Vod{}).Where("vod_id IN ?", ids).Update("vod_isend", isEnd)
	default:
		return 0, errors.New("不支持的操作")
	}
	if res.Error != nil {
		return 0, res.Error
	}
	if res.RowsAffected > 0 {
		s.cache.InvalidateHome()
	}
	return res.RowsAffected, nil
}
