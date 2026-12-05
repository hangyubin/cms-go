package model

import (
	"crypto/md5"
	"encoding/hex"
	"strings"
)

// CjFlag 生成采集标识(与苹果CMS一致): md5(采集接口地址)
// 用于全局分类绑定 key = cjflag_tid
func CjFlag(collectURL string) string {
	url := strings.TrimSpace(collectURL)
	sum := md5.Sum([]byte(url))
	return hex.EncodeToString(sum[:])
}

// Collect 采集规则表 (mac_collect)
type Collect struct {
	CollectID       int    `gorm:"column:collect_id;primaryKey;autoIncrement" json:"collect_id"`
	CollectName     string `gorm:"column:collect_name;size:30" json:"collect_name"`
	CollectURL      string `gorm:"column:collect_url;size:255" json:"collect_url"`
	CollectType     int    `gorm:"column:collect_type" json:"collect_type"` // 1=XML 2=JSON
	CollectMid      int    `gorm:"column:collect_mid" json:"collect_mid"`   // 目标模块 1=vod
	CollectAppid    string `gorm:"column:collect_appid;size:30" json:"collect_appid"`
	CollectAppkey   string `gorm:"column:collect_appkey;size:30" json:"collect_appkey"`
	CollectParam    string `gorm:"column:collect_param;size:100" json:"collect_param"`
	CollectFilter   int    `gorm:"column:collect_filter" json:"collect_filter"`
	CollectFilterFrom string `gorm:"column:collect_filter_from;size:255" json:"collect_filter_from"`
	CollectFilterYear string `gorm:"column:collect_filter_year;size:255" json:"collect_filter_year"`
	CollectFilterLang string `gorm:"column:collect_filter_lang;size:255" json:"collect_filter_lang"`     // 语言过滤(逗号分隔)
	CollectFilterArea string `gorm:"column:collect_filter_area;size:255" json:"collect_filter_area"`     // 地区过滤(逗号分隔)
	CollectFilterActor string `gorm:"column:collect_filter_actor;size:255" json:"collect_filter_actor"`  // 演员关键词过滤(逗号分隔, 命中则丢弃)
	CollectOpt      int    `gorm:"column:collect_opt" json:"collect_opt"` // 0自动入库 1仅测试
	CollectSyncPicOpt int  `gorm:"column:collect_sync_pic_opt" json:"collect_sync_pic_opt"`
	// 合并规则(采集入库时对同名影片的处理策略, 参考苹果CMS): 不同资源站重名影片合并为一条、
	// 按 flag 追加播放线路, 不同线路由不同播放器承载(电影天堂 dyttm3u8 / 非凡 ffm3u8 等)。
	CollectMerge     int `gorm:"column:collect_merge;default:1" json:"collect_merge"`           // 1=合并同名影片(更新+追加播放源) 0=不合并(全部新增)
	CollectMergeMode int `gorm:"column:collect_merge_mode;default:0" json:"collect_merge_mode"` // 0=精确(分类+片名+年份, 任一方年份为空兜底合并) 1=宽松(分类+片名, 忽略年份差异)
	CollectMergeKeep int `gorm:"column:collect_merge_keep;default:1" json:"collect_merge_keep"` // 1=空值保留旧值(防多站互覆盖) 0=新值(含空)覆盖旧值
	// CollectTypeBind 已废弃(保留字段兼容旧数据)。分类绑定改用全局 CollectBind 表(苹果CMS模式)
	CollectTypeBind string `gorm:"column:collect_type_bind;type:text" json:"collect_type_bind"`
	// CollectTimer 定时采集时间(每天), HH:MM 逗号分隔多个, 如 "02:00,14:00"; 空=不启用定时
	CollectTimer string `gorm:"column:collect_timer;size:100" json:"collect_timer"`
	// CollectInterval 间隔采集(小时), 每隔 N 小时采集一次; 0=不启用
	CollectInterval int `gorm:"column:collect_interval" json:"collect_interval"`
	// CollectAutoRange 自动采集(定时/间隔触发)的范围: today=今日增量(默认) week=本周 all=全部
	// 每条规则独立配置, 与手动采集时选择的范围解耦
	CollectAutoRange string `gorm:"column:collect_auto_range;size:10" json:"collect_auto_range"`
}

func (Collect) TableName() string { return TableName("collect") }

