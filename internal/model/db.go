package model

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"iycms/internal/config"
)

var DB *gorm.DB

// Init 初始化数据库连接并自动迁移
func Init(cfg *config.Config) error {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=%s&parseTime=True&loc=Local",
		cfg.DB.User, cfg.DB.Password, cfg.DB.Host, cfg.DB.Port, cfg.DB.Name, cfg.DB.Charset)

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
		&CollectLog{},
	); err != nil {
		return fmt.Errorf("自动迁移失败: %w", err)
	}

	// 兼容老表: 扩宽易超长字段 + 统一字符集(老版苹果CMS的列可能只有 255 或字符集为 utf8/latin1)
	if err := ensureVodColumns(db); err != nil {
		return fmt.Errorf("修复 mac_vod 表结构失败: %w", err)
	}

	// 为 mac_collect 补齐"合并规则"列(幂等): 缺失列带 DEFAULT 添加, 存量行回填默认值,
	// 保证升级后既有规则默认"开启合并 / 精确匹配 / 空值保留", 不改变当前采集行为。
	if err := ensureCollectMergeColumns(db); err != nil {
		return fmt.Errorf("补齐 mac_collect 合并规则列失败: %w", err)
	}

	// 初始化默认管理员
	if err := ensureAdmin(cfg.Server.AdminUser, cfg.Server.AdminPass); err != nil {
		return err
	}

	// 初始化默认站点设置
	if err := ensureSettings(cfg.Server); err != nil {
		return err
	}

	// 初始化默认播放器(表为空时补齐常见线路, 保证存量视频可播放)
	if err := ensurePlayers(); err != nil {
		return fmt.Errorf("初始化默认播放器失败: %w", err)
	}

	// 批量加载播放器名称缓存(避免解析播放组时 N+1 查询)
	LoadPlayerNames()

	slog.Info("数据库初始化完成")
	return nil
}

// ensureAdmin 初始化默认管理员: 仅当配置指定的管理员不存在时创建。
// 已存在的管理员不会被覆盖密码, 避免重启时重置用户已修改的密码。
func ensureAdmin(username, password string) error {
	username = strings.TrimSpace(username)
	if username == "" {
		username = "admin"
	}
	if password == "" {
		password = "admin888"
	}

	var admin Admin
	err := DB.Where("admin_name = ?", username).First(&admin).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	pwd, err := HashPassword(password)
	if err != nil {
		return fmt.Errorf("生成密码哈希失败: %w", err)
	}
	return DB.Create(&Admin{
		AdminName:   username,
		AdminPwd:    pwd,
		AdminStatus: 1,
	}).Error
}

// colDef 列定义(目标列类型)
type colDef struct {
	colType string // VARCHAR(255) / TEXT / MEDIUMTEXT
	isText  bool   // TEXT/MEDIUMTEXT 无需检查长度
}

// ensureVodColumns 修复 mac_vod 表: 扩宽易超长列 + 逐列统一字符集为 utf8mb4(兼容老表, 幂等)
// 老版苹果CMS可能存在两类问题:
//  1. vod_pic 等列默认 VARCHAR(255), 采集长URL报 "Data too long"
//  2. 列字符集为 utf8/latin1, 插入中文报 "Incorrect string value"
//
// 优化: 先查 INFORMATION_SCHEMA 获取列实际状态, 仅对不匹配的列执行 MODIFY, 避免每次启动全量 ALTER。
func ensureVodColumns(db *gorm.DB) error {
	table := TableName("vod")
	cols := map[string]colDef{
		"vod_name": {"VARCHAR(255)", false}, "vod_sub": {"VARCHAR(255)", false},
		"vod_en": {"VARCHAR(255)", false}, "vod_letter": {"VARCHAR(10)", false},
		"vod_color": {"VARCHAR(10)", false}, "vod_tag": {"VARCHAR(255)", false},
		"vod_class": {"VARCHAR(255)", false}, "vod_pic": {"VARCHAR(500)", false},
		"vod_pic_thumb": {"VARCHAR(500)", false}, "vod_pic_slide": {"VARCHAR(500)", false},
		"vod_actor": {"VARCHAR(500)", false}, "vod_director": {"VARCHAR(500)", false},
		"vod_writer": {"VARCHAR(255)", false}, "vod_blurb": {"VARCHAR(500)", false},
		"vod_remarks": {"VARCHAR(255)", false}, "vod_area": {"VARCHAR(50)", false},
		"vod_lang": {"VARCHAR(20)", false}, "vod_year": {"VARCHAR(10)", false},
		"vod_version": {"VARCHAR(20)", false}, "vod_state": {"VARCHAR(20)", false},
		"vod_douban_id": {"VARCHAR(30)", false}, "vod_recommend": {"INT", false},
		"vod_play_from": {"TEXT", true}, "vod_play_server": {"TEXT", true},
		"vod_play_note": {"TEXT", true}, "vod_play_url": {"MEDIUMTEXT", true},
		"vod_down_from": {"TEXT", true}, "vod_down_url": {"MEDIUMTEXT", true},
		"vod_content": {"MEDIUMTEXT", true}, "vod_plot": {"MEDIUMTEXT", true},
		"vod_plot_name": {"MEDIUMTEXT", true}, "vod_plot_detail": {"MEDIUMTEXT", true},
	}

	// 查询当前列的实际状态
	type colInfo struct {
		ColumnType       string // e.g. "varchar(255)", "text", "mediumtext"
		CharacterSetName string // e.g. "utf8mb4", "utf8", "latin1"
	}
	var rows []struct {
		ColumnName       string
		ColumnType       string
		CharacterSetName string
	}
	err := db.Raw(`SELECT COLUMN_NAME, COLUMN_TYPE, CHARACTER_SET_NAME
		FROM INFORMATION_SCHEMA.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?`, table).Scan(&rows).Error
	if err != nil {
		// INFORMATION_SCHEMA 查询失败时回退为全量修复(兼容权限受限场景)
		slog.Warn("查询列信息失败, 回退全量修复", "err", err)
		return ensureVodColumnsFallback(db, table, cols)
	}
	actual := make(map[string]colInfo, len(rows))
	for _, r := range rows {
		actual[r.ColumnName] = colInfo{ColumnType: r.ColumnType, CharacterSetName: r.CharacterSetName}
	}

	// 逐列检查, 仅修复不匹配的
	fixed := 0
	for name, def := range cols {
		cur, exists := actual[name]
		if !exists {
			continue // 列不存在, 跳过(AutoMigrate 会创建)
		}
		needFix := false
		// 检查字符集
		if cur.CharacterSetName != "utf8mb4" {
			needFix = true
		}
		// 检查列类型(仅对 VARCHAR 列检查长度)
		if !def.isText && cur.CharacterSetName == "utf8mb4" {
			// 比较实际类型与目标类型(忽略大小写)
			actualUpper := strings.ToUpper(cur.ColumnType)
			targetUpper := strings.ToUpper(def.colType)
			if actualUpper != targetUpper {
				needFix = true
			}
		}
		if !needFix {
			continue
		}
		sql := fmt.Sprintf("ALTER TABLE `%s` MODIFY COLUMN `%s` %s CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci",
			table, name, def.colType)
		if err := db.Exec(sql).Error; err != nil {
			return fmt.Errorf("修复列 %s 失败: %w", name, err)
		}
		fixed++
	}
	if fixed > 0 {
		slog.Info("修复了列的字符集/列宽", "count", fixed)
	}
	return nil
}

