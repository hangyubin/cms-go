package service

import (
	"errors"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"iycms/internal/model"
	"iycms/internal/util"
)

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
		s.cache.InvalidateHome()
		s.cache.InvalidateTypes()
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
		s.cache.InvalidateHome()
		s.cache.InvalidateTypes()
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
	s.cache.InvalidateTypes()
	s.cache.InvalidateHome()
	return nil
}
