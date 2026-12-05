package model

import (
	"fmt"
	"os"
	"testing"
	"time"

	drivermysql "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// tempMySQL 在 IYCMS_TEST_MYSQL_DSN 指向的实例下创建唯一命名临时库并返回 gorm 连接,
// 测试结束自动 DROP。不依赖 testutil(避免 model <- testutil <- model 的 import cycle)。
func tempMySQL(t *testing.T) *gorm.DB {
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
	name := fmt.Sprintf("iycms_mtest_%d_%d", os.Getpid(), time.Now().UnixNano())
	if err := root.Exec(fmt.Sprintf("CREATE DATABASE `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci", name)).Error; err != nil {
		t.Fatalf("创建测试库失败: %v", err)
	}
	testCfg := *cfg
	testCfg.DBName = name
	db, err := gorm.Open(mysql.Open(testCfg.FormatDSN()), &gorm.Config{})
	if err != nil {
		_ = root.Exec(fmt.Sprintf("DROP DATABASE `%s`", name)).Error
		t.Fatalf("连接测试库失败: %v", err)
	}
	t.Cleanup(func() { _ = root.Exec(fmt.Sprintf("DROP DATABASE `%s`", name)).Error })
	return db
}

// TestEnsureCollectMergeColumnsBackfillsExistingRows 验证升级路径:
// 老表 mac_collect 缺失合并规则三列时, ensureCollectMergeColumns 用带 DEFAULT 的 ADD COLUMN 补齐,
// MySQL 会以默认值回填已有行 —— 存量规则默认"合并开启/精确匹配/空值保留", 不改变既有采集行为。
// 同时验证幂等: 列已存在时不再 ALTER, 也不覆盖用户已修改的值。
func TestEnsureCollectMergeColumnsBackfillsExistingRows(t *testing.T) {
	db := tempMySQL(t)
	if err := db.AutoMigrate(&Collect{}); err != nil {
		t.Fatalf("AutoMigrate 失败: %v", err)
	}

	// 模拟升级前老表: 删掉三列
	for _, col := range []string{"collect_merge", "collect_merge_mode", "collect_merge_keep"} {
		if err := db.Exec("ALTER TABLE mac_collect DROP COLUMN " + col).Error; err != nil {
			t.Fatalf("删除列 %s 失败: %v", col, err)
		}
	}
	// 插入一条老规则(此时无合并字段)
	if err := db.Exec("INSERT INTO mac_collect (collect_name, collect_url) VALUES ('老规则','http://old')").Error; err != nil {
		t.Fatalf("插入老规则失败: %v", err)
	}

	if err := ensureCollectMergeColumns(db); err != nil {
		t.Fatalf("ensureCollectMergeColumns 失败: %v", err)
	}

	var c Collect
	if err := db.Where("collect_name = ?", "老规则").First(&c).Error; err != nil {
		t.Fatalf("回查老规则失败: %v", err)
	}
	if c.CollectMerge != 1 || c.CollectMergeMode != 0 || c.CollectMergeKeep != 1 {
		t.Errorf("存量行回填默认值错误: merge=%d mode=%d keep=%d (期望 1/0/1)", c.CollectMerge, c.CollectMergeMode, c.CollectMergeKeep)
	}

	// 幂等: 用户手动关闭合并后, 二次运行不得覆盖
	c.CollectMerge = 0
	if err := db.Save(&c).Error; err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if err := ensureCollectMergeColumns(db); err != nil {
		t.Fatalf("二次 ensureCollectMergeColumns 失败: %v", err)
	}
	var c2 Collect
	if err := db.First(&c2, c.CollectID).Error; err != nil {
		t.Fatalf("回查失败: %v", err)
	}
	if c2.CollectMerge != 0 {
		t.Errorf("幂等运行不应覆盖用户已设置的 collect_merge, 期望 0 实际 %d", c2.CollectMerge)
	}
}
