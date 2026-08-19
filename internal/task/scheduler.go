package task

import (
	"log"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"iycms/internal/collector"
	"iycms/internal/model"
)

// Scheduler 定时采集调度器
type Scheduler struct {
	db   *gorm.DB
	mgr  *collector.Manager
	stop chan struct{}
}

func NewScheduler(db *gorm.DB, mgr *collector.Manager) *Scheduler {
	return &Scheduler{
		db:   db,
		mgr:  mgr,
		stop: make(chan struct{}),
	}
}

// Start 启动调度循环(每分钟检查一次)
func (s *Scheduler) Start() {
	log.Println("[调度] 定时采集调度器已启动")
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-ticker.C:
				s.check()
			}
		}
	}()
}

func (s *Scheduler) Stop() {
	close(s.stop)
}

// setting 读取站点设置(静默查询, 不存在返回默认值)
func (s *Scheduler) setting(key, def string) string {
	var row model.SiteSetting
	if err := s.db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).
		Where("skey = ?", key).First(&row).Error; err != nil {
		return def
	}
	return row.SValue
}

// IntervalMinutes 采集间隔(分钟), 0 表示关闭
func (s *Scheduler) IntervalMinutes() int {
	n, _ := strconv.Atoi(s.setting("collect_interval_minutes", "0"))
	return n
}

// modeHours 采集模式: today=今日增量 week=本周 all=全部(默认今日)
func (s *Scheduler) modeHours() int {
	switch s.setting("collect_interval_mode", "today") {
	case "week":
		return 168
	case "all":
		return 0
	}
	return 24
}

// check 每分钟执行: 逐规则判断是否到了定时采集时间, 达到则触发
// 支持两种定时方式(苹果CMS模式):
//   1. 定时时间(CollectTimer): 每天固定 HH:MM 采集, 逗号分隔多个时间点
//   2. 间隔小时(CollectInterval): 每隔 N 小时采集一次
// 上次启动时间取自任务表(重启安全, 不依赖内存状态)
func (s *Scheduler) check() {
	if s.mgr.RunningCount() > 0 {
		return // 有任务在跑, 等待下一轮
	}

	var rules []model.Collect
	if err := s.db.Find(&rules).Error; err != nil {
		log.Printf("[调度] 读取采集规则失败: %v", err)
		return
	}

	hours := s.modeHours()
	now := time.Now()
	for _, rule := range rules {
		if !s.shouldTrigger(rule, now) {
			continue
		}
		if _, err := s.mgr.Start(rule.CollectID, hours); err != nil {
			log.Printf("[调度] 启动规则[%s]失败: %v", rule.CollectName, err)
			continue
		}
		log.Printf("[调度] 已触发规则[%s]定时采集(模式=%s)", rule.CollectName, modeLabel(hours))
	}
}

// shouldTrigger 判断某规则此刻是否应触发定时采集
func (s *Scheduler) shouldTrigger(rule model.Collect, now time.Time) bool {
	timer := strings.TrimSpace(rule.CollectTimer)
	interval := rule.CollectInterval

	// 1. 定时时间模式: 每天固定 HH:MM
	if timer != "" {
		curHHMM := now.Format("15:04")
		for _, t := range strings.Split(timer, ",") {
			t = strings.TrimSpace(t)
			if t == curHHMM {
				return true
			}
		}
		return false // 配置了定时时间, 只在时间点触发, 不再看间隔
	}

	// 2. 间隔小时模式: 每隔 N 小时
	if interval > 0 {
		var lastStart int64
		s.db.Model(&model.CollectTask{}).
			Where("collect_id = ?", rule.CollectID).
			Select("COALESCE(MAX(start_time),0)").Scan(&lastStart)
		if lastStart > 0 && now.Sub(time.Unix(lastStart, 0)) < time.Duration(interval)*time.Hour {
			return false
		}
		return true
	}

	return false
}

func modeLabel(hours int) string {
	switch hours {
	case 24:
		return "今日"
	case 168:
		return "本周"
	}
	return "全部"
}
