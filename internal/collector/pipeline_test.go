package collector

import (
	"testing"

	"iycms/internal/model"
	"iycms/internal/testutil"
)

func TestMergePlayGroups(t *testing.T) {
	tests := []struct {
		name    string
		oldFrom string
		oldURL  string
		newFrom string
		newURL  string
		wantF   string
		wantU   string
	}{
		{name: "同名播放组替换地址", oldFrom: "m3u8", oldURL: "第1集$old", newFrom: "m3u8", newURL: "第1集$new", wantF: "m3u8", wantU: "第1集$new"},
		{name: "新播放组追加", oldFrom: "m3u8", oldURL: "第1集$u1", newFrom: "m3u8$$$qq", newURL: "第1集$u1$$$第1集$q1", wantF: "m3u8$$$qq", wantU: "第1集$u1$$$第1集$q1"},
		{name: "采集空时保留本地", oldFrom: "m3u8", oldURL: "第1集$u1", newFrom: "", newURL: "", wantF: "m3u8", wantU: "第1集$u1"},
		{name: "本地空时使用采集", oldFrom: "", oldURL: "", newFrom: "m3u8", newURL: "第1集$u1", wantF: "m3u8", wantU: "第1集$u1"},
		{name: "完全相同时不重复拼接", oldFrom: "m3u8$$$qq", oldURL: "a$$$b", newFrom: "m3u8$$$qq", newURL: "a$$$b", wantF: "m3u8$$$qq", wantU: "a$$$b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotF, gotU := mergePlayGroups(tt.oldFrom, tt.oldURL, tt.newFrom, tt.newURL)
			if gotF != tt.wantF || gotU != tt.wantU {
				t.Fatalf("mergePlayGroups = (%q,%q), want (%q,%q)", gotF, gotU, tt.wantF, tt.wantU)
			}
		})
	}
}

func TestPassYearFilter(t *testing.T) {
	if !passYearFilter("2021", "2020-2023") {
		t.Fatal("2021 应命中范围 2020-2023")
	}
	if passYearFilter("2024", "2020-2023") {
		t.Fatal("2024 不应命中范围 2020-2023")
	}
	if !passYearFilter("2024", "2023,2024") {
		t.Fatal("2024 应命中列表")
	}
}

func TestFilterPlayFrom(t *testing.T) {
	it := VodRaw{PlayFrom: "m3u8$$$mp4", PlayURL: "第1集$m1$$$第1集$p1"}

	kept, ok := filterPlayFrom(it, "")
	if !ok || kept.PlayFrom != "m3u8" || kept.PlayURL != "第1集$m1" {
		t.Fatalf("默认应仅保留 m3u8: %+v ok=%v", kept, ok)
	}

	kept, ok = filterPlayFrom(it, "*")
	if !ok || kept.PlayFrom != it.PlayFrom {
		t.Fatalf("* 应保留全部播放源: %+v ok=%v", kept, ok)
	}

	kept, ok = filterPlayFrom(it, "qq")
	if ok {
		t.Fatalf("指定 qq 时应过滤掉整条记录: %+v", kept)
	}
}

