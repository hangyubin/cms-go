// Package testutil 提供真实 MySQL 集成测试的临时数据库与迁移辅助。
// 未设置 IYCMS_TEST_MYSQL_DSN 时自动跳过, 保证无数据库环境仍能运行纯单元测试。
package testutil

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	drivermysql "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"iycms/internal/config"
	"iycms/internal/model"
)

// MySQL 打开一个唯一命名的临时数据库, 自动迁移模型表, 并在测试结束时删除。
// 返回 GORM 连接与可用于 model.Init 的数据库配置。
func MySQL(t *testing.T) (*gorm.DB, config.DBConfig) {
	t.Helper()

	baseDSN := os.Getenv("IYCMS_TEST_MYSQL_DSN")
	if baseDSN == "" {
		t.Skip("IYCMS_TEST_MYSQL_DSN 未设置, 跳过 MySQL 集成测试")
	}

	cfg, err := drivermysql.ParseDSN(baseDSN)
	if err != nil {
		t.Skipf("IYCMS_TEST_MYSQL_DSN 格式无效: %v", err)
	}

	adminCfg := *cfg
	adminCfg.DBName = ""
	root, err := gorm.Open(mysql.Open(adminCfg.FormatDSN()), &gorm.Config{})
	if err != nil {
		t.Skipf("连接 MySQL 失败: %v", err)
	}

	name := fmt.Sprintf("iycms_test_%d_%d", os.Getpid(), time.Now().UnixNano())
	if err := root.Exec(fmt.Sprintf("CREATE DATABASE `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci", name)).Error; err != nil {
		t.Fatalf("创建测试数据库失败: %v", err)
	}

	testCfg := *cfg
	testCfg.DBName = name
	db, err := gorm.Open(mysql.Open(testCfg.FormatDSN()), &gorm.Config{})
	if err != nil {
		_ = root.Exec(fmt.Sprintf("DROP DATABASE `%s`", name)).Error
		t.Fatalf("连接测试数据库失败: %v", err)
	}

	t.Cleanup(func() {
		_ = root.Exec(fmt.Sprintf("DROP DATABASE `%s`", name)).Error
	})

	MigrateAll(t, db)
	model.DB = db

	host := testCfg.Addr
	port := 3306
	if h, p, splitErr := net.SplitHostPort(host); splitErr == nil {
		host = h
		if parsed, convErr := strconv.Atoi(p); convErr == nil {
			port = parsed
		}
	}

	return db, config.DBConfig{
		Host:     host,
		Port:     port,
		User:     testCfg.User,
		Password: testCfg.Passwd,
		Name:     name,
		Prefix:   "mac_",
		Charset:  "utf8mb4",
	}
}

// MigrateAll 迁移集成测试需要的核心表, 不写入默认业务数据。
func MigrateAll(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(
		&model.Type{},
		&model.Vod{},
		&model.Actor{},
		&model.Collect{},
		&model.CollectBind{},
		&model.CollectTask{},
		&model.CollectLog{},
		&model.SiteSetting{},
		&model.Player{},
		&model.PlayLog{},
		&model.Admin{},
	); err != nil {
		t.Fatalf("迁移测试表失败: %v", err)
	}
	model.DB = db
}
