package collector

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"iycms/internal/cache"
	"iycms/internal/model"
)

// Pipeline 数据管道: 分类映射 -> 去重 -> 批量入库
type Pipeline struct {
	db *gorm.DB
	mu sync.Mutex // 串行化分类创建, 防止并发 worker 重复建同名分类
}

func NewPipeline(db *gorm.DB) *Pipeline {
	return &Pipeline{db: db}
}

// VodSaveItem 单条影片的采集处理结果(苹果CMS式逐条实时日志)
type VodSaveItem struct {
	Name     string `json:"name"`                // 影片名
	Status   string `json:"status"`              // added=新增 updated=更新 skipped=跳过(未绑定/失效/重复)
	TypeName string `json:"type_name,omitempty"` // 本地分类名
}

// vodUpdate 待更新影片: 新采集数据 v + 旧记录 old(更新时空值保留旧值)
type vodUpdate struct {
	v   *model.Vod
	old *model.Vod
}

// exactKey 去重/匹配主键: 分类|片名|年份(两端 trim, 避免空白导致匹配失败)
func exactKey(tid int, name, year string) string {
	return fmt.Sprintf("%d|%s|%s", tid, strings.TrimSpace(name), strings.TrimSpace(year))
}

// nameKey 片名兜底匹配键: 分类|片名(跨站年份缺失时用)
func nameKey(tid int, name string) string {
	return fmt.Sprintf("%d|%s", tid, strings.TrimSpace(name))
}

