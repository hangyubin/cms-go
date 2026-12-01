package service

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"iycms/internal/cache"
	"iycms/internal/model"
)

// AdminService 后台业务服务
type AdminService struct {
	db    *gorm.DB
	cache *cache.Cache
}

func NewAdminService(db *gorm.DB) *AdminService {
	return &AdminService{db: db, cache: cache.Default}
}

// 登录失败的统一错误(不区分"用户不存在"与"密码错误", 防止用户名枚举)
var (
	ErrInvalidCredentials = errors.New("用户名或密码错误")
	ErrAccountDisabled    = errors.New("账号已被禁用")
)

// Login 校验管理员凭据并记录最后登录信息, 返回 (adminID, adminName)。
func (s *AdminService) Login(username, password, clientIP string) (int, string, error) {
	var admin model.Admin
	if err := s.db.Where("admin_name = ?", username).First(&admin).Error; err != nil {
		return 0, "", ErrInvalidCredentials
	}
	if !admin.CheckPassword(password) {
		return 0, "", ErrInvalidCredentials
	}
	if admin.AdminStatus != 1 {
		return 0, "", ErrAccountDisabled
	}
	// 忽略更新失败: 不影响登录主流程
	s.db.Model(&admin).Updates(map[string]interface{}{
		"admin_last_login_time": time.Now().Unix(),
		"admin_last_login_ip":   clientIP,
	})
	return admin.AdminID, admin.AdminName, nil
}

// DashboardData 后台统计面板数据
type DashboardData struct {
	VodCount   int64          `json:"vod_count"`
	TypeCount  int64          `json:"type_count"`
	ActorCount int64          `json:"actor_count"`
	TaskCount  int64          `json:"task_count"`
	TypeDist   []TypeDistItem `json:"type_dist"`
	Trend      []TrendItem    `json:"trend"`
}

// TypeDistItem 分类视频分布项
type TypeDistItem struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

// TrendItem 最近 N 天新增视频趋势项
type TrendItem struct {
	Day   string `json:"day"`
	Count int64  `json:"count"`
}

// Dashboard 统计面板聚合查询(视频/分类/演员/任务数量 + 分类分布 Top10 + 近 7 天趋势)
func (s *AdminService) Dashboard() *DashboardData {
	d := &DashboardData{}
	s.db.Model(&model.Vod{}).Count(&d.VodCount)
	s.db.Model(&model.Type{}).Count(&d.TypeCount)
	s.db.Model(&model.Actor{}).Count(&d.ActorCount)
	s.db.Model(&model.CollectTask{}).Count(&d.TaskCount)

	s.db.Table("mac_type").
		Select("mac_type.type_name AS name, COUNT(mac_vod.vod_id) AS count").
		Joins("LEFT JOIN mac_vod ON mac_vod.type_id = mac_type.type_id").
		Where("mac_type.type_mid = ?", 1).
		Group("mac_type.type_id").
		Order("count DESC").
		Limit(10).
		Scan(&d.TypeDist)

	s.db.Raw(`SELECT DATE(FROM_UNIXTIME(vod_time_add)) AS day, COUNT(*) AS count
		FROM mac_vod WHERE vod_time_add > ? GROUP BY day ORDER BY day ASC`,
		time.Now().AddDate(0, 0, -7).Unix()).Scan(&d.Trend)
	return d
}

// ---------- 认证 ----------

// ChangePassword 修改当前管理员密码(校验原密码)
func (s *AdminService) ChangePassword(adminID int, oldPwd, newPwd string) error {
	var admin model.Admin
	if err := s.db.Where("admin_id = ?", adminID).First(&admin).Error; err != nil {
		return errors.New("账号不存在")
	}
	if !admin.CheckPassword(oldPwd) {
		return errors.New("原密码错误")
	}
	hash, err := model.HashPassword(newPwd)
	if err != nil {
		return fmt.Errorf("生成密码哈希失败: %w", err)
	}
	return s.db.Model(&admin).Update("admin_pwd", hash).Error
}
