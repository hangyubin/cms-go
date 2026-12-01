package service

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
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

// ---------- 认证 ----------

// ChangePassword 修改当前管理员密码(校验原密码)
func (s *AdminService) ChangePassword(adminID int, oldPwd, newPwd string) error {
	var admin model.Admin
	if err := s.db.Where("admin_id = ?", adminID).First(&admin).Error; err != nil {
		return errors.New("账号不存在")
	}
	if !admin.CheckPassword(oldPwd) {
		return errors.New("原密码错误")
	}
	hash, err := model.HashPassword(newPwd)
	if err != nil {
		return fmt.Errorf("生成密码哈希失败: %w", err)
	}
	return s.db.Model(&admin).Update("admin_pwd", hash).Error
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

	// 子分类数量统计 + 顶级 -> 子分类 ID 映射(后者用于父分类视频数聚合子级)
	childCount := make(map[int]int64)
	childrenOf := make(map[int][]int)
	for _, t := range types {
		if t.TypePid > 0 {
			childrenOf[t.TypePid] = append(childrenOf[t.TypePid], t.TypeID)
			childCount[t.TypePid]++
		}
	}

	// 视频数量统计(按各分类本级统计, 父分类随后聚合子级)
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
		vc := vodCount[t.TypeID]
		if level == 1 {
			// 父分类视频数 = 本级 + 全部二级子分类之和, 避免顶级分类恒显示 0
			for _, cid := range childrenOf[t.TypeID] {
				vc += vodCount[cid]
			}
		}
		details = append(details, TypeDetail{
			Type:       t,
			ParentName: nameOf[t.TypePid],
			ChildCount: childCount[t.TypeID],
			VodCount:   vc,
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

// validateTypeParent 校验父分类: 禁止自引用与三级分类, 父级必须存在且与当前分类同模块。
// 这些情况会导致分类在前台导航和后台树中不可见, 必须在保存时拦截。
func (s *AdminService) validateTypeParent(t *model.Type) error {
	if t.TypePid <= 0 {
		return nil
	}
	if t.TypeID > 0 && t.TypePid == t.TypeID {
		return errors.New("父分类不能选择自己")
	}
	var parent model.Type
	if err := s.db.First(&parent, t.TypePid).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("所选父分类不存在")
		}
		return err
	}
	if parent.TypePid != 0 {
		return errors.New("最多支持两级分类, 不能选择二级分类作为父分类")
	}
	if parent.TypeMid != t.TypeMid {
		return errors.New("父分类与当前分类不属于同一模块")
	}
	// 已有子分类的顶级分类不能再改为二级, 否则其子分类会变成三级而不可见
	if t.TypeID > 0 {
		var children int64
		if err := s.db.Model(&model.Type{}).Where("type_pid = ?", t.TypeID).Count(&children).Error; err != nil {
			return err
		}
		if children > 0 {
			return errors.New("该分类下存在子分类, 不能改为二级分类")
		}
	}
	return nil
}

// SaveType 新增/更新分类(英文标识为空时自动生成拼音)
// 排序语义: type_sort 为「同级内局部序号」。新增时若未指定(为 0), 自动分配同级内下一个序号;
// 编辑时尊重前端传入的 type_sort。type_status 尊重前端传入值(0=禁用 1=启用)。
func (s *AdminService) SaveType(t *model.Type) error {
	if t.TypeMid == 0 {
		t.TypeMid = 1
	}
	if err := s.validateTypeParent(t); err != nil {
		return err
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
		if err := s.validateTypeParent(t); err != nil {
			return saved, err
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
	// 查询已存在的同名顶级分类(type_mid=1, type_pid=0)。
	// 导入的目标是顶级分类, 判重只看顶级: 若仅存在同名二级分类, 仍允许建立同名顶级,
	// 避免因子分类撞名而误跳过整个顶级分类的导入。
	var existing []model.Type
	if err := s.db.Where("type_mid = ? AND type_pid = 0 AND type_name IN ?", 1, clean).Find(&existing).Error; err != nil {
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
	// 同事务清理采集绑定: 把指向该分类的绑定重置为「不采集」, 避免采集时静默全部跳过
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&model.Type{}, id).Error; err != nil {
			return err
		}
		return tx.Model(&model.CollectBind{}).Where("local_type_id = ?", id).
			Updates(map[string]interface{}{"local_type_id": 0, "local_name": ""}).Error
	})
	if err != nil {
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
	Sort     string
	Area     string
	Year     string
	Lang     string
	HasPlay  int // 0 全部 1 有播放源 2 无播放源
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
		kw := "%" + q.Keyword + "%"
		db = db.Where("vod_name LIKE ? OR vod_actor LIKE ?", kw, kw)
	}
	if q.Status == 1 {
		db = db.Where("vod_status = 1")
	} else if q.Status == 2 {
		db = db.Where("vod_status = 0")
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
	if q.HasPlay == 1 {
		db = db.Where("vod_play_url != ''")
	} else if q.HasPlay == 2 {
		db = db.Where("(vod_play_url = '' OR vod_play_url IS NULL)")
	}

	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, nil, err
	}
	order := "vod_id DESC"
	switch q.Sort {
	case "hits":
		order = "vod_hits DESC, vod_id DESC"
	case "score":
		order = "vod_score DESC, vod_id DESC"
	case "time":
		order = "vod_time_add DESC, vod_id DESC"
	}
	var list []model.Vod
	if err := db.Order(order).Offset((q.Page - 1) * q.PageSize).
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
			Where(col + " != ''").
			Distinct(col).
			Order(col + " ASC").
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

// SaveVod 新增/更新视频
func (s *AdminService) SaveVod(v *model.Vod) error {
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
				"vod_score": v.VodScore, "vod_recommend": v.VodRecommend,
				"vod_douban_id": v.VodDoubanID, "vod_content": v.VodContent,
				"vod_play_from": v.VodPlayFrom, "vod_play_server": v.VodPlayServer,
				"vod_play_note": v.VodPlayNote, "vod_play_url": v.VodPlayURL,
				"vod_down_from": v.VodDownFrom, "vod_down_url": v.VodDownURL,
				"vod_time_add": v.VodTimeAdd, "vod_time": v.VodTime,
			}).Error
		if err == nil {
			s.cache.Del("home") // 清除首页缓存
		}
		return err
	}
	v.VodTime = now
	v.VodTimeAdd = now
	if v.VodStatus == 0 {
		v.VodStatus = 1
	}
	err := s.db.Create(v).Error
	if err == nil {
		s.cache.Del("home") // 清除首页缓存
	}
	return err
}

