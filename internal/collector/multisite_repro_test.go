package collector

import (
	"context"
	"fmt"
	"testing"

	"iycms/internal/model"
	"iycms/internal/testutil"
)

// TestReproMultiSiteReal 用真实接口数据复现多资源站采集:
// 先采电影天堂第1页, 再采非凡资源第1页, 检查同名同年同分类影片是否合并播放源、字段是否被清空。
func TestReproMultiSiteReal(t *testing.T) {
	if testing.Short() {
		t.Skip("需要网络, -short 时跳过")
	}
	db, _ := testutil.MySQL(t)
	p := NewPipeline(db)

	for i := 1; i <= 36; i++ {
		if err := db.Create(&model.Type{TypeID: i, TypeName: fmt.Sprintf("分类%d", i), TypeStatus: 1}).Error; err != nil {
			t.Fatalf("创建本地分类失败: %v", err)
		}
	}

	dyttURL := "https://api.dyttcj.com/api.php/provide/vod/from/dyttm3u8/at/xml/"
	ffURL := "http://api.ffzyapi.com/api.php/provide/vod/from/ffm3u8/at/xml/"
	dytt := &model.Collect{CollectName: "电影天堂", CollectURL: dyttURL, CollectType: 1, CollectMid: 1}
	ff := &model.Collect{CollectName: "非凡资源", CollectURL: ffURL, CollectType: 1, CollectMid: 1}

	// 两个站绑定相同: 远程 N -> 本地 N
	bind := map[int]int{}
	for i := 1; i <= 36; i++ {
		bind[i] = i
	}

	fetcher := NewFetcher(300, 30, 2)
	ctx := context.Background()
	collectPage := func(rule *model.Collect, pg int) {
		body, _, err := fetcher.Get(ctx, buildRuleURL(rule, pg, 0))
		if err != nil {
			t.Fatalf("抓取失败 %s: %v", rule.CollectName, err)
		}
		_, items, err := ParseAny(body, rule.CollectType)
		if err != nil {
			t.Fatalf("解析失败 %s: %v", rule.CollectName, err)
		}
		added, updated, skipped, _, err := p.SaveBatch(items, bind, rule)
		t.Logf("%s page%d: items=%d added=%d updated=%d skipped=%d err=%v",
			rule.CollectName, pg, len(items), added, updated, skipped, err)
		if err != nil {
			t.Fatal(err)
		}
	}

	collectPage(dytt, 1)
	collectPage(ff, 1)

	var total int64
	db.Model(&model.Vod{}).Count(&total)
	var withBoth int64
	db.Model(&model.Vod{}).Where("vod_play_from LIKE '%dytt%' AND vod_play_from LIKE '%ff%'").Count(&withBoth)
	t.Logf("最终影片总数=%d, 同时含 dytt+ff 播放源=%d", total, withBoth)

	// 找出重名同年同分类但未合并(变成两条)的
	type dupRow struct {
		Name  string
		Year  string
		Type  int
		Cnt   int
	}
	var dups []dupRow
	db.Raw(`SELECT vod_name AS name, vod_year AS year, type_id AS type, COUNT(*) AS cnt FROM mac_vod GROUP BY type_id, vod_name, vod_year HAVING cnt>1 ORDER BY cnt DESC LIMIT 30`).Scan(&dups)
	for _, d := range dups {
		t.Logf("[重复] type=%d name=%q year=%q cnt=%d", d.Type, d.Name, d.Year, d.Cnt)
	}

	// 打印合并成功的样本
	var merged []model.Vod
	db.Where("vod_play_from LIKE '%$$$%'").Limit(10).Find(&merged)
	for _, r := range merged {
		t.Logf("[合并成功] %s (%s) type=%d actor=%q pic_len=%d from=%q",
			r.VodName, r.VodYear, r.TypeID, r.VodActor, len(r.VodPic), r.VodPlayFrom)
	}

	// 打印字段被清空的样本(有播放地址但演员/封面为空)
	var blanked []model.Vod
	db.Where("vod_play_url <> '' AND (vod_actor = '' OR vod_pic = '')").Limit(10).Find(&blanked)
	for _, r := range blanked {
		t.Logf("[字段空] %s (%s) type=%d actor=%q pic_len=%d from=%q",
			r.VodName, r.VodYear, r.TypeID, r.VodActor, len(r.VodPic), r.VodPlayFrom)
	}
}
