package model

import (
	"strings"
	"sync"
)

func splitBy(s, sep string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, sep)
}

func trimSpace(s string) string {
	return strings.TrimSpace(s)
}

// playerName 播放器标识 -> 中文名
var playerNames = map[string]string{
	"qiyi": "奇艺", "youku": "优酷", "qq": "腾讯", "sohu": "搜狐",
	"letv": "乐视", "mgtv": "芒果", "bilibili": "哔哩哔哩", "douyin": "抖音",
	"ckm3u8": "超快M3U8", "m3u8": "M3U8", "gkm3u8": "光速M3U8",
	"kbm3u8": "酷播M3U8", "wjm3u8": "无尽M3U8", "bjm3u8": "暴风M3U8",
	"bdys": "百度云", "aliyun": "阿里云", "xunlei": "迅雷", "ed2k": "电驴",
	"thunder": "磁力", "pan": "网盘", "playm3u8": "播放M3U8",
	"duoduozy": "多多资源", "dianxin": "电信", "lzm3u8": "量子M3U8",
	"tkm3u8": "天空M3U8", "wolong": "卧龙", "m1905": "1905",
	"cctv": "央视", "san": "三套", "si": "四套", "wuxian": "无线",
	"weishi": "微视", "hntv": "湖南", "dfw": "东方卫视", "tudou": "土豆",
	"yy": "YY", "yinyuetai": "音悦台", "ku6": "酷6", "huashu": "华数",
	"vqq": "腾讯视频", "iqiyi": "爱奇艺", "pptv": "PPTV", "163": "网易",
	"yongle": "永乐", "bdyspan": "百度云盘", "zhua": "爪哇",
}

// playerDBCache 数据库播放器名称缓存(flag -> name), 启动时批量加载, 避免 N+1 查询
var playerDBCache sync.Map

// LoadPlayerNames 启动时批量加载数据库中的播放器名称映射
func LoadPlayerNames() {
	if DB == nil {
		return
	}
	var players []Player
	if err := DB.Where("player_status = 1").Find(&players).Error; err != nil {
		return
	}
	// 清空旧缓存后重新加载
	playerDBCache = sync.Map{}
	for _, p := range players {
		playerDBCache.Store(strings.ToLower(p.PlayerFlag), p.PlayerName)
	}
}

// RefreshPlayerCache 播放器变更后刷新缓存
func RefreshPlayerCache() {
	LoadPlayerNames()
}

// IsPlayerEnabled 判断线路标识是否已配置启用的播放器。
// 前台据此过滤线路: 未配置播放器的线路不展示、不可播放(与苹果CMS一致)。
func IsPlayerEnabled(flag string) bool {
	flag = strings.ToLower(strings.TrimSpace(flag))
	if flag == "" {
		return false
	}
	_, ok := playerDBCache.Load(flag)
	return ok
}

func playerName(from string) string {
	// 优先从数据库缓存中读取(启动时批量加载, 无 N+1 问题)
	if name, ok := playerDBCache.Load(strings.ToLower(from)); ok {
		return name.(string)
	}
	// 回退到内置硬编码表
	if name, ok := playerNames[strings.ToLower(from)]; ok {
		return name
	}
	return from
}