func TestPipelineSaveBatch_BindSkipAndMerge(t *testing.T) {
	db, _ := testutil.MySQL(t)
	p := NewPipeline(db)

	if err := db.Create(&model.Type{TypeID: 11, TypeName: "电影", TypeStatus: 1}).Error; err != nil {
		t.Fatalf("创建本地分类失败: %v", err)
	}

	bindMap := map[int]int{1: 11, 2: 999}
	items := []VodRaw{
		{TypeID: "1", VodName: "影片A", Year: "2024", PlayFrom: "m3u8", PlayURL: "第1集$a1"},
		{TypeID: "2", VodName: "失效绑定", Year: "2024", PlayFrom: "m3u8", PlayURL: "第1集$x1"},
		{TypeID: "3", VodName: "未绑定", Year: "2024", PlayFrom: "m3u8", PlayURL: "第1集$y1"},
		{TypeID: "1", VodName: "影片A", Year: "2024", PlayFrom: "m3u8", PlayURL: "第1集$a1"},
	}

	added, updated, skipped, _, err := p.SaveBatch(items, bindMap, nil)
	if err != nil {
		t.Fatalf("SaveBatch 首次失败: %v", err)
	}
	if added != 1 || updated != 0 || skipped != 3 {
		t.Fatalf("首次保存计数错误: added=%d updated=%d skipped=%d", added, updated, skipped)
	}

	second := []VodRaw{
		{TypeID: "1", VodName: "影片A", Year: "2024", PlayFrom: "qq", PlayURL: "第1集$a-qq"},
		{TypeID: "1", VodName: "影片B", Year: "2024", PlayFrom: "m3u8", PlayURL: "第1集$b1"},
	}
	added, updated, skipped, _, err = p.SaveBatch(second, bindMap, nil)
	if err != nil {
		t.Fatalf("SaveBatch 第二次失败: %v", err)
	}
	if added != 1 || updated != 1 || skipped != 0 {
		t.Fatalf("第二次保存计数错误: added=%d updated=%d skipped=%d", added, updated, skipped)
	}

	var vodA model.Vod
	if err := db.Where("vod_name = ? AND type_id = ?", "影片A", 11).First(&vodA).Error; err != nil {
		t.Fatalf("查询影片A失败: %v", err)
	}
	if vodA.VodPlayFrom != "m3u8$$$qq" {
		t.Fatalf("影片A播放源合并错误: %q", vodA.VodPlayFrom)
	}

	var count int64
	if err := db.Model(&model.Vod{}).Where("vod_name IN ?", []string{"影片A", "影片B"}).Count(&count).Error; err != nil {
		t.Fatalf("统计影片失败: %v", err)
	}
	if count != 2 {
		t.Fatalf("最终应只有 2 条影片, 实际 %d", count)
	}
}

// TestUpdateVodPreservesManualFields 验证采集更新不会覆盖后台手工编辑与运营字段(修复 #1)
func TestUpdateVodPreservesManualFields(t *testing.T) {
	db, _ := testutil.MySQL(t)
	p := NewPipeline(db)

	if err := db.Create(&model.Type{TypeID: 21, TypeName: "电影", TypeStatus: 1}).Error; err != nil {
		t.Fatalf("创建本地分类失败: %v", err)
	}

	// 手工录入一条影片, 设置若干后台编辑字段与运营统计
	manual := &model.Vod{
		TypeID: 21, VodName: "手工片", VodYear: "2024", VodStatus: 0, // 待审
		VodRecommend: 5, VodTag: "手工标签", VodColor: "red", VodHits: 123,
		VodPlayNote: "手工备注", VodActor: "手工演员", VodTimeAdd: 1, VodTime: 1,
	}
	if err := db.Create(manual).Error; err != nil {
		t.Fatalf("创建手工影片失败: %v", err)
	}

	// 采集同名同年同分类 → 走 update 分支
	bindMap := map[int]int{1: 21}
	items := []VodRaw{
		{TypeID: "1", VodName: "手工片", Year: "2024", PlayFrom: "m3u8", PlayURL: "第1集$u", Actor: "采集演员"},
	}
	added, updated, _, _, err := p.SaveBatch(items, bindMap, nil)
	if err != nil {
		t.Fatalf("SaveBatch 失败: %v", err)
	}
	if added != 0 || updated != 1 {
		t.Fatalf("应为更新 1 条, 实际 added=%d updated=%d", added, updated)
	}

	var got model.Vod
	if err := db.First(&got, manual.VodID).Error; err != nil {
		t.Fatalf("回查影片失败: %v", err)
	}
	// 手工/运营字段必须保留
	if got.VodStatus != 0 {
		t.Errorf("vod_status 被采集覆盖: 期望 0(待审), 实际 %d", got.VodStatus)
	}
	if got.VodRecommend != 5 || got.VodTag != "手工标签" || got.VodColor != "red" {
		t.Errorf("手工编辑字段被覆盖: recommend=%d tag=%q color=%q", got.VodRecommend, got.VodTag, got.VodColor)
	}
	if got.VodHits != 123 {
		t.Errorf("运营统计 vod_hits 被覆盖: 期望 123, 实际 %d", got.VodHits)
	}
	if got.VodPlayNote != "手工备注" {
		t.Errorf("vod_play_note 被覆盖: 期望 %q, 实际 %q", "手工备注", got.VodPlayNote)
	}
	// 采集来源字段应被更新
	if got.VodActor != "采集演员" {
		t.Errorf("采集字段 vod_actor 未更新: 期望 %q, 实际 %q", "采集演员", got.VodActor)
	}
}

