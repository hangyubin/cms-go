package service

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"iycms/internal/cache"
	"iycms/internal/model"
	"iycms/internal/util"
)

// AdminService 后台业务服务
type AdminService struct {
	db    *gorm.DB
	cache *cache.Cache
}

func NewAdminService(db *gorm.DB) *AdminService {
	return &AdminService{db: db, cache: cache.Default}
}

// DB 暴露数据库实例
func (s *AdminService) DB() *gorm.DB {
	return s.db
}

// ---------- 设置 ----------

// GetSettings 获取站点设置
func (s *AdminService) GetSettings() (map[string]string, error) {
	var rows []model.SiteSetting
	if err := s.db.Find(&rows).Error; err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, r := range rows {
		m[r.SKey] = r.SValue
	}
	return m, nil
}

// SaveSettings 保存站点设置
func (s *AdminService) SaveSettings(kv map[string]string) error {
	for k, v := range kv {
		var setting model.SiteSetting
		err := s.db.Where("skey = ?", k).First(&setting).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := s.db.Create(&model.SiteSetting{SKey: k, SValue: v}).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			if err := s.db.Model(&setting).Update("svalue", v).Error; err != nil {
				return err
			}
		}
	}
	// 站点信息变更后清理前台缓存
	s.cache.Del("home")
	return nil
}

// ---------- 分类 ----------

// TypeDetail 后台分类详情(含统计)
type TypeDetail struct {
	model.Type
	ParentName string `json:"parent_name"` // 父分类名称
	ChildCount int64  `json:"child_count"` // 子分类数量
	VodCount   int64  `json:"vod_count"`   // 视频数量
	Level      int    `json:"level"`       // 层级: 1=顶级 2=二级
}

// ListTypes 后台分类列表(含父分类名/子分类数/视频数)
// 排序语义: type_sort 为「同级内局部序号」——顶级分类之间按 type_sort 排序,
// 每个顶级分类下的二级分类各自按 type_sort 排序。返回时按「顶级在前、其子分类紧跟」组织。
func (s *AdminService) ListTypes(mid int) ([]TypeDetail, error) {
	if mid == 0 {
		mid = 1
	}
	var types []model.Type
	if err := s.db.Where("type_mid = ?", mid).Order("type_pid ASC, type_sort ASC, type_id ASC").Find(&types).Error; err != nil {
		return nil, err
	}
	if len(types) == 0 {
		return []TypeDetail{}, nil
	}

	// id -> 名称映射(用于父分类名)
	nameOf := make(map[int]string, len(types))
	ids := make([]int, 0, len(types))
	for _, t := range types {
		nameOf[t.TypeID] = t.TypeName
		ids = append(ids, t.TypeID)
	}

	// 子分类数量统计
	childCount := make(map[int]int64)
	var childRows []struct {
		TypePid int
		C       int64
	}
	s.db.Model(&model.Type{}).Where("type_pid IN ?", ids).
		Select("type_pid, COUNT(*) AS c").Group("type_pid").Scan(&childRows)
	for _, r := range childRows {
		childCount[r.TypePid] = r.C
	}

	// 视频数量统计
	vodCount := make(map[int]int64)
	var vodRows []struct {
		TypeID int
		C      int64
	}
	s.db.Model(&model.Vod{}).Where("type_id IN ?", ids).
		Select("type_id, COUNT(*) AS c").Group("type_id").Scan(&vodRows)
	for _, r := range vodRows {
		vodCount[r.TypeID] = r.C
	}

	details := make([]TypeDetail, 0, len(types))
	for _, t := range types {
		level := 1
		if t.TypePid > 0 {
			level = 2
		}
		details = append(details, TypeDetail{
			Type:       t,
			ParentName: nameOf[t.TypePid],
			ChildCount: childCount[t.TypeID],
			VodCount:   vodCount[t.TypeID],
			Level:      level,
		})
	}
	// 重排为「顶级在前、其子分类紧跟其后」, 便于前端树形展示与层级排序
	// 顶级分类保持 type_sort 顺序; 每个顶级下紧跟其子分类(按 type_sort)。
	tops := make([]TypeDetail, 0, len(details))
	children := make(map[int][]TypeDetail)
	for _, d := range details {
		if d.Level == 1 {
			tops = append(tops, d)
		} else {
			children[d.TypePid] = append(children[d.TypePid], d)
		}
	}
	ordered := make([]TypeDetail, 0, len(details))
	for _, top := range tops {
		ordered = append(ordered, top)
		if cs, ok := children[top.TypeID]; ok {
			ordered = append(ordered, cs...)
		}
	}
	return ordered, nil
}

