package service

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"iycms/internal/model"
)

// ---------- 采集规则 ----------

// ListCollects 采集规则列表
func (s *AdminService) ListCollects() ([]model.Collect, error) {
	var list []model.Collect
	if err := s.db.Order("collect_id DESC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// hhmmRe 校验 HH:MM 格式(时 0-23, 分 0-59)
var hhmmRe = regexp.MustCompile(`^([01]?\d|2[0-3]):[0-5]\d$`)

// normalizeCollectSchedule 校验并归一化规则的自动采集配置(保存层唯一入口, 保证入库数据合法且互斥):
//   - collect_timer(定时) 与 collect_interval(间隔) 互斥, 由前端"调度模式"决定, timer 非空时优先
//   - 校验 HH:MM 格式, 去重并补零归一, 非法返回错误
//   - collect_auto_range 限定 today/week/all, 空值默认 today
func normalizeCollectSchedule(c *model.Collect) error {
	c.CollectTimer = strings.TrimSpace(c.CollectTimer)
	if c.CollectTimer != "" {
		// 定时模式: 校验每个时间点并归一化为两位 HH:MM, 去重
		seen := map[string]bool{}
		clean := make([]string, 0)
		for _, p := range strings.Split(c.CollectTimer, ",") {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if !hhmmRe.MatchString(p) {
				return fmt.Errorf("定时时间格式错误: %q (应为 HH:MM, 如 02:00, 多个用逗号分隔)", p)
			}
			segs := strings.Split(p, ":")
			h, _ := strconv.Atoi(segs[0])
			m, _ := strconv.Atoi(segs[1])
			norm := fmt.Sprintf("%02d:%02d", h, m)
			if !seen[norm] {
				seen[norm] = true
				clean = append(clean, norm)
			}
		}
		c.CollectTimer = strings.Join(clean, ",")
		c.CollectInterval = 0 // 定时优先, 清空间隔避免歧义
	} else if c.CollectInterval > 0 {
		// 间隔模式(小时)
		if c.CollectInterval > 720 {
			c.CollectInterval = 720
		}
		c.CollectTimer = ""
	} else {
		// 不启用自动采集
		c.CollectTimer = ""
		c.CollectInterval = 0
	}
	// 范围归一化
	r := strings.TrimSpace(c.CollectAutoRange)
	if r != "today" && r != "week" && r != "all" {
		r = "today"
	}
	c.CollectAutoRange = r
	return nil
}

// SaveCollect 新增/更新采集规则
func (s *AdminService) SaveCollect(c *model.Collect) error {
	if c.CollectMid == 0 {
		c.CollectMid = 1
	}
	if c.CollectType == 0 {
		c.CollectType = 1
	}
	if err := normalizeCollectSchedule(c); err != nil {
		return err
	}
	if c.CollectID > 0 {
		// 先取出旧接口地址: cjflag = md5(collect_url), 地址变更后旧 cjflag 的分类绑定会静默失效,
		// 必须在同一事务内把 go_collect_bind 迁移到新 cjflag, 否则采集时 bindMap 全空、整批跳过。
		var old model.Collect
		oldURL := ""
		if err := s.db.First(&old, c.CollectID).Error; err == nil {
			oldURL = old.CollectURL
		}
		return s.db.Transaction(func(tx *gorm.DB) error {
			// Select 强制更新含零值字段(如 collect_opt=0 自动入库、collect_interval=0)
			if err := tx.Model(c).
				Select("CollectName", "CollectURL", "CollectType", "CollectMid", "CollectAppid",
					"CollectAppkey", "CollectParam", "CollectFilter", "CollectFilterFrom",
					"CollectFilterYear", "CollectFilterLang", "CollectFilterArea", "CollectFilterActor",
					"CollectOpt", "CollectSyncPicOpt", "CollectTypeBind",
					"CollectMerge", "CollectMergeMode", "CollectMergeKeep",
					"CollectTimer", "CollectInterval", "CollectAutoRange").
				Updates(c).Error; err != nil {
				return err
			}
			return migrateCollectBinds(tx, oldURL, c.CollectURL)
		})
	}
	return s.db.Create(c).Error
}

// migrateCollectBinds 采集接口地址变更时, 把旧 cjflag 下的分类绑定迁移到新 cjflag
// (同步更新 cjflag 与 bind_key = cjflag_tid), 避免地址修改后旧绑定静默失效。
// 若新 cjflag 下已存在同一远程分类的绑定, 保留新绑定、删除旧记录(防止 bind_key 唯一键冲突)。
func migrateCollectBinds(tx *gorm.DB, oldURL, newURL string) error {
	oldURL = strings.TrimSpace(oldURL)
	newURL = strings.TrimSpace(newURL)
	if oldURL == "" || oldURL == newURL {
		return nil
	}
	oldFlag := model.CjFlag(oldURL)
	newFlag := model.CjFlag(newURL)
	if oldFlag == newFlag {
		return nil
	}
	var oldBinds []model.CollectBind
	if err := tx.Where("cjflag = ?", oldFlag).Find(&oldBinds).Error; err != nil {
		return err
	}
	if len(oldBinds) == 0 {
		return nil
	}
	var existRemote []int
	if err := tx.Model(&model.CollectBind{}).Where("cjflag = ?", newFlag).
		Pluck("remote_type_id", &existRemote).Error; err != nil {
		return err
	}
	existSet := make(map[int]bool, len(existRemote))
	for _, id := range existRemote {
		existSet[id] = true
	}
	for _, b := range oldBinds {
		if existSet[b.RemoteTypeID] {
			if err := tx.Delete(&model.CollectBind{}, b.ID).Error; err != nil {
				return err
			}
			continue
		}
		newKey := fmt.Sprintf("%s_%d", newFlag, b.RemoteTypeID)
		if err := tx.Model(&model.CollectBind{}).Where("id = ?", b.ID).
			Updates(map[string]interface{}{"cjflag": newFlag, "bind_key": newKey}).Error; err != nil {
			return err
		}
	}
	return nil
}

// DeleteCollect 删除采集规则
func (s *AdminService) DeleteCollect(id int) error {
	// 有运行中任务时禁止删除
	var count int64
	s.db.Model(&model.CollectTask{}).
		Where("collect_id = ? AND status = 'running'", id).Count(&count)
	if count > 0 {
		return errors.New("该规则存在运行中的采集任务, 请先停止")
	}
	return s.db.Delete(&model.Collect{}, id).Error
}

// ---------- 采集日志 ----------

// ListCollectLogs 采集日志列表
func (s *AdminService) ListCollectLogs(collectID int, status, action string, page, pageSize int) (*PageData, []model.CollectLog, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 30
	}
	db := s.db.Model(&model.CollectLog{})
	if collectID > 0 {
		db = db.Where("collect_id = ?", collectID)
	}
	if status != "" {
		db = db.Where("status = ?", status)
	}
	if action != "" {
		db = db.Where("action = ?", action)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, nil, err
	}
	var list []model.CollectLog
	offset := (page - 1) * pageSize
	if err := db.Order("id DESC").Offset(offset).Limit(pageSize).Find(&list).Error; err != nil {
		return nil, nil, err
	}
	pd := &PageData{
		Page:     page,
		PageSize: pageSize,
		Total:    total,
	}
	return pd, list, nil
}

// ClearCollectLogs 清空采集日志(keepDays>0 时只清 keepDays 天前的)
func (s *AdminService) ClearCollectLogs(keepDays int) (int64, error) {
	db := s.db.Model(&model.CollectLog{})
	if keepDays > 0 {
		cutoff := time.Now().AddDate(0, 0, -keepDays).Unix()
		db = db.Where("created_at < ?", cutoff)
	} else {
		// GORM 全局删除保护: 不带 WHERE 的 Delete 会报 "WHERE conditions required"
		db = db.Where("1 = 1")
	}
	res := db.Delete(&model.CollectLog{})
	return res.RowsAffected, res.Error
}
