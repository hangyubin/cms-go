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
	"iycms/internal/util"
)

// Pipeline 数据管道: 分类映射 -> 去重 -> 批量入库
type Pipeline struct {
	db *gorm.DB
	mu sync.Mutex // 串行化分类创建, 防止并发 worker 重复建同名分类
}

func NewPipeline(db *gorm.DB) *Pipeline {
	return &Pipeline{db: db}
}

// SaveBatch 批量保存采集数据, 返回 (新增数, 更新数)
// bindMap 为全局绑定映射(苹果CMS模式): 远程分类ID -> 本地分类ID; 仅采集已绑定的条目
func (p *Pipeline) SaveBatch(items []VodRaw, bindMap map[int]int, rule *model.Collect) (int, int, error) {
	if len(items) == 0 {
		return 0, 0, nil
	}

	// 0. 应用采集过滤(参考苹果CMS): 播放源过滤/年份过滤
	items = applyFilters(items, rule)

	// 1. 解析分类(苹果CMS模式): 用远程分类ID查全局绑定表, 未绑定的条目跳过(不入库)
	if len(bindMap) == 0 {
		return 0, 0, nil
	}
	// 本地分类ID -> 父分类ID(用于 vod_type_1)
	typeParents, err := p.resolveTypeParents(bindMap)
	if err != nil {
		return 0, 0, err
	}

	// 2. 转换为 model.Vod
	vods := make([]*model.Vod, 0, len(items))
	typeKeyExists := map[string]struct{}{}
	for i := range items {
		it := &items[i]
		remoteTID := parseIntSafe(it.TypeID)
		tid, ok := bindMap[remoteTID]
		if !ok {
			continue // 远程分类未绑定, 跳过
		}
		v := vodFromRaw(it, tid, typeParents[tid])
		key := fmt.Sprintf("%d|%s|%s", v.TypeID, v.VodName, v.VodYear)
		if _, dup := typeKeyExists[key]; dup {
			continue
		}
		typeKeyExists[key] = struct{}{}
		vods = append(vods, v)
	}
	if len(vods) == 0 {
		return 0, 0, nil
	}

	// 3. 查询已存在记录做去重(取回旧播放源用于合并)
	exists := p.findExists(vods)

	// 4. 分组: 新增 / 更新
	now := time.Now().Unix()
	var toInsert []*model.Vod
	var toUpdate []*model.Vod
	for _, v := range vods {
		key := fmt.Sprintf("%d|%s|%s", v.TypeID, v.VodName, v.VodYear)
		if old, ok := exists[key]; ok {
			v.VodID = old.VodID
			v.VodTimeAdd = old.VodTimeAdd // 保留原始入库时间
			// 播放源合并(与 maccms 一致): 新播放组追加, 同名播放组替换地址, 保留本地手工添加的组
			v.VodPlayFrom, v.VodPlayURL = mergePlayGroups(old.VodPlayFrom, old.VodPlayURL, v.VodPlayFrom, v.VodPlayURL)
			v.VodPlayServer = rebuildServer(v.VodPlayFrom)
			toUpdate = append(toUpdate, v)
		} else {
			v.VodTimeAdd = now
			v.VodTime = now
			toInsert = append(toInsert, v)
		}
	}

	// 5. 批量写入
	added, updated := 0, 0
	if len(toInsert) > 0 {
		if err := p.db.CreateInBatches(toInsert, 200).Error; err != nil {
			return 0, 0, fmt.Errorf("批量插入失败: %w", err)
		}
		added = len(toInsert)
	}
	if len(toUpdate) > 0 {
		for _, v := range toUpdate {
			v.VodTime = now
			if err := p.updateVod(v); err != nil {
				return added, 0, err
			}
			updated++
		}
	}
	// 采集/新增成功, 立即失效首页缓存, 使前台即时反映新数据
	if added > 0 || updated > 0 {
		cache.Default.Del("home")
	}
	return added, updated, nil
}