// SaveBatch 批量保存采集数据, 返回 (新增数, 更新数, 跳过数, 逐条影片处理明细)
// bindMap 为全局绑定映射(苹果CMS模式): 远程分类ID -> 本地分类ID; 仅采集已绑定的条目
// 跳过数 = 因未绑定本地分类(或绑定的分类已失效/页内重复)而未入库的条目数
// 逐条明细用于苹果CMS式采集过程日志(每条影片一行: 片名/处理结果/分类)
func (p *Pipeline) SaveBatch(items []VodRaw, bindMap map[int]int, rule *model.Collect) (int, int, int, []VodSaveItem, error) {
	if len(items) == 0 {
		return 0, 0, 0, nil, nil
	}

	// 0. 应用采集过滤(参考苹果CMS): 播放源过滤/年份过滤
	items = applyFilters(items, rule)

	// 0.1 合并规则(可配置, 默认开启): 不同资源站重名影片合并为一条、按 flag 追加播放线路,
	//     不同线路由不同播放器承载(电影天堂 dyttm3u8 / 非凡 ffm3u8 等), 与苹果CMS一致。
	//       mergeOn    = 是否合并: false 时一律新增, 不查库去重合并
	//       mergeLoose = 匹配方式: true=宽松(分类+片名, 忽略年份); false=精确(分类+片名+年份, 空年份兜底)
	//       mergeKeep  = 空值保留: true=新值为空保留旧值(防多站互覆盖); false=新值(含空)覆盖旧值
	mergeOn, mergeLoose, mergeKeep := true, false, true
	if rule != nil {
		mergeOn = rule.CollectMerge != 0
		mergeLoose = rule.CollectMergeMode != 0
		mergeKeep = rule.CollectMergeKeep != 0
	}

	// 1. 解析分类(苹果CMS模式): 用远程分类ID查全局绑定表, 未绑定的条目跳过(不入库)
	if len(bindMap) == 0 {
		return 0, 0, len(items), skipItems(items), nil // 全部未绑定, 全部跳过
	}
	// 本地分类ID -> 父分类ID(用于 vod_type_1); 仅真实存在的分类才有映射, 兼作有效性校验
	typeParents, typeNames, err := p.resolveTypeParents(bindMap)
	if err != nil {
		return 0, 0, 0, nil, err
	}
	if len(typeParents) == 0 {
		return 0, 0, len(items), skipItems(items), nil // 绑定的本地分类全部失效(如分类表重建), 全部跳过
	}

	// 2. 转换为 model.Vod
	vods := make([]*model.Vod, 0, len(items))
	vodRaws := make([]VodRaw, 0, len(items)) // 与 vods 对齐, 供更新时判断字段是否真实来自采集源
	results := make([]VodSaveItem, 0, len(items))
	typeKeyExists := map[string]struct{}{}
	skipped := 0
	for i := range items {
		it := &items[i]
		remoteTID := parseIntSafe(it.TypeID)
		tid, ok := bindMap[remoteTID]
		if !ok {
			skipped++ // 远程分类未绑定, 跳过
			results = append(results, VodSaveItem{Name: it.VodName, Status: "skipped"})
			continue
		}
		// 绑定指向的本地分类必须真实存在(防御: 失效绑定不入库, 避免分类显示为数字编号)
		if _, valid := typeParents[tid]; !valid {
			skipped++ // 绑定失效, 跳过
			results = append(results, VodSaveItem{Name: it.VodName, Status: "skipped"})
			continue
		}
		v := vodFromRaw(it, tid, typeParents[tid])
		key := exactKey(v.TypeID, v.VodName, v.VodYear)
		if _, dup := typeKeyExists[key]; dup {
			skipped++ // 页内重复(同分类同片名同年份), 跳过
			results = append(results, VodSaveItem{Name: it.VodName, Status: "skipped", TypeName: typeNames[tid]})
			continue
		}
		typeKeyExists[key] = struct{}{}
		vods = append(vods, v)
		vodRaws = append(vodRaws, *it)
	}
	if len(vods) == 0 {
		return 0, 0, skipped, results, nil
	}

	// 3. 查询已存在记录做去重(仅合并开启时查库; 关闭时全部按新增处理, 不产生跨站合并)
	exists := map[string]*model.Vod{}
	nameLookup := map[string]*model.Vod{}
	if mergeOn {
		exists = p.findExists(vods)
		// 3.1 片名兜底匹配: 精确键未命中的按 分类+片名 查库, 供精确/宽松两种模式使用。
		//     - 精确模式(默认): 仅任一方年份为空才合并, 避免误合并翻拍(凶火 1984/2022)
		//     - 宽松模式: 同名即合并, 忽略年份差异(适用于跨站年份写法不统一的站点)
		var unmatched []*model.Vod
		for _, v := range vods {
			if _, ok := exists[exactKey(v.TypeID, v.VodName, v.VodYear)]; !ok {
				unmatched = append(unmatched, v)
			}
		}
		nameLookup = p.findExistsByName(unmatched)
	}

	// 4. 分组: 新增 / 更新
	now := time.Now().Unix()
	var toInsert []*model.Vod
	var toUpdate []vodUpdate
	for i, v := range vods {
		raw := vodRaws[i]
		var old *model.Vod
		if mergeOn {
			if o, ok := exists[exactKey(v.TypeID, v.VodName, v.VodYear)]; ok {
				old = o
			} else if o, ok := nameLookup[nameKey(v.TypeID, v.VodName)]; ok {
				// 精确模式: 仅任一方年份为空才合并(避免误合并翻拍); 宽松模式: 同名即合并
				if mergeLoose || o.VodYear == "" || v.VodYear == "" {
					old = o
				}
			}
		}
		if old != nil {
			v.VodID = old.VodID
			v.VodTimeAdd = old.VodTimeAdd // 保留原始入库时间
			// 播放源合并(与 maccms 一致): 新播放组追加, 同名播放组替换地址, 保留本地手工添加的组
			v.VodPlayFrom, v.VodPlayURL = mergePlayGroups(old.VodPlayFrom, old.VodPlayURL, v.VodPlayFrom, v.VodPlayURL)
			v.VodPlayServer = rebuildServer(v.VodPlayFrom)
			// 源未提供简介时, 保留已有真实简介(避免兜底生成文案覆盖) —— 仅空值保留开启时生效
			if mergeKeep && strings.TrimSpace(raw.Content) == "" && strings.TrimSpace(raw.Blurb) == "" && old.VodContent != "" {
				v.VodContent = old.VodContent
			}
			toUpdate = append(toUpdate, vodUpdate{v: v, old: old})
		} else {
			v.VodTimeAdd = now
			v.VodTime = now
			toInsert = append(toInsert, v)
		}
	}

	// 5. 采集图片到本地(规则开启时): 下载封面/缩略图/轮播图, 失败保留远程地址不影响前台显示
	if rule != nil && rule.CollectSyncPicOpt == 1 {
		all := make([]*model.Vod, 0, len(toInsert)+len(toUpdate))
		all = append(all, toInsert...)
		for _, u := range toUpdate {
			all = append(all, u.v)
		}
		downloadVodPics(all)
	}

	// 6. 批量写入
	added, updated := 0, 0
	if len(toInsert) > 0 {
		if err := p.db.CreateInBatches(toInsert, 200).Error; err != nil {
			return 0, 0, skipped, results, fmt.Errorf("批量插入失败: %w", err)
		}
		added = len(toInsert)
		for _, v := range toInsert {
			results = append(results, VodSaveItem{Name: v.VodName, Status: "added", TypeName: typeNames[v.TypeID]})
		}
	}
	if len(toUpdate) > 0 {
		for _, u := range toUpdate {
			u.v.VodTime = now
			if err := p.updateVod(u.v, u.old, mergeKeep); err != nil {
				return added, updated, skipped, results, err
			}
			updated++
			results = append(results, VodSaveItem{Name: u.v.VodName, Status: "updated", TypeName: typeNames[u.v.TypeID]})
		}
	}
	// 采集/新增成功, 立即失效首页缓存, 使前台即时反映新数据
	if added > 0 || updated > 0 {
		cache.Default.InvalidateHome()
	}
	return added, updated, skipped, results, nil
}