// ensureTypeEn 英文标识为空时自动生成拼音; 若拼音重复自动追加序号
func (s *AdminService) ensureTypeEn(t *model.Type) error {
	en := strings.TrimSpace(t.TypeEn)
	if en == "" {
		en = util.Slugify(t.TypeName)
	}
	if en == "" {
		en = "other"
	}
	// 检查冲突(排除自身)
	base := en
	for i := 1; ; i++ {
		var count int64
		q := s.db.Model(&model.Type{}).Where("type_en = ? AND type_id != ?", en, t.TypeID)
		if err := q.Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			break
		}
		en = base + strconv.Itoa(i)
	}
	t.TypeEn = en
	return nil
}

// SaveType 新增/更新分类(英文标识为空时自动生成拼音)
// 排序语义: type_sort 为「同级内局部序号」。新增时若未指定(为 0), 自动分配同级内下一个序号;
// 编辑时尊重前端传入的 type_sort。type_status 尊重前端传入值(0=禁用 1=启用)。
func (s *AdminService) SaveType(t *model.Type) error {
	if t.TypeMid == 0 {
		t.TypeMid = 1
	}
	if err := s.ensureTypeEn(t); err != nil {
		return err
	}
	// 新增且未显式指定排序时, 自动在同级内递增
	if t.TypeID == 0 && t.TypeSort == 0 {
		var mx int
		s.db.Model(&model.Type{}).Where("type_pid = ?", t.TypePid).
			Select("COALESCE(MAX(type_sort),0)").Scan(&mx)
		t.TypeSort = mx + 1
	}
	var err error
	if t.TypeID > 0 {
		// Select 强制更新含零值字段(否则 type_status=0 禁用状态无法保存)
		err = s.db.Model(t).
			Select("TypeName", "TypeEn", "TypeSort", "TypeMid", "TypePid", "TypeStatus",
				"TypeKey", "TypeDes", "TypeTitle", "TypeLogo", "TypePic").
			Updates(t).Error
	} else {
		err = s.db.Create(t).Error
	}
	if err == nil {
		s.cache.Del("home")
		s.cache.Del("types_tree")
	}
	return err
}

// BatchSaveTypes 批量新增分类(支持二级分类); 返回成功条数
// 排序规则:
//   - 顶级分类(type_pid=0): 从当前顶级最大 sort +1 起连续递增
//   - 二级分类(type_pid>0): 仅在其所属父级下局部排序(父级现有子分类最大 sort +1 起连续递增), 互不干扰
//   - 若前端传入的首个 item 的 type_sort > 0, 作为起始序号(方便用户自定义)
func (s *AdminService) BatchSaveTypes(items []model.Type) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	// 用户自定义起始序号(首个非空 item 的 type_sort > 0 时启用)
	startSort := 0
	for _, it := range items {
		if strings.TrimSpace(it.TypeName) != "" {
			startSort = it.TypeSort
			break
		}
	}
	// 顶级分类(type_pid=0)当前最大排序, 供顶级分类新增时递增
	var globalMaxSort int
	s.db.Model(&model.Type{}).Where("type_pid = 0").
		Select("COALESCE(MAX(type_sort),0)").Scan(&globalMaxSort)
	if startSort > 0 {
		globalMaxSort = startSort - 1
	}
	// 各父级下已有子分类的最大排序, 用于二级分类局部编号
	childMaxSort := make(map[int]int)
	saved := 0
	for i := range items {
		t := &items[i]
		if strings.TrimSpace(t.TypeName) == "" {
			continue
		}
		if t.TypeMid == 0 {
			t.TypeMid = 1
		}
		if t.TypePid > 0 {
			// 二级分类: 相对父级局部排序
			if _, ok := childMaxSort[t.TypePid]; !ok {
				var mx int
				s.db.Model(&model.Type{}).Where("type_pid = ?", t.TypePid).
					Select("COALESCE(MAX(type_sort),0)").Scan(&mx)
				if startSort > 0 {
					mx = startSort - 1
				}
				childMaxSort[t.TypePid] = mx
			}
			childMaxSort[t.TypePid]++
			t.TypeSort = childMaxSort[t.TypePid]
		} else {
			// 顶级分类: 递增
			globalMaxSort++
			t.TypeSort = globalMaxSort
		}
		if err := s.ensureTypeEn(t); err != nil {
			return saved, err
		}
		if err := s.db.Create(t).Error; err != nil {
			return saved, err
		}
		saved++
	}
	if saved > 0 {
		s.cache.Del("home")
		s.cache.Del("types_tree")
	}
	return saved, nil
}

