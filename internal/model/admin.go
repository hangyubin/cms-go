package model

// Admin 后台管理员表 (mac_admin)
type Admin struct {
	AdminID     int    `gorm:"column:admin_id;primaryKey;autoIncrement" json:"admin_id"`
	AdminName   string `gorm:"column:admin_name;size:60" json:"admin_name"`
	AdminPwd    string `gorm:"column:admin_pwd;size:255" json:"-"`
	AdminStatus int    `gorm:"column:admin_status" json:"admin_status"`
	AdminLastLoginTime int64 `gorm:"column:admin_last_login_time" json:"admin_last_login_time"`
	AdminLastLoginIp   string `gorm:"column:admin_last_login_ip;size:50" json:"admin_last_login_ip"`
}

func (Admin) TableName() string { return TableName("admin") }

// CheckPassword 校验密码
func (a *Admin) CheckPassword(pwd string) bool {
	return a.AdminPwd == MD5(pwd)
}