// skipItems 全部条目跳过(未绑定/绑定全失效)时的逐条明细
func skipItems(items []VodRaw) []VodSaveItem {
	out := make([]VodSaveItem, 0, len(items))
	for i := range items {
		out = append(out, VodSaveItem{Name: items[i].VodName, Status: "skipped"})
	}
	return out
}

// updateVod 更新已存在影片: 采集来源非空字段覆盖旧值。
// keep=true(默认): 采集为空的字段保留旧值, 多站采集时第二站未返回的演员/封面/简介等
//                  不会把第一站已有的好数据清空。
// keep=false(规则"空值保留"关闭): 新值(含空)一律覆盖旧值。
// 不更新的字段(保留后台手工编辑与运营统计):
//   - 手工编辑: vod_status(上下架/审核)、vod_color、vod_tag、vod_recommend、vod_points、
//     group_id、vod_play_note、vod_plot / vod_plot_name / vod_plot_detail
//   - 运营统计(由前台播放/投票维护, 采集不得覆盖): vod_hits*、vod_up、vod_down、
//     vod_time_hits、vod_time_make
//
// 新增记录走 Create, 上述字段在 vodFromRaw 中为零值, 由 DB 默认值兜底, 不受影响。
func (p *Pipeline) updateVod(v, old *model.Vod, keep bool) error {
	// nz: keep=true 时新值非空用新值、否则保留旧值; keep=false 时一律用新值
	nz := func(newV, oldV string) string {
		if !keep {
			return newV
		}
		if strings.TrimSpace(newV) != "" {
			return newV
		}
		return oldV
	}
	// nzi: 数值型同理(评分为 0 表示源未提供; keep=true 时保留旧值)
	nzi := func(newV, oldV int) int {
		if !keep {
			return newV
		}
		if newV != 0 {
			return newV
		}
		return oldV
	}
	return p.db.Model(v).Updates(map[string]interface{}{
		"type_id":         v.TypeID,
		"type_id_1":       v.TypeID1,
		"vod_name":        nz(v.VodName, old.VodName),
		"vod_sub":         nz(v.VodSub, old.VodSub),
		"vod_en":          nz(v.VodEn, old.VodEn),
		"vod_letter":      nz(v.VodLetter, old.VodLetter),
		"vod_class":       nz(v.VodClass, old.VodClass),
		"vod_pic":         nz(v.VodPic, old.VodPic),
		"vod_pic_thumb":   nz(v.VodPicThumb, old.VodPicThumb),
		"vod_pic_slide":   nz(v.VodPicSlide, old.VodPicSlide),
		"vod_actor":       nz(v.VodActor, old.VodActor),
		"vod_director":    nz(v.VodDirector, old.VodDirector),
		"vod_writer":      nz(v.VodWriter, old.VodWriter),
		"vod_blurb":       nz(v.VodBlurb, old.VodBlurb),
		"vod_remarks":     nz(v.VodRemarks, old.VodRemarks),
		"vod_area":        nz(v.VodArea, old.VodArea),
		"vod_lang":        nz(v.VodLang, old.VodLang),
		"vod_year":        nz(v.VodYear, old.VodYear),
		"vod_version":     nz(v.VodVersion, old.VodVersion),
		"vod_state":       nz(v.VodState, old.VodState),
		"vod_content":     v.VodContent, // 已在 SaveBatch 处理: 源无简介时保留旧值
		"vod_play_from":   v.VodPlayFrom,
		"vod_play_url":    v.VodPlayURL,
		"vod_play_server": v.VodPlayServer,
		"vod_down_from":   nz(v.VodDownFrom, old.VodDownFrom),
		"vod_down_url":    nz(v.VodDownURL, old.VodDownURL),
		"vod_douban_id":   nz(v.VodDoubanID, old.VodDoubanID),
		"vod_score":       nzi(v.VodScore, old.VodScore),
		"vod_score_all":   nzi(v.VodScoreAll, old.VodScoreAll),
		"vod_score_num":   nzi(v.VodScoreNum, old.VodScoreNum),
		"vod_serial":      nzi(v.VodSerial, old.VodSerial),
		"vod_isend":       nzi(v.VodIsend, old.VodIsend),
		"vod_total":       nzi(v.VodTotal, old.VodTotal),
		"vod_time":        v.VodTime,
	}).Error
}