// DeleteVod 删除视频
func (s *AdminService) DeleteVod(id int) error {
	err := s.db.Delete(&model.Vod{}, id).Error
	if err == nil {
		s.cache.Del("home") // 清除首页缓存
	}
	return err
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

// hhmmRe 校验 HH:MM 格式(时 0-23, 分 0-59)
var hhmmRe = regexp.MustCompile(`^([01]?\d|2[0-3]):[0-5]\d$`)

// normalizeCollectSchedule 校验并归一化规则的自动采集配置(保存层唯一入口, 保证入库数据合法且互斥):
//   - collect_timer(定时) 与 collect_interval(间隔) 互斥, 由前端"调度模式"决定, timer 非空时优先
//   - 校验 HH:MM 格式, 去重并补零归一, 非法返回错误
//   - collect_auto_range 限定 today/week/all, 空值默认 today
func normalizeCollectSchedule(c *model.Collect) error {
	c.CollectTimer = strings.TrimSpace(c.CollectTimer)
	if c.CollectTimer != "" {
		// 定时模式: 校验每个时间点并归一化为两位 HH:MM, 去重
		seen := map[string]bool{}
		clean := make([]string, 0)
		for _, p := range strings.Split(c.CollectTimer, ",") {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if !hhmmRe.MatchString(p) {
				return fmt.Errorf("定时时间格式错误: %q (应为 HH:MM, 如 02:00, 多个用逗号分隔)", p)
			}
			segs := strings.Split(p, ":")
			h, _ := strconv.Atoi(segs[0])
			m, _ := strconv.Atoi(segs[1])
			norm := fmt.Sprintf("%02d:%02d", h, m)
			if !seen[norm] {
				seen[norm] = true
				clean = append(clean, norm)
			}
		}
		c.CollectTimer = strings.Join(clean, ",")
		c.CollectInterval = 0 // 定时优先, 清空间隔避免歧义
	} else if c.CollectInterval > 0 {
		// 间隔模式(小时)
		if c.CollectInterval > 720 {
			c.CollectInterval = 720
		}
		c.CollectTimer = ""
	} else {
		// 不启用自动采集
		c.CollectTimer = ""
		c.CollectInterval = 0
	}
	// 范围归一化
	r := strings.TrimSpace(c.CollectAutoRange)
	if r != "today" && r != "week" && r != "all" {
		r = "today"
	}
	c.CollectAutoRange = r
	return nil
}

// SaveCollect 新增/更新采集规则
func (s *AdminService) SaveCollect(c *model.Collect) error {
	if c.CollectMid == 0 {
		c.CollectMid = 1
	}
	if c.CollectType == 0 {
		c.CollectType = 1
	}
	if err := normalizeCollectSchedule(c); err != nil {
		return err
	}
	if c.CollectID > 0 {
		// 先取出旧接口地址: cjflag = md5(collect_url), 地址变更后旧 cjflag 的分类绑定会静默失效,
		// 必须在同一事务内把 go_collect_bind 迁移到新 cjflag, 否则采集时 bindMap 全空、整批跳过。
		var old model.Collect
		oldURL := ""
		if err := s.db.First(&old, c.CollectID).Error; err == nil {
			oldURL = old.CollectURL
		}
		return s.db.Transaction(func(tx *gorm.DB) error {
			// Select 强制更新含零值字段(如 collect_opt=0 自动入库、collect_interval=0)
			if err := tx.Model(c).
				Select("CollectName", "CollectURL", "CollectType", "CollectMid", "CollectAppid",
					"CollectAppkey", "CollectParam", "CollectFilter", "CollectFilterFrom",
					"CollectFilterYear", "CollectFilterLang", "CollectFilterArea", "CollectFilterActor",
					"CollectOpt", "CollectSyncPicOpt", "CollectTypeBind",
					"CollectTimer", "CollectInterval", "CollectAutoRange").
				Updates(c).Error; err != nil {
				return err
			}
			return migrateCollectBinds(tx, oldURL, c.CollectURL)
		})
	}
	return s.db.Create(c).Error
}

// migrateCollectBinds 采集接口地址变更时, 把旧 cjflag 下的分类绑定迁移到新 cjflag
// (同步更新 cjflag 与 bind_key = cjflag_tid), 避免地址修改后旧绑定静默失效。
// 若新 cjflag 下已存在同一远程分类的绑定, 保留新绑定、删除旧记录(防止 bind_key 唯一键冲突)。
func migrateCollectBinds(tx *gorm.DB, oldURL, newURL string) error {
	oldURL = strings.TrimSpace(oldURL)
	newURL = strings.TrimSpace(newURL)
	if oldURL == "" || oldURL == newURL {
		return nil
	}
	oldFlag := model.CjFlag(oldURL)
	newFlag := model.CjFlag(newURL)
	if oldFlag == newFlag {
		return nil
	}
	var oldBinds []model.CollectBind
	if err := tx.Where("cjflag = ?", oldFlag).Find(&oldBinds).Error; err != nil {
		return err
	}
	if len(oldBinds) == 0 {
		return nil
	}
	var existRemote []int
	if err := tx.Model(&model.CollectBind{}).Where("cjflag = ?", newFlag).
		Pluck("remote_type_id", &existRemote).Error; err != nil {
		return err
	}
	existSet := make(map[int]bool, len(existRemote))
	for _, id := range existRemote {
		existSet[id] = true
	}
	for _, b := range oldBinds {
		if existSet[b.RemoteTypeID] {
			if err := tx.Delete(&model.CollectBind{}, b.ID).Error; err != nil {
				return err
			}
			continue
		}
		newKey := fmt.Sprintf("%s_%d", newFlag, b.RemoteTypeID)
		if err := tx.Model(&model.CollectBind{}).Where("id = ?", b.ID).
			Updates(map[string]interface{}{"cjflag": newFlag, "bind_key": newKey}).Error; err != nil {
			return err
		}
	}
	return nil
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
		err := s.db.Model(p).
			Select("PlayerName", "PlayerSort", "PlayerStatus", "PlayerFlag", "PlayerType", "PlayerCode", "PlayerParse", "PlayerInfo").
			Updates(p).Error
		if err == nil {
			model.RefreshPlayerCache()
		}
		return err
	}
	err := s.db.Create(p).Error
	if err == nil {
		model.RefreshPlayerCache()
	}
	return err
}

