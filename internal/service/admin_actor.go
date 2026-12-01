package service

import (
	"errors"
	"strings"
	"time"

	"iycms/internal/model"
)

// ---------- 演员管理 ----------

// ActorQuery 演员查询参数
type ActorQuery struct {
	Keyword  string
	TypeID   int
	Status   int // -1=全部 0=待审 1=已审
	Sex      int // -1=全部 0=女 1=男 2=其他
	Sort     string
	Page     int
	PageSize int
}

// ListActors 演员列表
func (s *AdminService) ListActors(q ActorQuery) (*PageData, []model.Actor, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 || q.PageSize > 100 {
		q.PageSize = 20
	}
	db := s.db.Model(&model.Actor{})
	if q.TypeID > 0 {
		db = db.Where("type_id = ?", q.TypeID)
	}
	if q.Status >= 0 {
		db = db.Where("actor_status = ?", q.Status)
	}
	if q.Sex >= 0 {
		db = db.Where("actor_sex = ?", q.Sex)
	}
	if q.Keyword != "" {
		kw := "%" + strings.TrimSpace(q.Keyword) + "%"
		db = db.Where("actor_name LIKE ? OR actor_alias LIKE ?", kw, kw)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, nil, err
	}
	order := "actor_id DESC"
	switch q.Sort {
	case "hits":
		order = "actor_hits DESC"
	case "score":
		order = "actor_score DESC"
	case "name":
		order = "actor_name ASC"
	case "time":
		order = "actor_time DESC"
	}
	var list []model.Actor
	offset := (q.Page - 1) * q.PageSize
	if err := db.Order(order).Offset(offset).Limit(q.PageSize).Find(&list).Error; err != nil {
		return nil, nil, err
	}
	pd := &PageData{
		Page:     q.Page,
		PageSize: q.PageSize,
		Total:    total,
	}
	return pd, list, nil
}

// SaveActor 保存演员
func (s *AdminService) SaveActor(a *model.Actor) error {
	if a.ActorName == "" {
		return errors.New("演员名称不能为空")
	}
	if a.ActorID > 0 {
		return s.db.Save(a).Error
	}
	a.ActorTime = time.Now().Unix()
	a.ActorTimeAdd = time.Now().Unix()
	return s.db.Create(a).Error
}

// DeleteActor 删除演员
func (s *AdminService) DeleteActor(id int) error {
	return s.db.Delete(&model.Actor{}, id).Error
}