// TestFindExistsNoCrossTypeFalsePositive 验证 findExists 不会跨类型误匹配(修复 #5)
func TestFindExistsNoCrossTypeFalsePositive(t *testing.T) {
	db, _ := testutil.MySQL(t)
	p := NewPipeline(db)

	if err := db.Create(&model.Type{TypeID: 31, TypeName: "电影", TypeStatus: 1}).Error; err != nil {
		t.Fatalf("创建分类失败: %v", err)
	}
	if err := db.Create(&model.Type{TypeID: 32, TypeName: "连续剧", TypeStatus: 1}).Error; err != nil {
		t.Fatalf("创建分类失败: %v", err)
	}
	a := &model.Vod{TypeID: 31, VodName: "X", VodYear: "2020", VodTimeAdd: 1, VodTime: 1}
	b := &model.Vod{TypeID: 32, VodName: "Y", VodYear: "2021", VodTimeAdd: 1, VodTime: 1}
	if err := db.Create(a).Error; err != nil {
		t.Fatalf("创建影片失败: %v", err)
	}
	if err := db.Create(b).Error; err != nil {
		t.Fatalf("创建影片失败: %v", err)
	}

	// 输入键与库中任何一条都不精确匹配: (31,Y,2021) 和 (32,X,2020)
	// 旧的三 IN 笛卡尔查询会把 A(31,X,2020) 误匹配进 (31, {Y,X}, {2021,2020}); 修复后应返回空
	batch := []*model.Vod{
		{TypeID: 31, VodName: "Y", VodYear: "2021"},
		{TypeID: 32, VodName: "X", VodYear: "2020"},
	}
	if got := p.findExists(batch); len(got) != 0 {
		t.Fatalf("findExists 不应跨类型误匹配, 实际返回 %d 条", len(got))
	}

	// 精确匹配仍应命中
	exact := []*model.Vod{{TypeID: 31, VodName: "X", VodYear: "2020"}}
	got := p.findExists(exact)
	if len(got) != 1 {
		t.Fatalf("精确匹配应命中 1 条, 实际 %d", len(got))
	}
	if f := got["31|X|2020"]; f == nil || f.VodID != a.VodID {
		t.Fatalf("精确匹配结果错误: %+v", got)
	}
}

// TestUpdateVodKeepsExistingWhenNewBlank 验证多站采集时: 新采集值为空不得覆盖已有非空元数据。
// 修复前 updateVod 用 map 强制写全字段, 第二站返回空演员/封面/简介会把第一站的好数据清空。
func TestUpdateVodKeepsExistingWhenNewBlank(t *testing.T) {
	db, _ := testutil.MySQL(t)
	p := NewPipeline(db)

	if err := db.Create(&model.Type{TypeID: 41, TypeName: "电影", TypeStatus: 1}).Error; err != nil {
		t.Fatalf("创建分类失败: %v", err)
	}
	old := &model.Vod{
		TypeID: 41, VodName: "保留片", VodYear: "2024", VodStatus: 1,
		VodActor: "原演员", VodPic: "http://old/pic.jpg", VodContent: "原简介",
		VodArea: "香港", VodLang: "粤语", VodDirector: "原导演", VodRemarks: "更新至10集",
		VodPlayFrom: "m3u8", VodPlayURL: "第1集$u1", VodPlayServer: "no",
		VodTimeAdd: 1, VodTime: 1,
	}
	if err := db.Create(old).Error; err != nil {
		t.Fatalf("创建影片失败: %v", err)
	}

	bindMap := map[int]int{1: 41}
	// 第二站: 同名同年同分类, 元数据全空, 只有新播放源
	items := []VodRaw{{
		TypeID: "1", VodName: "保留片", Year: "2024",
		PlayFrom: "qq", PlayURL: "第1集$q1",
	}}
	added, updated, _, _, err := p.SaveBatch(items, bindMap, nil)
	if err != nil {
		t.Fatalf("SaveBatch 失败: %v", err)
	}
	if added != 0 || updated != 1 {
		t.Fatalf("应为更新 1 条, added=%d updated=%d", added, updated)
	}

	var got model.Vod
	if err := db.First(&got, old.VodID).Error; err != nil {
		t.Fatalf("回查失败: %v", err)
	}
	if got.VodActor != "原演员" {
		t.Errorf("演员被清空: 期望 %q, 实际 %q", "原演员", got.VodActor)
	}
	if got.VodPic != "http://old/pic.jpg" {
		t.Errorf("封面被清空: 实际 %q", got.VodPic)
	}
	if got.VodContent != "原简介" {
		t.Errorf("简介被清空: 实际 %q", got.VodContent)
	}
	if got.VodArea != "香港" {
		t.Errorf("地区被清空: 实际 %q", got.VodArea)
	}
	if got.VodLang != "粤语" {
		t.Errorf("语言被清空: 实际 %q", got.VodLang)
	}
	if got.VodPlayFrom != "m3u8$$$qq" {
		t.Errorf("播放源未合并: 实际 %q", got.VodPlayFrom)
	}

	// 反向: 新值非空时必须更新
	items2 := []VodRaw{{TypeID: "1", VodName: "保留片", Year: "2024", PlayFrom: "qq", PlayURL: "第1集$q1", Actor: "新演员"}}
	if _, _, _, _, err := p.SaveBatch(items2, bindMap, nil); err != nil {
		t.Fatalf("二次 SaveBatch 失败: %v", err)
	}
	if err := db.First(&got, old.VodID).Error; err != nil {
		t.Fatalf("回查失败: %v", err)
	}
	if got.VodActor != "新演员" {
		t.Errorf("非空新值应覆盖演员: 期望 %q, 实际 %q", "新演员", got.VodActor)
	}
}