// DeletePlayer 删除播放器
func (s *AdminService) DeletePlayer(id int) error {
	err := s.db.Delete(&model.Player{}, id).Error
	if err == nil {
		model.RefreshPlayerCache()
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

// BatchVods 按选中 ID 批量操作视频: delete 删除 / audit 审核 / unaudit 待审 / move 移动分类
func (s *AdminService) BatchVods(ids []int, action string, typeID int) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("请先选择视频")
	}
	switch action {
	case "delete":
		res := s.db.Where("vod_id IN ?", ids).Delete(&model.Vod{})
		if res.Error != nil {
			return 0, res.Error
		}
		if res.RowsAffected > 0 {
			s.cache.Del("home")
		}
		return res.RowsAffected, nil
	case "audit", "unaudit":
		status := 1
		if action == "unaudit" {
			status = 0
		}
		res := s.db.Model(&model.Vod{}).Where("vod_id IN ?", ids).Update("vod_status", status)
		if res.Error != nil {
			return 0, res.Error
		}
		if res.RowsAffected > 0 {
			s.cache.Del("home")
		}
		return res.RowsAffected, nil
	case "move":
		if typeID <= 0 {
			return 0, errors.New("请选择目标分类")
		}
		res := s.db.Model(&model.Vod{}).Where("vod_id IN ?", ids).Update("type_id", typeID)
		if res.Error != nil {
			return 0, res.Error
		}
		if res.RowsAffected > 0 {
			s.cache.Del("home")
		}
		return res.RowsAffected, nil
	default:
		return 0, errors.New("不支持的操作")
	}
}

