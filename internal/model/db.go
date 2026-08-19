package model

import (
	"fmt"
	"log"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"iycms/internal/config"
)

var DB *gorm.DB

// Init 初始化数据库连接并自动迁移
func Init(cfg *config.DBConfig) error {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=%s&parseTime=True&loc=Local",
		cfg.User, cfg.Password, cfg.Host, cfg.Port, cfg.Name, cfg.Charset)

	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return fmt.Errorf("连接数据库失败: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetMaxOpenConns(100)
	sqlDB.SetConnMaxLifetime(time.Hour)

	DB = db

	// 自动迁移(表不存在则创建, 已有表补充缺失列)
	if err := db.AutoMigrate(
		&Type{}, &Vod{}, &Actor{}, &Collect{}, &Admin{},
		&CollectTask{}, &SiteSetting{}, &PlayLog{}, &Player{}, &CollectBind{},
	); err != nil {
		return fmt.Errorf("自动迁移失败: %w", err)
	}

	// 兼容老表: 扩宽易超长字段 + 统一字符集(老版苹果CMS的列可能只有 255 或字符集为 utf8/latin1)
	if err := ensureVodColumns(db); err != nil {
		return fmt.Errorf("修复 mac_vod 表结构失败: %w", err)
	}

	// 初始化默认管理员
	if err := ensureAdmin(); err != nil {
		return err
	}

	// 初始化默认站点设置
	if err := ensureSettings(); err != nil {
		return err
	}

	log.Println("数据库初始化完成")
	return nil
}

func ensureAdmin() error {
	var count int64
	DB.Model(&Admin{}).Where("admin_name = ?", "admin").Count(&count)
	if count == 0 {
		admin := Admin{
			AdminName: "admin",
			AdminPwd:  MD5("admin888"),
			AdminStatus: 1,
		}
		return DB.Create(&admin).Error
	}
	return nil
}

// ensureVodColumns 修复 mac_vod 表: 扩宽易超长列 + 逐列统一字符集为 utf8mb4(兼容老表, 幂等)
// 老版苹果CMS可能存在两类问题:
//   1. vod_pic 等列默认 VARCHAR(255), 采集长URL报 "Data too long"
//   2. 列字符集为 utf8/latin1, 插入中文报 "Incorrect string value"
// 采用逐列 MODIFY(而非整表 CONVERT), 避免大表整表转换失败/超时。
func ensureVodColumns(db *gorm.DB) error {
	table := TableName("vod")

	// 逐列 MODIFY: 覆盖所有字符列, 显式指定 utf8mb4 + 目标列宽
	cols := []struct {
		name string
		def  string
	}{
		{"vod_name", "VARCHAR(255)"},
		{"vod_sub", "VARCHAR(255)"},
		{"vod_en", "VARCHAR(255)"},
		{"vod_letter", "VARCHAR(10)"},
		{"vod_color", "VARCHAR(10)"},
		{"vod_tag", "VARCHAR(255)"},
		{"vod_class", "VARCHAR(255)"},
		{"vod_pic", "VARCHAR(500)"},
		{"vod_pic_thumb", "VARCHAR(500)"},
		{"vod_pic_slide", "VARCHAR(500)"},
		{"vod_actor", "VARCHAR(500)"},
		{"vod_director", "VARCHAR(500)"},
		{"vod_writer", "VARCHAR(255)"},
		{"vod_blurb", "VARCHAR(500)"},
		{"vod_remarks", "VARCHAR(255)"},
		{"vod_area", "VARCHAR(50)"},
		{"vod_lang", "VARCHAR(20)"},
		{"vod_year", "VARCHAR(10)"},
		{"vod_version", "VARCHAR(20)"},
		{"vod_state", "VARCHAR(20)"},
		{"vod_douban_id", "VARCHAR(30)"},
		{"vod_play_from", "TEXT"},
		{"vod_play_server", "TEXT"},
		{"vod_play_note", "TEXT"},
		{"vod_play_url", "MEDIUMTEXT"},
		{"vod_down_from", "TEXT"},
		{"vod_down_url", "MEDIUMTEXT"},
		{"vod_content", "MEDIUMTEXT"},
		{"vod_plot", "MEDIUMTEXT"},
		{"vod_plot_name", "MEDIUMTEXT"},
		{"vod_plot_detail", "MEDIUMTEXT"},
	}
	for _, c := range cols {
		sql := fmt.Sprintf("ALTER TABLE `%s` MODIFY COLUMN `%s` %s CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci", table, c.name, c.def)
		if err := db.Exec(sql).Error; err != nil {
			return fmt.Errorf("修复列 %s 失败: %w", c.name, err)
		}
	}
	return nil
}

func ensureSettings() error {
	defaults := map[string]string{
		"site_name":     "苹果CMS Go版",
		"site_logo":     "",
		"site_keywords": "电影,电视剧,动漫",
		"site_desc":     "基于 maccms 改造的 Go 视频站",
		// 播放器设置
		"player_jx_url":     "https://jx.xmflv.com/?url=", // m3u8 等无 HLS 能力时的兜底解析接口
		"player_jx_enable":  "1",                          // 是否启用兜底解析接口(1 启用 0 禁用)
		"player_autonext":   "1",                          // 播放页默认是否开启自动连播(1 开启 0 关闭)
		"player_preload":    "auto",                       // 播放器预加载策略 auto/metadata/none
	}
	for k, v := range defaults {
		var count int64
		DB.Model(&SiteSetting{}).Where("skey = ?", k).Count(&count)
		if count == 0 {
			if err := DB.Create(&SiteSetting{SKey: k, SValue: v}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
