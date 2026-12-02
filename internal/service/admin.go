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
	VodCount   int64              `json:"vod_count"`
	TypeCount  int64              `json:"type_count"`
	ActorCount int64              `json:"actor_count"`
	RuleCount  int64              `json:"rule_count"`
	TodayAdded int64              `json:"today_added"`
	PendingVod int64              `json:"pending_vod"`
	TotalHits  int64              `json:"total_hits"`
	PlayToday  int64              `json:"play_today"`
	TopVods    []TopVodItem       `json:"top_vods"`
	RecentLogs []model.CollectLog `json:"recent_logs"`
}

// TopVodItem 热门影片项
type TopVodItem struct {
	VodID   int    `json:"vod_id"`
	VodName string `json:"vod_name"`
	VodHits int64  `json:"vod_hits"`
	VodPic  string `json:"vod_pic"`
}

// Dashboard 统计面板聚合查询(数量统计 + 热门影片 + 最近采集日志)
func (s *AdminService) Dashboard() *DashboardData {
	d := &DashboardData{}
	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()

	s.db.Model(&model.Vod{}).Count(&d.VodCount)
	s.db.Model(&model.Vod{}).Where("vod_time_add >= ?", todayStart).Count(&d.TodayAdded)
	s.db.Model(&model.Vod{}).Where("vod_status = 0").Count(&d.PendingVod)
	s.db.Model(&model.Type{}).Count(&d.TypeCount)
	s.db.Model(&model.Actor{}).Count(&d.ActorCount)
	s.db.Model(&model.Collect{}).Count(&d.RuleCount)
	s.db.Model(&model.PlayLog{}).Where("created_at >= ?", todayStart).Count(&d.PlayToday)
	s.db.Model(&model.Vod{}).Select("COALESCE(SUM(vod_hits), 0)").Scan(&d.TotalHits)

	// 热门影片 Top8(按累计人气)
	s.db.Model(&model.Vod{}).
		Select("vod_id, vod_name, vod_hits, vod_pic").
		Order("vod_hits DESC").
		Limit(8).
		Scan(&d.TopVods)

	// 最近采集日志(首页动态展示): 不返回 detail, 避免大字段拖慢首页
	s.db.Select("id, collect_id, rule_name, action, status, message, created_at").
		Order("id DESC").Limit(6).Find(&d.RecentLogs)

	return d
}

// DBInfo 数据库概要信息(供后台首页展示)
type DBInfo struct {
	Version    string  `json:"db_version"`
	Name       string  `json:"db_name"`
	SizeMB     float64 `json:"db_size"`
	TableCount int64   `json:"db_tables"`
}

// DBInfo 查询数据库版本/名称/体积/表数量(忽略单项查询失败, 返回已有结果)
func (s *AdminService) DBInfo() DBInfo {
	var info DBInfo
	s.db.Raw("SELECT VERSION()").Scan(&info.Version)
	s.db.Raw("SELECT COALESCE(DATABASE(), '')").Scan(&info.Name)
	s.db.Raw(`SELECT IFNULL(ROUND(SUM(data_length + index_length) / 1048576, 2), 0)
		FROM information_schema.tables WHERE table_schema = DATABASE()`).Scan(&info.SizeMB)
	s.db.Raw(`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE()`).Scan(&info.TableCount)
	return info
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