// ---------- 演员管理 ----------

// ActorQuery 演员查询参数
type ActorQuery struct {
	Keyword  string
	TypeID   int
	Status   int // -1=全部 0=待审 1=已审
	Sex      int // -1=全部 0=女 1=男 2=其他
	Sort     string
	Page     int
	PageSize int
}

// ListActors 演员列表
func (s *AdminService) ListActors(q ActorQuery) (*PageData, []model.Actor, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 || q.PageSize > 100 {
		q.PageSize = 20
	}
	db := s.db.Model(&model.Actor{})
	if q.TypeID > 0 {
		db = db.Where("type_id = ?", q.TypeID)
	}
	if q.Status >= 0 {
		db = db.Where("actor_status = ?", q.Status)
	}
	if q.Sex >= 0 {
		db = db.Where("actor_sex = ?", q.Sex)
	}
	if q.Keyword != "" {
		kw := "%" + strings.TrimSpace(q.Keyword) + "%"
		db = db.Where("actor_name LIKE ? OR actor_alias LIKE ?", kw, kw)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, nil, err
	}
	order := "actor_id DESC"
	switch q.Sort {
	case "hits":
		order = "actor_hits DESC"
	case "score":
		order = "actor_score DESC"
	case "name":
		order = "actor_name ASC"
	case "time":
		order = "actor_time DESC"
	}
	var list []model.Actor
	offset := (q.Page - 1) * q.PageSize
	if err := db.Order(order).Offset(offset).Limit(q.PageSize).Find(&list).Error; err != nil {
		return nil, nil, err
	}
	pd := &PageData{
		Page:     q.Page,
		PageSize: q.PageSize,
		Total:    total,
	}
	return pd, list, nil
}

