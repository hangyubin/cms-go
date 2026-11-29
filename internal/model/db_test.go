package model_test

import (
	"testing"

	"gorm.io/gorm"

	"iycms/internal/config"
	"iycms/internal/model"
	"iycms/internal/testutil"
)

func TestInit_InitialAdminAndSiteSettings(t *testing.T) {
	_, dbCfg := testutil.MySQL(t)

	cfg := config.Default()
	cfg.DB = dbCfg
	cfg.Server.AdminUser = "deployadmin"
	cfg.Server.AdminPass = "StrongPass123"
	cfg.Server.SiteName = "配置站名"
	cfg.Server.SiteKeywords = "测试,电影"
	cfg.Server.SiteDesc = "配置描述"

	if err := model.Init(cfg); err != nil {
		t.Fatalf("首次 Init 失败: %v", err)
	}

	var admin model.Admin
	if err := model.DB.Where("admin_name = ?", "deployadmin").First(&admin).Error; err != nil {
		t.Fatalf("应创建配置指定的管理员: %v", err)
	}
	if !admin.CheckPassword("StrongPass123") {
		t.Fatal("配置密码应校验通过")
	}

	firstHash := admin.AdminPwd
	if err := model.Init(cfg); err != nil {
		t.Fatalf("重复 Init 失败: %v", err)
	}
	if err := model.DB.Where("admin_name = ?", "deployadmin").First(&admin).Error; err != nil {
		t.Fatalf("重复查询管理员失败: %v", err)
	}
	if admin.AdminPwd != firstHash {
		t.Fatal("重复初始化不应重置已有管理员密码")
	}

	var setting model.SiteSetting
	if err := model.DB.Where("skey = ?", "site_name").First(&setting).Error; err != nil {
		t.Fatalf("应写入站点名设置: %v", err)
	}
	if setting.SValue != "配置站名" {
		t.Fatalf("站点名初始值错误: %q", setting.SValue)
	}

	if err := model.DB.Model(&model.SiteSetting{}).Where("skey = ?", "site_name").Update("svalue", "手动站名").Error; err != nil {
		t.Fatalf("更新站点名失败: %v", err)
	}
	if err := model.Init(cfg); err != nil {
		t.Fatalf("第三次 Init 失败: %v", err)
	}
	if err := model.DB.Where("skey = ?", "site_name").First(&setting).Error; err != nil {
		t.Fatalf("查询站点名失败: %v", err)
	}
	if setting.SValue != "手动站名" {
		t.Fatalf("重复初始化不应覆盖已有站点设置: %q", setting.SValue)
	}
}

func TestInit_DefaultAdminFallback(t *testing.T) {
	_, dbCfg := testutil.MySQL(t)
	cfg := config.Default()
	cfg.DB = dbCfg
	cfg.Server.AdminUser = ""
	cfg.Server.AdminPass = ""

	if err := model.Init(cfg); err != nil {
		t.Fatalf("Init 失败: %v", err)
	}
	var admin model.Admin
	if err := model.DB.Where("admin_name = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("应回退创建默认 admin: %v", err)
	}
	if !admin.CheckPassword("admin888") {
		t.Fatal("默认密码 admin888 应校验通过")
	}
	var missing model.Admin
	if err := model.DB.Where("admin_name = ?", "deployadmin").First(&missing).Error; err != gorm.ErrRecordNotFound {
		t.Fatal("未配置管理员时不应创建 deployadmin")
	}
}