// mergePlayGroups 播放源合并(与 maccms uprule 逻辑对齐):
//   - 本地已有的同名播放组: 用采集地址替换(地址不同时)
//   - 本地没有的播放组: 追加到末尾
//   - 采集数据为空时保留本地全部播放源
func mergePlayGroups(oldFrom, oldURL, newFrom, newURL string) (string, string) {
	if newFrom == "" || newURL == "" {
		return oldFrom, oldURL
	}
	if oldFrom == "" || oldURL == "" {
		return newFrom, newURL
	}
	if oldFrom == newFrom && oldURL == newURL {
		return oldFrom, oldURL
	}
	oldFs := strings.Split(oldFrom, "$$$")
	oldUs := strings.Split(oldURL, "$$$")
	newFs := strings.Split(newFrom, "$$$")
	newUs := strings.Split(newURL, "$$$")
	for i, nf := range newFs {
		if nf == "" || i >= len(newUs) {
			continue
		}
		nu := strings.TrimSuffix(newUs[i], "#")
		if nu == "" {
			continue
		}
		idx := -1
		for j, of := range oldFs {
			if of == nf {
				idx = j
				break
			}
		}
		if idx == -1 {
			oldFs = append(oldFs, nf)
			oldUs = append(oldUs, nu)
		} else if oldUs[idx] != nu {
			oldUs[idx] = nu
		}
	}
	return strings.Join(oldFs, "$$$"), strings.Join(oldUs, "$$$")
}

// rebuildServer 按播放组数量生成 server 串(资源库无 server 信息, 统一为 no)
func rebuildServer(playFrom string) string {
	if playFrom == "" {
		return ""
	}
	n := len(strings.Split(playFrom, "$$$"))
	if n <= 1 {
		return "no"
	}
	return strings.Repeat("no$$$", n-1) + "no"
}