// CollectBind 采集分类绑定表(苹果CMS模式, 全局共享、跨规则)
// 绑定 key = cjflag_tid (cjflag = md5(资源站接口地址), tid = 远程分类ID)
// LocalTypeID = 本地分类 type_id; 0 表示"不采集"(跳过)
type CollectBind struct {
	ID          int    `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	BindKey     string `gorm:"column:bind_key;size:100;uniqueIndex" json:"bind_key"` // cjflag_tid
	CjFlag      string `gorm:"column:cjflag;size:40;index" json:"cjflag"`            // md5(collect_url)
	RemoteTypeID int   `gorm:"column:remote_type_id;index" json:"remote_type_id"`    // 远程分类ID
	RemoteName  string `gorm:"column:remote_name;size:60" json:"remote_name"`        // 远程分类名(展示用)
	LocalTypeID int    `gorm:"column:local_type_id" json:"local_type_id"`            // 本地分类ID, 0=不采集
	LocalName   string `gorm:"column:local_name;size:60" json:"local_name"`          // 本地分类名(展示用)
}

func (CollectBind) TableName() string { return "go_collect_bind" }

// CollectTask 采集任务表 (新表, 与采集规则 1:N)
type CollectTask struct {
	ID          int    `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	CollectID   int    `gorm:"column:collect_id;index" json:"collect_id"`
	CollectName string `gorm:"column:collect_name;size:60" json:"collect_name"`
	Status      string `gorm:"column:status;size:20;index" json:"status"` // running/finished/failed/stopped
	Hours       int    `gorm:"column:hours" json:"hours"`                 // 采集范围: 0=全部 24=今日 168=本周
	StartPage   int    `gorm:"column:start_page" json:"start_page"`       // 起始页码(>1 表示从中断处继续)
	TotalPages  int    `gorm:"column:total_pages" json:"total_pages"`
	CurrentPage int    `gorm:"column:current_page" json:"current_page"`
	TotalCount  int    `gorm:"column:total_count" json:"total_count"`
	SuccessCount int   `gorm:"column:success_count" json:"success_count"`
	FailCount   int    `gorm:"column:fail_count" json:"fail_count"`
	StartTime   int64  `gorm:"column:start_time" json:"start_time"`
	EndTime     int64  `gorm:"column:end_time" json:"end_time"`
	ErrorMsg    string `gorm:"column:error_msg;type:text" json:"error_msg"`
}

func (CollectTask) TableName() string { return "go_collect_task" }

// SiteSetting 站点设置 KV 表
type SiteSetting struct {
	ID     int    `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	SKey   string `gorm:"column:skey;size:50;uniqueIndex" json:"skey"`
	SValue string `gorm:"column:svalue;type:text" json:"svalue"`
}

func (SiteSetting) TableName() string { return "go_site_setting" }

// PlayLog 播放记录表
type PlayLog struct {
	ID        int    `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	VodID     int    `gorm:"column:vod_id;index:idx_ip_vod_created,priority:2" json:"vod_id"`
	VodName   string `gorm:"column:vod_name;size:255" json:"vod_name"`
	IP        string `gorm:"column:ip;size:50;index:idx_ip_vod_created,priority:1" json:"ip"`
	EpName    string `gorm:"column:ep_name;size:100" json:"ep_name"`
	FromIdx   int    `gorm:"column:from_idx" json:"from_idx"` // 播放线路下标(记忆播放)
	Nid       int    `gorm:"column:nid" json:"nid"`           // 集数下标(记忆播放)
	CreatedAt int64  `gorm:"column:created_at;index:idx_ip_vod_created,priority:3" json:"created_at"`
}

func (PlayLog) TableName() string { return "go_play_log" }

// CollectLog 采集日志表(记录定时/手动采集的执行情况, 供后台查看)
type CollectLog struct {
	ID        int    `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	CollectID int    `gorm:"column:collect_id;index" json:"collect_id"`
	RuleName  string `gorm:"column:rule_name;size:60" json:"rule_name"`
	Action    string `gorm:"column:action;size:20" json:"action"` // timer_trigger/manual/collect/bind
	Status    string `gorm:"column:status;size:10;index" json:"status"` // success/fail/running
	Message   string `gorm:"column:message;size:255" json:"message"`
	Detail    string `gorm:"column:detail;type:text" json:"detail"` // JSON: {pages, total, success, fail, duration}
	CreatedAt int64  `gorm:"column:created_at;index" json:"created_at"`
}

func (CollectLog) TableName() string { return "go_collect_log" }
