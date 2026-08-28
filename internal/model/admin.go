package model

import (
	"crypto/md5"
	"encoding/hex"
	"log/slog"

	"golang.org/x/crypto/bcrypt"
)

// Admin 后台管理员表 (mac_admin)
type Admin struct {
	AdminID          int    `gorm:"column:admin_id;primaryKey;autoIncrement" json:"admin_id"`
	AdminName        string `gorm:"column:admin_name;size:60" json:"admin_name"`
	AdminPwd         string `gorm:"column:admin_pwd;size:255" json:"-"`
	AdminStatus      int    `gorm:"column:admin_status" json:"admin_status"`
	AdminLastLoginTime int64 `gorm:"column:admin_last_login_time" json:"admin_last_login_time"`
	AdminLastLoginIp   string `gorm:"column:admin_last_login_ip;size:50" json:"admin_last_login_ip"`
}

func (Admin) TableName() string { return TableName("admin") }

// HashPassword 使用 bcrypt 生成密码哈希
func HashPassword(pwd string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(pwd), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

// CheckPassword 校验密码(兼容旧 MD5 哈希, 匹配后自动升级为 bcrypt)
func (a *Admin) CheckPassword(pwd string) bool {
	// 优先尝试 bcrypt
	if err := bcrypt.CompareHashAndPassword([]byte(a.AdminPwd), []byte(pwd)); err == nil {
		return true
	}
	// 回退: 旧版 MD5 比对, 匹配后自动升级为 bcrypt 写回数据库
	if a.AdminPwd == md5Hex(pwd) {
		if hash, err := HashPassword(pwd); err == nil {
			if DB != nil {
				if err := DB.Model(a).Update("admin_pwd", hash).Error; err != nil {
					slog.Warn("升级管理员密码哈希为bcrypt失败", "admin", a.AdminName, "err", err)
				} else {
					slog.Info("已自动升级管理员密码哈希为bcrypt", "admin", a.AdminName)
				}
			}
		}
		return true
	}
	return false
}

// md5Hex 计算 md5 值
func md5Hex(s string) string {
	h := md5.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}
