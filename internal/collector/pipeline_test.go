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