// TestSaveBatchMergeToleratesEmptyYear 验证跨站年份不一致的合并:
//   - 一方年份为空时应按 分类+片名 合并, 不得新建重复
//   - 双方都有不同年份时是不同影片(翻拍), 不得合并
func TestSaveBatchMergeToleratesEmptyYear(t *testing.T) {
	db, _ := testutil.MySQL(t)
	p := NewPipeline(db)

	if err := db.Create(&model.Type{TypeID: 42, TypeName: "电影", TypeStatus: 1}).Error; err != nil {
		t.Fatalf("创建分类失败: %v", err)
	}
	bindMap := map[int]int{1: 42}
	countName := func(name string) int64 {
		var c int64
		db.Model(&model.Vod{}).Where("vod_name = ? AND type_id = 42", name).Count(&c)
		return c
	}

	// 旧记录有年份, 新采集同名同年份为空 → 合并
	a := &model.Vod{TypeID: 42, VodName: "空年片", VodYear: "2024", VodPlayFrom: "m3u8", VodPlayURL: "1$a", VodPlayServer: "no", VodTimeAdd: 1, VodTime: 1}
	if err := db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := p.SaveBatch([]VodRaw{{TypeID: "1", VodName: "空年片", Year: "", PlayFrom: "qq", PlayURL: "1$q"}}, bindMap, nil); err != nil {
		t.Fatal(err)
	}
	if c := countName("空年片"); c != 1 {
		t.Fatalf("新值年份为空应合并为 1 条, 实际 %d", c)
	}
	var got model.Vod
	db.First(&got, a.VodID)
	if got.VodPlayFrom != "m3u8$$$qq" {
		t.Errorf("播放源未合并: %q", got.VodPlayFrom)
	}

	// 反向: 旧空年份, 新有年份 → 合并
	b := &model.Vod{TypeID: 42, VodName: "旧空年", VodYear: "", VodPlayFrom: "m3u8", VodPlayURL: "1$a", VodPlayServer: "no", VodTimeAdd: 1, VodTime: 1}
	db.Create(b)
	if _, _, _, _, err := p.SaveBatch([]VodRaw{{TypeID: "1", VodName: "旧空年", Year: "2025", PlayFrom: "qq", PlayURL: "1$q"}}, bindMap, nil); err != nil {
		t.Fatal(err)
	}
	if c := countName("旧空年"); c != 1 {
		t.Fatalf("旧空年份+新年份应合并为 1 条, 实际 %d", c)
	}

	// 双方都有不同年份 → 不合并(翻拍是不同影片)
	if _, _, _, _, err := p.SaveBatch([]VodRaw{
		{TypeID: "1", VodName: "凶火", Year: "1984", PlayFrom: "m3u8", PlayURL: "1$a"},
		{TypeID: "1", VodName: "凶火", Year: "2022", PlayFrom: "qq", PlayURL: "1$q"},
	}, bindMap, nil); err != nil {
		t.Fatal(err)
	}
	if c := countName("凶火"); c != 2 {
		t.Fatalf("不同年份重名应为 2 条不同影片, 实际 %d", c)
	}
}