// SaveActor 保存演员
func (s *AdminService) SaveActor(a *model.Actor) error {
	if a.ActorName == "" {
		return errors.New("演员名称不能为空")
	}
	if a.ActorID > 0 {
		return s.db.Save(a).Error
	}
	a.ActorTime = time.Now().Unix()
	a.ActorTimeAdd = time.Now().Unix()
	return s.db.Create(a).Error
}

// DeleteActor 删除演员
func (s *AdminService) DeleteActor(id int) error {
	return s.db.Delete(&model.Actor{}, id).Error
}

// ---------- 采集日志 ----------

// ListCollectLogs 采集日志列表
func (s *AdminService) ListCollectLogs(collectID int, status, action string, page, pageSize int) (*PageData, []model.CollectLog, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 30
	}
	db := s.db.Model(&model.CollectLog{})
	if collectID > 0 {
		db = db.Where("collect_id = ?", collectID)
	}
	if status != "" {
		db = db.Where("status = ?", status)
	}
	if action != "" {
		db = db.Where("action = ?", action)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, nil, err
	}
	var list []model.CollectLog
	offset := (page - 1) * pageSize
	if err := db.Order("id DESC").Offset(offset).Limit(pageSize).Find(&list).Error; err != nil {
		return nil, nil, err
	}
	pd := &PageData{
		Page:     page,
		PageSize: pageSize,
		Total:    total,
	}
	return pd, list, nil
}

// ClearCollectLogs 清空采集日志(keepDays>0 时只清 keepDays 天前的)
func (s *AdminService) ClearCollectLogs(keepDays int) (int64, error) {
	db := s.db.Model(&model.CollectLog{})
	if keepDays > 0 {
		cutoff := time.Now().AddDate(0, 0, -keepDays).Unix()
		db = db.Where("created_at < ?", cutoff)
	} else {
		// GORM 全局删除保护: 不带 WHERE 的 Delete 会报 "WHERE conditions required"
		db = db.Where("1 = 1")
	}
	res := db.Delete(&model.CollectLog{})
	return res.RowsAffected, res.Error
}

// ---------- 数据库管理 ----------

// TableInfo 表信息
type TableInfo struct {
	Name    string `json:"name"`
	Rows    int64  `json:"rows"`
	SizeMB  float64 `json:"size_mb"`
	Engine  string `json:"engine"`
}

// ListTables 列出所有表
func (s *AdminService) ListTables() ([]TableInfo, error) {
	var rows []struct {
		Name   string  `gorm:"column:Name"`
		Engine string  `gorm:"column:Engine"`
		Rows   int64   `gorm:"column:Rows"`
		DataMB float64 `gorm:"column:DataMB"`
	}
	err := s.db.Raw(`SELECT TABLE_NAME AS Name, ENGINE AS Engine, TABLE_ROWS AS Rows,
		ROUND(DATA_LENGTH/1024/1024, 2) AS DataMB
		FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = DATABASE() ORDER BY DATA_LENGTH DESC`).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	list := make([]TableInfo, len(rows))
	for i, r := range rows {
		list[i] = TableInfo{Name: r.Name, Rows: r.Rows, SizeMB: r.DataMB, Engine: r.Engine}
	}
	return list, nil
}

// OptimizeTable 优化表
func (s *AdminService) OptimizeTable(tableName string) error {
	return s.db.Exec("OPTIMIZE TABLE `" + tableName + "`").Error
}

// OptimizeAllTables 优化所有表
func (s *AdminService) OptimizeAllTables() (int, error) {
	tables, err := s.ListTables()
	if err != nil {
		return 0, err
	}
	count := 0
	for _, t := range tables {
		if err := s.OptimizeTable(t.Name); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}