// ensureVodColumnsFallback 全量修复(回退方案)
func ensureVodColumnsFallback(db *gorm.DB, table string, cols map[string]colDef) error {
	for name, def := range cols {
		sql := fmt.Sprintf("ALTER TABLE `%s` MODIFY COLUMN `%s` %s CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci",
			table, name, def.colType)
		if err := db.Exec(sql).Error; err != nil {
			return fmt.Errorf("修复列 %s 失败: %w", name, err)
		}
	}
	return nil
}

func ensureSettings(server config.ServerConfig) error {
	valueOr := func(value, def string) string {
		if strings.TrimSpace(value) != "" {
			return value
		}
		return def
	}
	defaults := map[string]string{
		"site_name":     valueOr(server.SiteName, "苹果CMS Go版"),
		"site_logo":     server.SiteLogo,
		"site_keywords": valueOr(server.SiteKeywords, "电影,电视剧,动漫"),
		"site_desc":     valueOr(server.SiteDesc, "基于 maccms 改造的 Go 视频站"),
		// 播放器设置
		"player_jx_url":    "https://jx.xmflv.com/?url=", // m3u8 等无 HLS 能力时的兜底解析接口
		"player_jx_enable": "1",                          // 是否启用兜底解析接口(1 启用 0 禁用)
		"player_autonext":  "1",                          // 播放页默认是否开启自动连播(1 开启 0 关闭)
		"player_preload":   "auto",                       // 播放器预加载策略 auto/metadata/none
		"player_default":   "dplayer",                    // 默认播放器: dplayer/aliplayer(访客可在播放页切换)
		// 登录页设置
		"login_bg":     "dark",    // 登录页背景预设: dark/brand/ocean/night/custom
		"login_bg_img": "",        // 自定义背景图 URL(login_bg=custom 时生效)
		"login_c1":     "#ff711f", // 登录页主题主色(渐变起点)
		"login_c2":     "#e50914", // 登录页主题辅色(渐变终点)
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

// ensureCollectMergeColumns 为 mac_collect 补齐合并规则相关列(幂等)。
// 缺失列用 ALTER TABLE ADD COLUMN ... NOT NULL DEFAULT 添加 —— MySQL 会以默认值回填已有行,
// 因此升级后存量规则默认: 合并开启(1)、精确匹配(0)、空值保留(1), 行为与升级前一致。
// 列已存在则跳过, 不覆盖用户在后台修改过的值。
func ensureCollectMergeColumns(db *gorm.DB) error {
	table := TableName("collect")
	cols := []struct {
		name string
		def  string // 列定义片段, 不含列名
	}{
		{"collect_merge", "tinyint NOT NULL DEFAULT 1"},
		{"collect_merge_mode", "tinyint NOT NULL DEFAULT 0"},
		{"collect_merge_keep", "tinyint NOT NULL DEFAULT 1"},
	}
	for _, c := range cols {
		var n int64
		if err := db.Raw(
			"SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?",
			table, c.name,
		).Scan(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if err := db.Exec(fmt.Sprintf("ALTER TABLE `%s` ADD COLUMN `%s` %s", table, c.name, c.def)).Error; err != nil {
			return fmt.Errorf("添加列 %s 失败: %w", c.name, err)
		}
		slog.Info("mac_collect 已补齐合并规则列", "column", c.name)
	}
	return nil
}