// TestSaveBatchMergeDisabledInsertsDuplicates 验证"合并同名影片"关闭时:
// 同一影片跨批次(或跨站)不再合并, 全部当新片入库(产生重复记录)。
func TestSaveBatchMergeDisabledInsertsDuplicates(t *testing.T) {
	db, _ := testutil.MySQL(t)
	p := NewPipeline(db)
	if err := db.Create(&model.Type{TypeID: 51, TypeName: "电影", TypeStatus: 1}).Error; err != nil {
		t.Fatalf("创建分类失败: %v", err)
	}
	bindMap := map[int]int{1: 51}
	rule := &model.Collect{CollectMerge: 0, CollectMergeMode: 0, CollectMergeKeep: 1, CollectFilterFrom: "*"}

	added, updated, _, _, err := p.SaveBatch([]VodRaw{
		{TypeID: "1", VodName: "不合并片", Year: "2024", PlayFrom: "m3u8", PlayURL: "1$a"},
	}, bindMap, rule)
	if err != nil || added != 1 || updated != 0 {
		t.Fatalf("首条应为新增: added=%d updated=%d err=%v", added, updated, err)
	}
	// 同名同年同分类, 合并关闭 → 仍应新增(不合并)
	added, updated, _, _, err = p.SaveBatch([]VodRaw{
		{TypeID: "1", VodName: "不合并片", Year: "2024", PlayFrom: "qq", PlayURL: "1$q"},
	}, bindMap, rule)
	if err != nil || added != 1 || updated != 0 {
		t.Fatalf("合并关闭时应重复新增: added=%d updated=%d err=%v", added, updated, err)
	}
	var c int64
	db.Model(&model.Vod{}).Where("vod_name = ? AND type_id = 51", "不合并片").Count(&c)
	if c != 2 {
		t.Fatalf("合并关闭应产生 2 条记录, 实际 %d", c)
	}
}

// TestSaveBatchMergeLooseIgnoresYear 验证匹配方式:
//   - 精确模式(默认): 不同年份的同名影片不合并(翻拍是不同影片)
//   - 宽松模式: 忽略年份差异, 同名即合并
func TestSaveBatchMergeLooseIgnoresYear(t *testing.T) {
	db, _ := testutil.MySQL(t)
	p := NewPipeline(db)
	if err := db.Create(&model.Type{TypeID: 52, TypeName: "电影", TypeStatus: 1}).Error; err != nil {
		t.Fatalf("创建分类失败: %v", err)
	}
	bindMap := map[int]int{1: 52}
	countName := func() int64 {
		var c int64
		db.Model(&model.Vod{}).Where("vod_name = ? AND type_id = 52", "同名片").Count(&c)
		return c
	}

	// 旧记录 2022
	old := &model.Vod{TypeID: 52, VodName: "同名片", VodYear: "2022", VodPlayFrom: "m3u8", VodPlayURL: "1$a", VodPlayServer: "no", VodTimeAdd: 1, VodTime: 1}
	if err := db.Create(old).Error; err != nil {
		t.Fatal(err)
	}

	// 精确模式: 2023 同名不同年 → 不合并, 新增
	ruleExact := &model.Collect{CollectMerge: 1, CollectMergeMode: 0, CollectMergeKeep: 1, CollectFilterFrom: "*"}
	added, updated, _, _, err := p.SaveBatch([]VodRaw{
		{TypeID: "1", VodName: "同名片", Year: "2023", PlayFrom: "qq", PlayURL: "1$q"},
	}, bindMap, ruleExact)
	if err != nil {
		t.Fatal(err)
	}
	if added != 1 || updated != 0 {
		t.Fatalf("精确模式不同年份应新增: added=%d updated=%d", added, updated)
	}
	if c := countName(); c != 2 {
		t.Fatalf("精确模式后应为 2 条, 实际 %d", c)
	}

	// 宽松模式: 2024 同名 → 合并到已存在记录(不新增), 追加播放源
	ruleLoose := &model.Collect{CollectMerge: 1, CollectMergeMode: 1, CollectMergeKeep: 1, CollectFilterFrom: "*"}
	added, updated, _, _, err = p.SaveBatch([]VodRaw{
		{TypeID: "1", VodName: "同名片", Year: "2024", PlayFrom: "ffm3u8", PlayURL: "1$f"},
	}, bindMap, ruleLoose)
	if err != nil {
		t.Fatal(err)
	}
	if added != 0 || updated != 1 {
		t.Fatalf("宽松模式应合并更新: added=%d updated=%d", added, updated)
	}
	if c := countName(); c != 2 {
		t.Fatalf("宽松模式合并后应仍为 2 条, 实际 %d", c)
	}
	// 被合并的那条应包含 ffm3u8 线路
	var merged model.Vod
	if err := db.Where("vod_name = ? AND type_id = 52 AND vod_play_from LIKE ?", "同名片", "%ffm3u8%").First(&merged).Error; err != nil {
		t.Fatalf("未找到含 ffm3u8 的合并记录: %v", err)
	}
}