// updateVod 按 map 强制更新(含零值), 避免结构体 Updates 跳过空字段导致旧值残留
func (p *Pipeline) updateVod(v *model.Vod) error {
	return p.db.Model(v).Updates(map[string]interface{}{
		"type_id":        v.TypeID,
		"type_id_1":      v.TypeID1,
		"vod_name":       v.VodName,
		"vod_sub":        v.VodSub,
		"vod_en":         v.VodEn,
		"vod_status":     v.VodStatus,
		"vod_letter":     v.VodLetter,
		"vod_class":      v.VodClass,
		"vod_pic":        v.VodPic,
		"vod_pic_thumb":  v.VodPicThumb,
		"vod_pic_slide":  v.VodPicSlide,
		"vod_actor":      v.VodActor,
		"vod_director":   v.VodDirector,
		"vod_writer":     v.VodWriter,
		"vod_blurb":      v.VodBlurb,
		"vod_remarks":    v.VodRemarks,
		"vod_area":       v.VodArea,
		"vod_lang":       v.VodLang,
		"vod_year":       v.VodYear,
		"vod_version":    v.VodVersion,
		"vod_state":      v.VodState,
		"vod_content":    v.VodContent,
		"vod_play_from":  v.VodPlayFrom,
		"vod_play_url":   v.VodPlayURL,
		"vod_play_server": v.VodPlayServer,
		"vod_play_note":  v.VodPlayNote,
		"vod_down_from":  v.VodDownFrom,
		"vod_down_url":   v.VodDownURL,
		"vod_douban_id":  v.VodDoubanID,
		"vod_score":      v.VodScore,
		"vod_score_all":  v.VodScoreAll,
		"vod_score_num":  v.VodScoreNum,
		"vod_serial":     v.VodSerial,
		"vod_isend":      v.VodIsend,
		"vod_total":      v.VodTotal,
		"vod_time":       v.VodTime,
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

// ensureTypes 确保分类存在, 返回 typeName -> typeID 与 typeID -> 父分类ID
// 加锁防止并发 worker 同时创建同名分类产生重复行
func (p *Pipeline) ensureTypes(items []VodRaw) (map[string]int, map[int]int, error) {
	result := map[string]int{}
	parents := map[int]int{}
	// 收集去重后的分类名
	names := map[string]struct{}{}
	for i := range items {
		if n := strings.TrimSpace(items[i].TypeName); n != "" {
			names[n] = struct{}{}
		}
	}
	if len(names) == 0 {
		return result, parents, nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	// 查询已有
	var types []model.Type
	if err := p.db.Where("type_mid = ? AND type_name IN ?", 1, keysOf(names)).Find(&types).Error; err != nil {
		return nil, nil, err
	}
	for _, t := range types {
		result[t.TypeName] = t.TypeID
		parents[t.TypeID] = t.TypePid
	}

	// 创建缺失分类
	var missNames []string
	for n := range names {
		if _, ok := result[n]; !ok {
			missNames = append(missNames, n)
		}
	}
	if len(missNames) > 0 {
		// 排序按父分类局部编号(与 BatchSaveTypes 规则一致): 同一父级下从已有最大值 +1 递增
		sortBase := map[int]int{} // pid -> 该父级下当前最大排序
		localSort := func(pid int) int {
			if _, ok := sortBase[pid]; !ok {
				var mx int
				p.db.Model(&model.Type{}).
					Where("type_pid = ? AND type_mid = 1", pid).
					Select("COALESCE(MAX(type_sort),0)").Scan(&mx)
				sortBase[pid] = mx
			}
			sortBase[pid]++
			return sortBase[pid]
		}
		guessParent := p.guessParentFunc()
		for _, n := range missNames {
			pid := guessParent(n)
			t := model.Type{
				TypeName: n,
				TypeEn:   slugify(n),
				TypeSort: localSort(pid),
				TypeMid:  1,
				TypePid:  pid,
				TypeStatus: 1,
			}
			if err := p.db.Create(&t).Error; err != nil {
				return nil, nil, err
			}
			result[n] = t.TypeID
			parents[t.TypeID] = pid
		}
	}
	return result, parents, nil
}

// resolveTypeParents 根据绑定映射中的本地分类ID, 查询其父分类ID(用于 vod_type_1)
func (p *Pipeline) resolveTypeParents(bindMap map[int]int) (map[int]int, error) {
	ids := make([]int, 0, len(bindMap))
	for _, id := range bindMap {
		if id > 0 {
			ids = append(ids, id)
		}
	}
	parents := map[int]int{}
	if len(ids) == 0 {
		return parents, nil
	}
	var types []model.Type
	if err := p.db.Where("type_id IN ?", ids).Find(&types).Error; err != nil {
		return nil, err
	}
	for _, t := range types {
		parents[t.TypeID] = t.TypePid
	}
	return parents, nil
}

// parseIntSafe 安全解析字符串为 int(失败返回 0)
func parseIntSafe(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// guessParentFunc 返回"分类名 -> 父分类ID"推断函数(与 maccms 标准分类体系对齐):
// 综艺类 → 综艺; 动漫/动画类 → 动漫; xx片 → 电影; xx剧 → 电视剧; 其余保持顶级
// 需在 p.mu 锁内调用(内部查询数据库)
func (p *Pipeline) guessParentFunc() func(string) int {
	var parents []model.Type
	p.db.Where("type_pid = 0 AND type_status = 1 AND type_name IN ?",
		[]string{"电影", "电视剧", "电视", "综艺", "动漫"}).Find(&parents)
	byName := map[string]int{}
	for _, t := range parents {
		byName[t.TypeName] = t.TypeID
	}
	pick := func(names ...string) int {
		for _, n := range names {
			if id, ok := byName[n]; ok {
				return id
			}
		}
		return 0
	}
	return func(name string) int {
		switch {
		case strings.Contains(name, "综艺"):
			return pick("综艺")
		case strings.Contains(name, "动漫"), strings.Contains(name, "动画"):
			return pick("动漫")
		case strings.Contains(name, "片"):
			return pick("电影")
		case strings.Contains(name, "剧"):
			return pick("电视剧", "电视")
		}
		return 0
	}
}

// findExists 查询已存在记录 (type_id, name, year), 返回 key -> 旧记录
// 带回旧播放源与入库时间, 供更新时合并播放组/保留 vod_time_add
func (p *Pipeline) findExists(vods []*model.Vod) map[string]*model.Vod {
	result := map[string]*model.Vod{}
	if len(vods) == 0 {
		return result
	}
	// 分批查询, 每批 200 条
	batch := 200
	for i := 0; i < len(vods); i += batch {
		end := i + batch
		if end > len(vods) {
			end = len(vods)
		}
		part := vods[i:end]
		var found []model.Vod
		p.db.Where("type_id IN ? AND vod_name IN ? AND vod_year IN ?",
			idsOf(part), namesOf(part), yearsOf(part)).
			Select("vod_id, type_id, vod_name, vod_year, vod_time_add, vod_play_from, vod_play_url, vod_play_server, vod_play_note").
			Find(&found)
		for idx := range found {
			f := found[idx]
			key := fmt.Sprintf("%d|%s|%s", f.TypeID, f.VodName, f.VodYear)
			result[key] = &f
		}
	}
	return result
}

// vodFromRaw 将采集原始数据转换为 Vod 模型
// parentID 为分类的父分类ID(顶级分类为 0), 与 maccms vod_type_1 语义一致
func vodFromRaw(r *VodRaw, typeID, parentID int) *model.Vod {
	now := time.Now().Unix()
	v := &model.Vod{
		TypeID:      typeID,
		TypeID1:     parentID,
		VodName:     r.VodName,
		VodSub:      r.VodSub,
		VodEn:       r.VodEn,
		VodStatus:   1,
		VodLetter:   letterOf(r.VodName),
		VodClass:    r.Class,
		VodPic:      r.Pic,
		VodPicThumb: r.PicThumb,
		VodPicSlide: r.PicSlide,
		VodActor:    r.Actor,
		VodDirector: r.Director,
		VodWriter:   r.Writer,
		VodBlurb:    r.Blurb,
		VodRemarks:  r.Remarks,
		VodArea:     r.Area,
		VodLang:     r.Lang,
		VodYear:     r.Year,
		VodVersion:  r.Version,
		VodState:    r.State,
		VodContent:  r.Content,
		VodPlayFrom: r.PlayFrom,
		VodPlayURL:  r.PlayURL,
		VodPlayServer: rebuildServer(r.PlayFrom),
		VodDownFrom: r.DownFrom,
		VodDownURL:  r.DownURL,
		VodDoubanID: r.DoubanID,
		VodTime:     now,
		VodTimeAdd:  now,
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

// keysOf / idsOf / namesOf / yearsOf 辅助提取
func keysOf(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func idsOf(vods []*model.Vod) []int {
	out := make([]int, 0, len(vods))
	for _, v := range vods {
		out = append(out, v.TypeID)
	}
	return out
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

// slugify 生成完整拼音(中文 -> 拼音, 英文/数字保留)
func slugify(name string) string {
	if name == "" {
		return "other"
	}
	return util.Slugify(name)
}