// applyFilters 应用采集过滤规则(参考苹果CMS的过滤采集):
//   - 默认只保留 m3u8 播放源(过滤非 m3u8 线路, 避免采集到无法播放的点播直链)
//   - CollectFilterFrom: 播放源过滤, 仅保留指定 flag 的播放源(逗号分隔); 过滤后无播放源则丢弃。
//     留空时默认只保留 m3u8 线路; 填写 * 表示不过滤(保留全部播放源)。
//   - CollectFilterYear: 年份过滤, 仅采集指定年份(逗号分隔, 支持范围 2020-2023)
//   - CollectOpt = 1 时在 worker 层跳过入库(仅测试), 此处不重复处理
func applyFilters(items []VodRaw, rule *model.Collect) []VodRaw {
	if rule == nil {
		return items
	}
	out := make([]VodRaw, 0, len(items))
	for _, it := range items {
		// 年份过滤
		if !passYearFilter(it.Year, rule.CollectFilterYear) {
			continue
		}
		// 语言过滤(逗号分隔, 命中任一则保留; 空串不过滤)
		if !passListFilter(it.Lang, rule.CollectFilterLang) {
			continue
		}
		// 地区过滤
		if !passListFilter(it.Area, rule.CollectFilterArea) {
			continue
		}
		// 演员关键词过滤(命中任一关键词则丢弃)
		if !passActorFilter(it.Actor, rule.CollectFilterActor) {
			continue
		}
		// 播放源过滤(默认仅保留 m3u8)
		it2, ok := filterPlayFrom(it, rule.CollectFilterFrom)
		if !ok {
			continue
		}
		out = append(out, it2)
	}
	return out
}

// passListFilter 通用列表过滤(语言/地区): 空串不过滤; 命中任一值则保留
func passListFilter(value, filter string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return true
	}
	value = strings.TrimSpace(value)
	for _, raw := range strings.Split(filter, ",") {
		if s := strings.TrimSpace(raw); s != "" && value == s {
			return true
		}
	}
	return false
}

// passActorFilter 演员关键词过滤: 空串不过滤; 命中任一关键词(演员名包含)则丢弃
func passActorFilter(actor, filter string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return true
	}
	for _, raw := range strings.Split(filter, ",") {
		kw := strings.TrimSpace(raw)
		if kw != "" && strings.Contains(actor, kw) {
			return false
		}
	}
	return true
}

// passYearFilter 年份过滤: 空串不过滤; 逗号分隔多个年份或范围
func passYearFilter(year, filter string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return true
	}
	year = strings.TrimSpace(year)
	for _, raw := range strings.Split(filter, ",") {
		seg := strings.TrimSpace(raw)
		if seg == "" {
			continue
		}
		// 范围: 2020-2023
		if strings.Contains(seg, "-") {
			parts := strings.SplitN(seg, "-", 2)
			lo := strings.TrimSpace(parts[0])
			hi := strings.TrimSpace(parts[1])
			if lo != "" && hi != "" && year >= lo && year <= hi {
				return true
			}
		} else if year == seg {
			return true
		}
	}
	return false
}

// filterPlayFrom 播放源过滤:
//   - filterFrom 为空: 默认只保留 m3u8 线路(过滤非 m3u8 点播直链, 避免无法播放)
//   - filterFrom 为 "*": 不过滤, 保留全部播放源
//   - 否则: 仅保留 filterFrom 中指定的 flag(逗号分隔)
//
// 返回 (过滤后的条目, 是否保留); 过滤后无播放源则丢弃
func filterPlayFrom(it VodRaw, filterFrom string) (VodRaw, bool) {
	filterFrom = strings.TrimSpace(filterFrom)
	if it.PlayFrom == "" {
		// 无播放源信息, 无法判断, 保留(交由后续逻辑)
		return it, true
	}
	// 通配: 保留全部
	if filterFrom == "*" {
		return it, true
	}

	froms := strings.Split(it.PlayFrom, "$$$")
	urls := strings.Split(it.PlayURL, "$$$")

	// 构建过滤函数: 空串 -> 只保留 m3u8; 否则按指定 flag
	keep := func(flag, url string) bool {
		if filterFrom != "" {
			for _, f := range strings.Split(filterFrom, ",") {
				if strings.TrimSpace(f) == flag {
					return true
				}
			}
			return false
		}
		// 默认: 只保留 m3u8
		return isM3U8(flag, url)
	}

	var nf, nu []string
	for i, f := range froms {
		u := ""
		if i < len(urls) {
			u = urls[i]
		}
		if keep(f, u) {
			nf = append(nf, f)
			nu = append(nu, u)
		}
	}
	if len(nf) == 0 {
		return it, false
	}
	it.PlayFrom = strings.Join(nf, "$$$")
	it.PlayURL = strings.Join(nu, "$$$")
	return it, true
}

