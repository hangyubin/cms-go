package service

import (
	"errors"

	"gorm.io/gorm"

	"iycms/internal/model"
)

// ---------- 设置 ----------

// GetSettings 获取站点设置
func (s *AdminService) GetSettings() (map[string]string, error) {
	var rows []model.SiteSetting
	if err := s.db.Find(&rows).Error; err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, r := range rows {
		m[r.SKey] = r.SValue
	}
	return m, nil
}

// SaveSettings 保存站点设置
func (s *AdminService) SaveSettings(kv map[string]string) error {
	for k, v := range kv {
		var setting model.SiteSetting
		err := s.db.Where("skey = ?", k).First(&setting).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := s.db.Create(&model.SiteSetting{SKey: k, SValue: v}).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			if err := s.db.Model(&setting).Update("svalue", v).Error; err != nil {
				return err
			}
		}
	}
	// 站点信息变更后清理前台缓存
	s.cache.InvalidateHome()
	return nil
}
