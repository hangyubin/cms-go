package model

// Vod 视频表 (mac_vod) — 核心字段, 兼容原表
type Vod struct {
	VodID          int    `gorm:"column:vod_id;primaryKey;autoIncrement" json:"vod_id"`
	TypeID         int    `gorm:"column:type_id;index" json:"type_id"`
	TypeID1        int    `gorm:"column:type_id_1;index" json:"type_id_1"`
	GroupID        int    `gorm:"column:group_id" json:"group_id"`
	VodName        string `gorm:"column:vod_name;size:255;index" json:"vod_name"`
	VodSub         string `gorm:"column:vod_sub;size:255" json:"vod_sub"`
	VodEn          string `gorm:"column:vod_en;size:255" json:"vod_en"`
	VodStatus      int    `gorm:"column:vod_status;index" json:"vod_status"` // 0待审 1已审
	VodLetter      string `gorm:"column:vod_letter;size:10;index" json:"vod_letter"`
	VodColor       string `gorm:"column:vod_color;size:10" json:"vod_color"`
	VodTag         string `gorm:"column:vod_tag;size:255" json:"vod_tag"`
	VodClass       string `gorm:"column:vod_class;size:255" json:"vod_class"`
	VodPic         string `gorm:"column:vod_pic;size:500" json:"vod_pic"`
	VodPicThumb    string `gorm:"column:vod_pic_thumb;size:500" json:"vod_pic_thumb"`
	VodPicSlide    string `gorm:"column:vod_pic_slide;size:500" json:"vod_pic_slide"`
	VodActor       string `gorm:"column:vod_actor;size:500" json:"vod_actor"`
	VodDirector    string `gorm:"column:vod_director;size:500" json:"vod_director"`
	VodWriter      string `gorm:"column:vod_writer;size:255" json:"vod_writer"`
	VodBlurb       string `gorm:"column:vod_blurb;size:500" json:"vod_blurb"`
	VodRemarks     string `gorm:"column:vod_remarks;size:255" json:"vod_remarks"`
	VodArea        string `gorm:"column:vod_area;size:50;index" json:"vod_area"`
	VodLang        string `gorm:"column:vod_lang;size:20" json:"vod_lang"`
	VodYear        string `gorm:"column:vod_year;size:10;index" json:"vod_year"`
	VodVersion     string `gorm:"column:vod_version;size:20" json:"vod_version"`
	VodState       string `gorm:"column:vod_state;size:20" json:"vod_state"`
	VodTotal       int    `gorm:"column:vod_total" json:"vod_total"`
	VodSerial      int    `gorm:"column:vod_serial" json:"vod_serial"`
	VodIsend       int    `gorm:"column:vod_isend" json:"vod_isend"`
	VodPoints      int    `gorm:"column:vod_points" json:"vod_points"`
	VodHits        int64  `gorm:"column:vod_hits;index" json:"vod_hits"`
	VodHitsDay     int    `gorm:"column:vod_hits_day" json:"vod_hits_day"`
	VodHitsWeek    int    `gorm:"column:vod_hits_week" json:"vod_hits_week"`
	VodHitsMonth   int    `gorm:"column:vod_hits_month" json:"vod_hits_month"`
	VodUp          int    `gorm:"column:vod_up" json:"vod_up"`
	VodDown        int    `gorm:"column:vod_down" json:"vod_down"`
	VodScore       int    `gorm:"column:vod_score" json:"vod_score"`
	VodScoreAll    int    `gorm:"column:vod_score_all" json:"vod_score_all"`
	VodScoreNum    int    `gorm:"column:vod_score_num" json:"vod_score_num"`
	VodRecommend   int    `gorm:"column:vod_recommend;default:0;index" json:"vod_recommend"` // 推荐度 0-9
	VodDoubanID    string `gorm:"column:vod_douban_id;size:30" json:"vod_douban_id"`
	VodContent     string `gorm:"column:vod_content;type:mediumtext" json:"vod_content"`
	VodPlayFrom    string `gorm:"column:vod_play_from;type:text" json:"vod_play_from"`
	VodPlayServer  string `gorm:"column:vod_play_server;type:text" json:"vod_play_server"`
	VodPlayNote    string `gorm:"column:vod_play_note;type:text" json:"vod_play_note"`
	VodPlayURL     string `gorm:"column:vod_play_url;type:mediumtext" json:"vod_play_url"`
	VodDownFrom    string `gorm:"column:vod_down_from;type:text" json:"vod_down_from"`
	VodDownURL     string `gorm:"column:vod_down_url;type:mediumtext" json:"vod_down_url"`
	VodPlot        string `gorm:"column:vod_plot;type:mediumtext" json:"vod_plot"`
	VodPlotName    string `gorm:"column:vod_plot_name;type:mediumtext" json:"vod_plot_name"`
	VodPlotDetail  string `gorm:"column:vod_plot_detail;type:mediumtext" json:"vod_plot_detail"`
	VodTime        int64  `gorm:"column:vod_time" json:"vod_time"`
	VodTimeAdd     int64  `gorm:"column:vod_time_add;index" json:"vod_time_add"`
	VodTimeHits    int64  `gorm:"column:vod_time_hits" json:"vod_time_hits"`
	VodTimeMake    int64  `gorm:"column:vod_time_make" json:"vod_time_make"`
}

func (Vod) TableName() string { return TableName("vod") }

// PlayGroup 播放组(解析后的结构化数据)
type PlayGroup struct {
	From string   `json:"from"`
	Name string   `json:"name"`
	URLs []PlayEp `json:"urls"`
}

type PlayEp struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// ParsePlayURL 解析 vod_play_url 为结构化播放组
// 格式: from1$$$from2$$$from3 对应 url 用 $$$ 分隔, 每组内集数用 # 分隔, 集内 名称$地址
func (v *Vod) ParsePlayURL() []PlayGroup {
	if v.VodPlayFrom == "" || v.VodPlayURL == "" {
		return nil
	}
	froms := splitBy(v.VodPlayFrom, "$$$")
	urls := splitBy(v.VodPlayURL, "$$$")
	groups := make([]PlayGroup, 0, len(froms))
	for i := range froms {
		if i >= len(urls) {
			break
		}
		g := PlayGroup{From: froms[i], Name: playerName(froms[i])}
		for _, ep := range splitBy(urls[i], "#") {
			ep = trimSpace(ep)
			if ep == "" {
				continue
			}
			parts := splitBy(ep, "$")
			if len(parts) >= 2 {
				g.URLs = append(g.URLs, PlayEp{Name: trimSpace(parts[0]), URL: trimSpace(parts[1])})
			} else {
				g.URLs = append(g.URLs, PlayEp{Name: ep, URL: ep})
			}
		}
		groups = append(groups, g)
	}
	return groups
}
