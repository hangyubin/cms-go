package model

import "strings"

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

func playerName(from string) string {
	// 优先从数据库播放器表读取名称映射(后台可配置), 未命中时回退到内置硬编码表
	if DB != nil {
		var p Player
		if err := DB.Where("player_flag = ? AND player_status = 1", from).First(&p).Error; err == nil && p.PlayerName != "" {
			return p.PlayerName
		}
	}
	if name, ok := playerNames[strings.ToLower(from)]; ok {
		return name
	}
	return from
}