// isM3U8 判断播放源是否为 m3u8 类型: flag 含 "m3u8" 或播放地址以 .m3u8 结尾
func isM3U8(flag, url string) bool {
	if strings.Contains(strings.ToLower(flag), "m3u8") {
		return true
	}
	u := strings.ToLower(strings.TrimSpace(url))
	// 去掉可能的查询参数/片段
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	return strings.HasSuffix(u, ".m3u8")
}

// resolveTypeParents 根据绑定映射中的本地分类ID, 查询其父分类ID(用于 vod_type_1)与分类名(用于过程日志)
// 仅真实存在的分类才会返回映射, 兼作绑定有效性校验
func (p *Pipeline) resolveTypeParents(bindMap map[int]int) (map[int]int, map[int]string, error) {
	ids := make([]int, 0, len(bindMap))
	for _, id := range bindMap {
		if id > 0 {
			ids = append(ids, id)
		}
	}
	parents := map[int]int{}
	names := map[int]string{}
	if len(ids) == 0 {
		return parents, names, nil
	}
	var types []model.Type
	if err := p.db.Where("type_id IN ?", ids).Find(&types).Error; err != nil {
		return nil, nil, err
	}
	for _, t := range types {
		parents[t.TypeID] = t.TypePid
		names[t.TypeID] = t.TypeName
	}
	return parents, names, nil
}