// ImportRemoteTypes 从资源站远程分类名列表导入本地分类
// 自动跳过已存在的同名分类, 英文标识按拼音生成(重复自动加序号), 返回 (新增数, 跳过数)
func (s *AdminService) ImportRemoteTypes(names []string) (int, int, error) {
	if len(names) == 0 {
		return 0, 0, nil
	}
	// 去重 + 去除空名
	seen := map[string]struct{}{}
	var clean []string
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		clean = append(clean, n)
	}
	if len(clean) == 0 {
		return 0, 0, nil
	}
	// 查询已存在的同名分类(type_mid=1)
	var existing []model.Type
	if err := s.db.Where("type_mid = ? AND type_name IN ?", 1, clean).Find(&existing).Error; err != nil {
		return 0, 0, err
	}
	existNames := map[string]bool{}
	for _, t := range existing {
		existNames[t.TypeName] = true
	}
	// 过滤出待新增的分类
	var toCreate []model.Type
	for _, n := range clean {
		if existNames[n] {
			continue
		}
		toCreate = append(toCreate, model.Type{TypeName: n, TypeMid: 1, TypePid: 0, TypeStatus: 1})
	}
	skipped := len(clean) - len(toCreate)
	if len(toCreate) == 0 {
		return 0, skipped, nil
	}
	saved, err := s.BatchSaveTypes(toCreate)
	return saved, skipped, err
}

// DeleteType 删除分类
func (s *AdminService) DeleteType(id int) error {
	var childCount int64
	s.db.Model(&model.Type{}).Where("type_pid = ?", id).Count(&childCount)
	if childCount > 0 {
		return errors.New("该分类下存在子分类, 无法删除")
	}
	var vodCount int64
	s.db.Model(&model.Vod{}).Where("type_id = ?", id).Count(&vodCount)
	if vodCount > 0 {
		return errors.New("该分类下存在视频, 无法删除")
	}
	if err := s.db.Delete(&model.Type{}, id).Error; err != nil {
		return err
	}
	s.cache.Del("types_tree")
	s.cache.Del("home")
	return nil
}

// ---------- 视频 ----------

// AdminVodQuery 后台视频查询
type AdminVodQuery struct {
	TypeID   int
	Keyword  string
	Status   int // 0 全部 1已审 2待审
	Page     int
	PageSize int
}

// ListVods 后台视频列表
func (s *AdminService) ListVods(q AdminVodQuery) (*PageData, []model.Vod, error) {
	if q.Page <= 0 {
		q.Page = 1
	}
	if q.PageSize <= 0 {
		q.PageSize = 20
	}
	db := s.db.Model(&model.Vod{})
	if q.TypeID > 0 {
		db = db.Where("type_id = ?", q.TypeID)
	}
	if q.Keyword != "" {
		db = db.Where("vod_name LIKE ?", "%"+q.Keyword+"%")
	}
	if q.Status == 1 {
		db = db.Where("vod_status = 1")
	} else if q.Status == 2 {
		db = db.Where("vod_status = 0")
	}

	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, nil, err
	}
	var list []model.Vod
	if err := db.Order("vod_id DESC").Offset((q.Page - 1) * q.PageSize).
		Limit(q.PageSize).Find(&list).Error; err != nil {
		return nil, nil, err
	}
	pageCount := int((total + int64(q.PageSize) - 1) / int64(q.PageSize))
	if pageCount == 0 {
		pageCount = 1
	}
	return &PageData{Page: q.Page, PageCount: pageCount, Total: total, PageSize: q.PageSize}, list, nil
}

// GetVod 视频详情(管理端)
func (s *AdminService) GetVod(id int) (*model.Vod, error) {
	var vod model.Vod
	if err := s.db.First(&vod, id).Error; err != nil {
		return nil, err
	}
	return &vod, nil
}

// SaveVod 新增/更新视频
func (s *AdminService) SaveVod(v *model.Vod) error {
	now := time.Now().Unix()
	if v.VodID > 0 {
		v.VodTime = now
		// Select 强制更新含零值字段(如 vod_status=0 待审), 不覆盖 vod_hits* 等统计列
		return s.db.Model(v).
			Select("TypeID", "TypeID1", "GroupID", "VodName", "VodSub", "VodEn", "VodStatus",
				"VodLetter", "VodColor", "VodTag", "VodClass", "VodPic", "VodPicThumb", "VodPicSlide",
				"VodActor", "VodDirector", "VodWriter", "VodBlurb", "VodRemarks", "VodArea", "VodLang",
				"VodYear", "VodVersion", "VodState", "VodTotal", "VodSerial", "VodIsend", "VodPoints",
				"VodUp", "VodDown", "VodScore", "VodDoubanID", "VodContent",
				"VodPlayFrom", "VodPlayServer", "VodPlayNote", "VodPlayURL",
				"VodDownFrom", "VodDownURL", "VodTimeAdd", "VodTime").
			Updates(v).Error
	}
	v.VodTime = now
	v.VodTimeAdd = now
	if v.VodStatus == 0 {
		v.VodStatus = 1
	}
	return s.db.Create(v).Error
}

// DeleteVod 删除视频
func (s *AdminService) DeleteVod(id int) error {
	return s.db.Delete(&model.Vod{}, id).Error
}

