package model

// Player 播放器表 (mac_player)
// 与苹果CMS一致: 每个播放器对应一个 flag 标识, 通过 flag 关联到视频的 vod_play_from
type Player struct {
	PlayerID     int    `gorm:"column:player_id;primaryKey;autoIncrement" json:"player_id"`
	PlayerName   string `gorm:"column:player_name;size:60" json:"player_name"`         // 播放器显示名称, 如 "超快M3U8"
	PlayerEn     string `gorm:"column:player_en;size:60" json:"player_en"`             // 英文标识
	PlayerSort   int    `gorm:"column:player_sort" json:"player_sort"`                 // 排序
	PlayerStatus int    `gorm:"column:player_status" json:"player_status"`             // 1启用 0禁用
	PlayerFlag   string `gorm:"column:player_flag;size:60;index" json:"player_flag"`   // flag 标识, 如 m3u8/qq/qiyi
	PlayerType   int    `gorm:"column:player_type" json:"player_type"`                 // 类型: 0通用 1需解析(m3u8等)
	PlayerInfo   string `gorm:"column:player_info;size:255" json:"player_info"`        // 说明/解析接口等备注
}

func (Player) TableName() string { return "mac_player" }