// parseIntSafe 安全解析字符串为 int(失败返回 0)
func parseIntSafe(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// findExists 查询已存在记录 (type_id, name, year), 返回 exactKey -> 旧记录(全字段)。
// 取回全字段供更新时空值保留旧值(演员/封面/简介等)与合并播放组。
func (p *Pipeline) findExists(vods []*model.Vod) map[string]*model.Vod {
	result := map[string]*model.Vod{}
	if len(vods) == 0 {
		return result
	}
	// 先按匹配键去重, 再按 type_id 分组查询: 避免三个 IN 列表的笛卡尔积扫描
	// (type_id IN ... AND vod_name IN ... AND vod_year IN ... 会匹配任意组合,
	//  既放大扫描行数, 也可能返回键不匹配的行; 改为 type_id = ? 后, 笛卡尔积被限制在单个分类内, 大幅缩小范围)。
	seen := map[string]struct{}{}
	byType := map[int][]*model.Vod{}
	for _, v := range vods {
		key := exactKey(v.TypeID, v.VodName, v.VodYear)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		byType[v.TypeID] = append(byType[v.TypeID], v)
	}
	const batch = 200 // 单分类内分批, 避免 name/year 列表过长导致 SQL 过大
	for tid, list := range byType {
		for i := 0; i < len(list); i += batch {
			end := i + batch
			if end > len(list) {
				end = len(list)
			}
			part := list[i:end]
			var found []model.Vod
			p.db.Where("type_id = ? AND vod_name IN ? AND vod_year IN ?",
				tid, namesOf(part), yearsOf(part)).
				Find(&found)
			for idx := range found {
				f := found[idx]
				result[exactKey(f.TypeID, f.VodName, f.VodYear)] = &f
			}
		}
	}
	return result
}

// findExistsByName 按 分类+片名 查询已存在记录, 返回 nameKey -> 旧记录(全字段)。
// 用于跨站年份兜底匹配: 精确键未命中时, 若任一方年份为空则视为同片合并。
func (p *Pipeline) findExistsByName(vods []*model.Vod) map[string]*model.Vod {
	result := map[string]*model.Vod{}
	if len(vods) == 0 {
		return result
	}
	seen := map[string]struct{}{}
	byType := map[int][]*model.Vod{}
	for _, v := range vods {
		k := nameKey(v.TypeID, v.VodName)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		byType[v.TypeID] = append(byType[v.TypeID], v)
	}
	const batch = 200
	for tid, list := range byType {
		for i := 0; i < len(list); i += batch {
			end := i + batch
			if end > len(list) {
				end = len(list)
			}
			part := list[i:end]
			var found []model.Vod
			p.db.Where("type_id = ? AND vod_name IN ?", tid, namesOf(part)).
				Find(&found)
			for idx := range found {
				f := found[idx]
				k := nameKey(f.TypeID, f.VodName)
				if _, ok := result[k]; !ok {
					result[k] = &f
				}
			}
		}
	}
	return result
}

// vodFromRaw 将采集原始数据转换为 Vod 模型
// parentID 为分类的父分类ID(顶级分类为 0), 与 maccms vod_type_1 语义一致
func vodFromRaw(r *VodRaw, typeID, parentID int) *model.Vod {
	now := time.Now().Unix()
	v := &model.Vod{
		TypeID:        typeID,
		TypeID1:       parentID,
		VodName:       r.VodName,
		VodSub:        r.VodSub,
		VodEn:         r.VodEn,
		VodStatus:     1,
		VodLetter:     letterOf(r.VodName),
		VodClass:      r.Class,
		VodPic:        r.Pic,
		VodPicThumb:   r.PicThumb,
		VodPicSlide:   r.PicSlide,
		VodActor:      r.Actor,
		VodDirector:   r.Director,
		VodWriter:     r.Writer,
		VodBlurb:      r.Blurb,
		VodRemarks:    r.Remarks,
		VodArea:       r.Area,
		VodLang:       r.Lang,
		VodYear:       r.Year,
		VodVersion:    r.Version,
		VodState:      r.State,
		VodContent:    r.Content,
		VodPlayFrom:   r.PlayFrom,
		VodPlayURL:    r.PlayURL,
		VodPlayServer: rebuildServer(r.PlayFrom),
		VodDownFrom:   r.DownFrom,
		VodDownURL:    r.DownURL,
		VodDoubanID:   r.DoubanID,
		VodTime:       now,
		VodTimeAdd:    now,
	}
	// 评分兼容浮点(如 "8.5"), 四舍五入存整数
	if f, err := strconv.ParseFloat(strings.TrimSpace(r.Score), 64); err == nil && f > 0 {
		v.VodScore = int(f + 0.5)
		if v.VodScore > 10 {
			v.VodScore = 10
		}
		v.VodScoreAll = v.VodScore
		v.VodScoreNum = 1
	}
	// 集数: 数字则直取, 否则统计播放地址集数兜底
	if n, err := strconv.Atoi(strings.TrimSpace(r.Serial)); err == nil && n > 0 {
		v.VodSerial = n
	} else if r.PlayURL != "" {
		first := strings.SplitN(r.PlayURL, "$$$", 2)[0]
		v.VodSerial = strings.Count(first, "#") + 1
	}
	if r.IsEnd == "1" || strings.Contains(r.State, "完结") {
		v.VodIsend = 1
		v.VodTotal = v.VodSerial
	}
	// 时间兼容两种格式: UNIX 时间戳 / "2006-01-02 15:04:05"
	if s := strings.TrimSpace(r.TimeAdd); s != "" {
		if t, err := strconv.ParseInt(s, 10, 64); err == nil && t > 0 {
			v.VodTimeAdd = t
		} else if t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local); err == nil {
			v.VodTimeAdd = t.Unix()
		} else if t, err := time.ParseInLocation("2006-01-02", s, time.Local); err == nil {
			v.VodTimeAdd = t.Unix()
		}
	}
	// 简介兜底: 资源站部分分类(如短剧)不返回 content/blurb, 用已知字段组装, 避免详情页空白
	if v.VodContent == "" && v.VodBlurb == "" {
		v.VodContent = fallbackDesc(r)
	}
	truncateVod(v)
	return v
}

