package service

import (
	"errors"
	"strings"

	"iycms/internal/model"
)

// ---------- 播放器 ----------

// ListPlayers 播放器列表(按排序)
func (s *AdminService) ListPlayers() ([]model.Player, error) {
	var list []model.Player
	if err := s.db.Order("player_sort ASC, player_id ASC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// SavePlayer 新增/更新播放器
func (s *AdminService) SavePlayer(p *model.Player) error {
	if strings.TrimSpace(p.PlayerName) == "" {
		return errors.New("播放器名称不能为空")
	}
	if strings.TrimSpace(p.PlayerFlag) == "" {
		return errors.New("播放器标识(flag)不能为空")
	}
	p.PlayerFlag = strings.TrimSpace(p.PlayerFlag)
	if p.PlayerStatus == 0 && p.PlayerID == 0 {
		p.PlayerStatus = 1
	}
	// 检查 flag 是否重复(排除自身)
	var dup int64
	s.db.Model(&model.Player{}).
		Where("player_flag = ? AND player_id != ?", p.PlayerFlag, p.PlayerID).Count(&dup)
	if dup > 0 {
		return errors.New("播放器标识(flag)已存在")
	}
	if p.PlayerID > 0 {
		err := s.db.Model(p).
			Select("PlayerName", "PlayerSort", "PlayerStatus", "PlayerFlag", "PlayerType", "PlayerCode", "PlayerParse", "PlayerInfo").
			Updates(p).Error
		if err == nil {
			model.RefreshPlayerCache()
		}
		return err
	}
	err := s.db.Create(p).Error
	if err == nil {
		model.RefreshPlayerCache()
	}
	return err
}

// DeletePlayer 删除播放器
func (s *AdminService) DeletePlayer(id int) error {
	err := s.db.Delete(&model.Player{}, id).Error
	if err == nil {
		model.RefreshPlayerCache()
	}
	return err
}
