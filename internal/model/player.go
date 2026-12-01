package model

import (
	"log/slog"
	"strings"
)

// Player 播放器表 (mac_player)
// 与苹果CMS一致: 每个播放器对应一个 flag 标识, 通过 flag 关联到视频的 vod_play_from。
// 前台只播放「flag 在本表中存在且启用」的线路, 未配置播放器的线路不展示、不可播放。
type Player struct {
	PlayerID     int    `gorm:"column:player_id;primaryKey;autoIncrement" json:"player_id"`
	PlayerName   string `gorm:"column:player_name;size:60" json:"player_name"`       // 播放器显示名称, 如 "超快M3U8"
	PlayerSort   int    `gorm:"column:player_sort" json:"player_sort"`               // 排序
	PlayerStatus int    `gorm:"column:player_status" json:"player_status"`           // 1启用 0禁用
	PlayerFlag   string `gorm:"column:player_flag;size:60;index" json:"player_flag"` // flag 标识, 如 m3u8/qq/qiyi
	PlayerType   int    `gorm:"column:player_type" json:"player_type"`               // 类型: 0通用 1需解析(m3u8等)
	PlayerCode   string `gorm:"column:player_code;type:text" json:"player_code"`     // 播放器代码(兼容苹果CMS, 当前仅存储)
	PlayerParse  string `gorm:"column:player_parse;type:text" json:"player_parse"`   // 解析接口(兼容苹果CMS, 当前仅存储)
	PlayerInfo   string `gorm:"column:player_info;size:255" json:"player_info"`      // 说明/备注
}

// defaultPlayerFlags 默认播放器线路标识(首次初始化时写入, 覆盖常见采集线路)
var defaultPlayerFlags = []string{
	"m3u8", "ckm3u8", "gkm3u8", "kbm3u8", "wjm3u8", "bjm3u8", "lzm3u8", "tkm3u8",
	"playm3u8", "qiyi", "qq", "youku", "sohu", "letv", "mgtv", "bilibili",
}

// ensurePlayers 初始化默认播放器(仅在播放器表为空时执行)。
// 先写入常见线路, 再从已有视频的 vod_play_from 中补齐缺失的 flag,
// 避免升级后存量视频线路因未配置播放器而全部不可播。之后由后台自行维护, 不再自动写入。
func ensurePlayers() error {
	if DB == nil {
		return nil
	}
	var count int64
	if err := DB.Model(&Player{}).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	seen := make(map[string]bool)
	sort := 0
	create := func(flag, name string) {
		flag = strings.ToLower(strings.TrimSpace(flag))
		if flag == "" || seen[flag] {
			return
		}
		seen[flag] = true
		sort++
		if name == "" {
			name = playerName(flag)
		}
		p := &Player{
			PlayerName:   name,
			PlayerFlag:   flag,
			PlayerSort:   sort,
			PlayerStatus: 1,
		}
		if err := DB.Create(p).Error; err != nil {
			slog.Warn("初始化默认播放器失败", "flag", flag, "err", err)
		}
	}

	for _, flag := range defaultPlayerFlags {
		create(flag, "")
	}

	// 补齐存量视频中已使用的线路标识
	var froms []string
	if err := DB.Model(&Vod{}).Where("vod_play_from <> ''").Pluck("vod_play_from", &froms).Error; err != nil {
		return err
	}
	for _, from := range froms {
		for _, flag := range strings.Split(from, "$$$") {
			create(flag, "")
		}
	}
	return nil
}

func (Player) TableName() string { return "mac_player" }
