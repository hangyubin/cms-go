package service

import (
	"testing"

	"iycms/internal/model"
	"iycms/internal/testutil"
)

// TestAdminVodManagement 验证视频管理重设计涉及的核心查询与保存契约。
func TestAdminVodManagement(t *testing.T) {
	db, _ := testutil.MySQL(t)
	svc := NewAdminService(db)

	top := model.Type{TypeName: "电影", TypeEn: "movie", TypeMid: 1, TypeStatus: 1}
	if err := db.Create(&top).Error; err != nil {
		t.Fatal(err)
	}
	child := model.Type{TypeName: "动作片", TypeEn: "action", TypeMid: 1, TypePid: top.TypeID, TypeStatus: 1}
	if err := db.Create(&child).Error; err != nil {
		t.Fatal(err)
	}
	other := model.Type{TypeName: "电视剧", TypeEn: "tv", TypeMid: 1, TypeStatus: 1}
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}

	vods := []model.Vod{
		{TypeID: child.TypeID, TypeID1: top.TypeID, VodName: "双线路影片", VodStatus: 1, VodPlayFrom: "dyttm3u8$$$ffm3u8", VodPlayURL: "第1集$a$$$第1集$b"},
		{TypeID: other.TypeID, VodName: "非凡线路影片", VodStatus: 1, VodPlayFrom: "ffm3u8", VodPlayURL: "第1集$c"},
	}
	if err := db.Create(&vods).Error; err != nil {
		t.Fatal(err)
	}

	_, list, err := svc.ListVods(AdminVodQuery{Player: "dyttm3u8", Recommend: -1, Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].VodName != "双线路影片" {
		t.Fatalf("播放器精确筛选错误: %+v", list)
	}
	_, list, err = svc.ListVods(AdminVodQuery{TypeID: top.TypeID, Recommend: -1, Page: 1, PageSize: 20})
	if err != nil || len(list) != 1 {
		t.Fatalf("顶级分类应包含子分类影片, list=%+v err=%v", list, err)
	}

	v := &model.Vod{
		TypeID: child.TypeID, VodName: "测试保存", VodStatus: 0,
		VodPlayFrom: "dyttm3u8$$$ffm3u8", VodPlayNote: "电影天堂",
		VodPlayURL: "第1集$https://a/1\n第2集$https://a/2$$$HD$https://b/1",
	}
	if err := svc.SaveVod(v); err != nil {
		t.Fatal(err)
	}
	var saved model.Vod
	if err := db.First(&saved, v.VodID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.VodStatus != 0 {
		t.Fatalf("新增待审状态被改写: %d", saved.VodStatus)
	}
	if saved.TypeID1 != top.TypeID || saved.VodEn == "" || saved.VodLetter == "" {
		t.Fatalf("分类/拼音派生字段未同步: %+v", saved)
	}
	if saved.VodPlayNote != "电影天堂$$$" || saved.VodPlayServer != "$$$" {
		t.Fatalf("播放备注/服务器未对齐: note=%q server=%q", saved.VodPlayNote, saved.VodPlayServer)
	}
	if saved.VodPlayURL != "第1集$https://a/1#第2集$https://a/2$$$HD$https://b/1" {
		t.Fatalf("播放地址序列化错误: %q", saved.VodPlayURL)
	}

	recommend := 9
	if _, err := svc.BatchVods([]int{saved.VodID}, "recommend", 0, &recommend); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.BatchVods([]int{saved.VodID}, "finish", 0, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.BatchVods([]int{saved.VodID}, "move", top.TypeID, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&saved, saved.VodID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.VodRecommend != 9 || saved.VodIsend != 1 || saved.TypeID != top.TypeID || saved.TypeID1 != 0 {
		t.Fatalf("批量操作结果错误: %+v", saved)
	}

	bad := &model.Vod{TypeID: child.TypeID, VodName: "错误分组", VodPlayFrom: "ffm3u8", VodPlayURL: "1$a$$$2$b"}
	if err := svc.SaveVod(bad); err == nil {
		t.Fatal("播放组数量不一致时应拒绝保存")
	}
}