// ---------- 采集规则 ----------

// ListCollects 采集规则列表
func (s *AdminService) ListCollects() ([]model.Collect, error) {
	var list []model.Collect
	if err := s.db.Order("collect_id DESC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// SaveCollect 新增/更新采集规则
func (s *AdminService) SaveCollect(c *model.Collect) error {
	if c.CollectMid == 0 {
		c.CollectMid = 1
	}
	if c.CollectType == 0 {
		c.CollectType = 1
	}
	if c.CollectID > 0 {
		// Select 强制更新含零值字段(如 collect_opt=0 自动入库)
		return s.db.Model(c).
			Select("CollectName", "CollectURL", "CollectType", "CollectMid", "CollectAppid",
				"CollectAppkey", "CollectParam", "CollectFilter", "CollectFilterFrom",
				"CollectFilterYear", "CollectFilterLang", "CollectFilterArea", "CollectFilterActor",
				"CollectOpt", "CollectSyncPicOpt", "CollectTypeBind",
				"CollectTimer", "CollectInterval").
			Updates(c).Error
	}
	return s.db.Create(c).Error
}

// DeleteCollect 删除采集规则
func (s *AdminService) DeleteCollect(id int) error {
	// 有运行中任务时禁止删除
	var count int64
	s.db.Model(&model.CollectTask{}).
		Where("collect_id = ? AND status = 'running'", id).Count(&count)
	if count > 0 {
		return errors.New("该规则存在运行中的采集任务, 请先停止")
	}
	return s.db.Delete(&model.Collect{}, id).Error
}

// ---------- 播放器 ----------

// ListPlayers 播放器列表(按排序)
func (s *AdminService) ListPlayers() ([]model.Player, error) {
	var list []model.Player
	if err := s.db.Order("player_sort ASC, player_id ASC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// SavePlayer 新增/更新播放器
func (s *AdminService) SavePlayer(p *model.Player) error {
	if strings.TrimSpace(p.PlayerName) == "" {
		return errors.New("播放器名称不能为空")
	}
	if strings.TrimSpace(p.PlayerFlag) == "" {
		return errors.New("播放器标识(flag)不能为空")
	}
	p.PlayerFlag = strings.TrimSpace(p.PlayerFlag)
	if p.PlayerStatus == 0 && p.PlayerID == 0 {
		p.PlayerStatus = 1
	}
	// 检查 flag 是否重复(排除自身)
	var dup int64
	s.db.Model(&model.Player{}).
		Where("player_flag = ? AND player_id != ?", p.PlayerFlag, p.PlayerID).Count(&dup)
	if dup > 0 {
		return errors.New("播放器标识(flag)已存在")
	}
	if p.PlayerID > 0 {
		return s.db.Model(p).
			Select("PlayerName", "PlayerEn", "PlayerSort", "PlayerStatus", "PlayerFlag", "PlayerType", "PlayerInfo").
			Updates(p).Error
	}
	return s.db.Create(p).Error
}

// DeletePlayer 删除播放器
func (s *AdminService) DeletePlayer(id int) error {
	return s.db.Delete(&model.Player{}, id).Error
}

// ---------- 视频批量操作 ----------

// DeleteVodsByType 按分类删除视频(可选限定状态), 返回删除数量
func (s *AdminService) DeleteVodsByType(typeID, status int) (int64, error) {
	if typeID <= 0 {
		return 0, errors.New("请先选择分类")
	}
	db := s.db.Where("type_id = ?", typeID)
	if status > 0 {
		db = db.Where("vod_status = ?", status-1) // 前端 1=已审 2=待审 -> DB 1/0
	}
	res := db.Delete(&model.Vod{})
	if res.Error != nil {
		return 0, res.Error
	}
	if res.RowsAffected > 0 {
		s.cache.Del("home")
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
		s.cache.Del("home")
	}
	return res.RowsAffected, nil
}

// BatchUpdateVods 批量更新视频(按筛选条件 + 指定字段)
// 支持: 按分类/状态筛选, 批量改分类/状态/年份/地区/语言
func (s *AdminService) BatchUpdateVods(filter map[string]int, update map[string]string) (int64, error) {
	db := s.db.Model(&model.Vod{})
	// 筛选条件
	if typeID, ok := filter["type_id"]; ok && typeID > 0 {
		db = db.Where("type_id = ?", typeID)
	}
	if status, ok := filter["status"]; ok && status > 0 {
		db = db.Where("vod_status = ?", status-1)
	}
	// 更新字段(白名单, 防注入)
	updates := map[string]interface{}{}
	if v, ok := update["type_id"]; ok && v != "" && v != "0" {
		updates["type_id"] = v
	}
	if v, ok := update["status"]; ok && v != "" {
		updates["vod_status"] = v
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
		s.cache.Del("home")
	}
	return res.RowsAffected, nil
}