// TestSaveBatchMergeKeepOffOverwritesBlank 验证"空值保留":
//   - keep 关闭: 新采集值为空时覆盖旧值(演员/地区被清空)
//   - keep 开启(默认): 新采集值为空时保留旧值
func TestSaveBatchMergeKeepOffOverwritesBlank(t *testing.T) {
	db, _ := testutil.MySQL(t)
	p := NewPipeline(db)
	if err := db.Create(&model.Type{TypeID: 53, TypeName: "电影", TypeStatus: 1}).Error; err != nil {
		t.Fatalf("创建分类失败: %v", err)
	}
	bindMap := map[int]int{1: 53}

	// keep 关闭: 空演员/地区覆盖旧值
	old := &model.Vod{TypeID: 53, VodName: "覆盖片", VodYear: "2024", VodActor: "原演员", VodArea: "香港",
		VodPlayFrom: "m3u8", VodPlayURL: "1$a", VodPlayServer: "no", VodTimeAdd: 1, VodTime: 1}
	if err := db.Create(old).Error; err != nil {
		t.Fatal(err)
	}
	ruleOff := &model.Collect{CollectMerge: 1, CollectMergeMode: 0, CollectMergeKeep: 0, CollectFilterFrom: "*"}
	if _, _, _, _, err := p.SaveBatch([]VodRaw{
		{TypeID: "1", VodName: "覆盖片", Year: "2024", PlayFrom: "qq", PlayURL: "1$q"},
	}, bindMap, ruleOff); err != nil {
		t.Fatal(err)
	}
	var got model.Vod
	db.First(&got, old.VodID)
	if got.VodActor != "" {
		t.Errorf("keep 关闭应把空演员覆盖为空, 实际 %q", got.VodActor)
	}
	if got.VodArea != "" {
		t.Errorf("keep 关闭应把空地区覆盖为空, 实际 %q", got.VodArea)
	}
	if got.VodPlayFrom != "m3u8$$$qq" {
		t.Errorf("播放源仍应合并: %q", got.VodPlayFrom)
	}

	// 对照: keep 开启时, 空值保留旧值
	old2 := &model.Vod{TypeID: 53, VodName: "保留片2", VodYear: "2024", VodActor: "原演员",
		VodPlayFrom: "m3u8", VodPlayURL: "1$a", VodPlayServer: "no", VodTimeAdd: 1, VodTime: 1}
	db.Create(old2)
	ruleOn := &model.Collect{CollectMerge: 1, CollectMergeMode: 0, CollectMergeKeep: 1, CollectFilterFrom: "*"}
	if _, _, _, _, err := p.SaveBatch([]VodRaw{
		{TypeID: "1", VodName: "保留片2", Year: "2024", PlayFrom: "qq", PlayURL: "1$q"},
	}, bindMap, ruleOn); err != nil {
		t.Fatal(err)
	}
	var got2 model.Vod
	db.First(&got2, old2.VodID)
	if got2.VodActor != "原演员" {
		t.Errorf("keep 开启应保留原演员, 实际 %q", got2.VodActor)
	}
}