// truncateVod 按数据库列长度截断 VARCHAR 字段, 防止超长 URL/名称导致 "Data too long" 报错
// 注意: 长度须与数据库实际列定义一致(见 model/vod.go 的 size 标注)
func truncateVod(v *model.Vod) {
	// trunc 按字节数安全截断: 若截断点落在多字节字符中间, 回退到上一个完整字符边界,
	// 避免产生非法 UTF-8 字节序列导致 "Incorrect string value" 报错。
	trunc := func(s string, n int) string {
		if len(s) <= n {
			return s
		}
		cut := s[:n]
		// 回退到最近的有效 UTF-8 边界
		for len(cut) > 0 && !utf8.ValidString(cut) {
			cut = cut[:len(cut)-1]
		}
		return cut
	}
	v.VodName = trunc(v.VodName, 255)
	v.VodSub = trunc(v.VodSub, 255)
	v.VodEn = trunc(v.VodEn, 255)
	v.VodLetter = trunc(v.VodLetter, 10)
	v.VodColor = trunc(v.VodColor, 10)
	v.VodTag = trunc(v.VodTag, 255)
	v.VodClass = trunc(v.VodClass, 255)
	v.VodPic = trunc(v.VodPic, 500)
	v.VodPicThumb = trunc(v.VodPicThumb, 500)
	v.VodPicSlide = trunc(v.VodPicSlide, 500)
	v.VodActor = trunc(v.VodActor, 500)
	v.VodDirector = trunc(v.VodDirector, 500)
	v.VodWriter = trunc(v.VodWriter, 255)
	v.VodBlurb = trunc(v.VodBlurb, 500)
	v.VodRemarks = trunc(v.VodRemarks, 255)
	v.VodArea = trunc(v.VodArea, 50)
	v.VodLang = trunc(v.VodLang, 20)
	v.VodYear = trunc(v.VodYear, 10)
	v.VodVersion = trunc(v.VodVersion, 20)
	v.VodState = trunc(v.VodState, 20)
	v.VodDoubanID = trunc(v.VodDoubanID, 30)
}

// GenFallbackDesc 对外暴露的简介兜底生成(存量数据修复用)
func GenFallbackDesc(r *VodRaw) string { return fallbackDesc(r) }

// fallbackDesc 用已知字段组装基础简介(仅当资源站未提供任何简介时)
func fallbackDesc(r *VodRaw) string {
	var b strings.Builder
	b.WriteString("《")
	b.WriteString(strings.TrimSpace(r.VodName))
	b.WriteString("》")
	if y := strings.TrimSpace(r.Year); y != "" {
		b.WriteString("是一部")
		b.WriteString(y)
		b.WriteString("年")
	} else {
		b.WriteString("是一部")
	}
	if a := strings.TrimSpace(r.Area); a != "" {
		b.WriteString(a)
		b.WriteString("拍摄的")
	}
	if c := strings.TrimSpace(r.Class); c != "" {
		first := strings.Split(c, ",")[0]
		b.WriteString(strings.TrimSpace(first))
		b.WriteString("题材")
	}
	b.WriteString("作品。")
	if d := strings.TrimSpace(r.Director); d != "" {
		b.WriteString("由")
		b.WriteString(d)
		b.WriteString("执导, ")
	}
	if a := strings.TrimSpace(r.Actor); a != "" {
		b.WriteString(strings.TrimSpace(a))
		b.WriteString("等联袂出演。")
	} else if strings.TrimSpace(r.Director) != "" {
		b.WriteString(" ")
	}
	if rm := strings.TrimSpace(r.Remarks); rm != "" {
		b.WriteString("目前")
		b.WriteString(rm)
		b.WriteString("。")
	}
	return b.String()
}

func namesOf(vods []*model.Vod) []string {
	out := make([]string, 0, len(vods))
	for _, v := range vods {
		out = append(out, v.VodName)
	}
	return out
}

func yearsOf(vods []*model.Vod) []string {
	out := make([]string, 0, len(vods))
	for _, v := range vods {
		out = append(out, v.VodYear)
	}
	return out
}

// letterOf 取视频名首字母(A-Z, 数字/其他为 0)
func letterOf(name string) string {
	if name == "" {
		return "0"
	}
	runes := []rune(name)
	first := runes[0]
	if first >= 'A' && first <= 'Z' {
		return string(first)
	}
	if first >= 'a' && first <= 'z' {
		return strings.ToUpper(string(first))
	}
	if first >= '0' && first <= '9' {
		return string(first)
	}
	return "0"
}
