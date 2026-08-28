package task

import (
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"iycms/internal/collector"
	"iycms/internal/model"
)

// Scheduler 定时采集调度器
type Scheduler struct {
	db        *gorm.DB
	mgr       *collector.Manager
	stop      chan struct{}
	lastFired map[string]string // ruleKey -> "2006-01-02 15:04" 防止同一分钟重复触发
	retryMu   sync.Mutex
	retrySet  map[int]bool // 已重试过的规则(防止无限重试)
}

func NewScheduler(db *gorm.DB, mgr *collector.Manager) *Scheduler {
	return &Scheduler{
		db:        db,
		mgr:       mgr,
		stop:      make(chan struct{}),
		lastFired: make(map[string]string),
		retrySet:  make(map[int]bool),
	}
}

// Start 启动调度循环(每分钟检查一次)
func (s *Scheduler) Start() {
	slog.Info("定时采集调度器已启动")
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-ticker.C:
				s.check()
				s.checkRetry()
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

// writeLog 写入采集日志(委托给 Manager, 定时/手动共用)
func (s *Scheduler) writeLog(collectID int, ruleName, action, status, message string, detail interface{}) {
	s.mgr.WriteLog(collectID, ruleName, action, status, message, detail)
}

// check 每分钟执行: 逐规则判断是否到了定时采集时间, 达到则触发
func (s *Scheduler) check() {
	if s.mgr.RunningCount() > 0 {
		return // 有任务在跑, 等待下一轮
	}

	var rules []model.Collect
	if err := s.db.Find(&rules).Error; err != nil {
		slog.Error("读取采集规则失败", "err", err)
		return
	}

	hours := s.modeHours()
	now := time.Now()
	nowKey := now.Format("2006-01-02 15:04")
	for _, rule := range rules {
		if !s.shouldTrigger(rule, now, nowKey) {
			continue
		}
		slog.Info("定时采集触发", "rule", rule.CollectName, "mode", collector.ModeLabel(hours))
		// 写入触发日志
		s.writeLog(rule.CollectID, rule.CollectName, "timer_trigger", "running",
			fmt.Sprintf("定时采集已触发, 模式: %s", collector.ModeLabel(hours)), nil)

		task, err := s.mgr.StartWithAction(rule.CollectID, hours, "timer_trigger")
		if err != nil {
			slog.Error("启动采集规则失败", "rule", rule.CollectName, "err", err)
			s.writeLog(rule.CollectID, rule.CollectName, "timer_trigger", "fail",
				fmt.Sprintf("启动采集失败: %v", err), nil)
			// 标记需要重试
			s.retryMu.Lock()
			s.retrySet[rule.CollectID] = true
			s.retryMu.Unlock()
			continue
		}
		slog.Info("已触发规则定时采集", "rule", rule.CollectName, "task_id", task.ID, "mode", collector.ModeLabel(hours))
		// 异步监控任务完成(结果日志由 runLoop 写入), 更新重试标记
		go s.watchTask(task.ID, rule.CollectID)
	}
}

// watchTask 异步监控采集任务完成(结果日志由 Manager 的 runLoop 写入), 结束后更新重试标记
func (s *Scheduler) watchTask(taskID, collectID int) {
	s.mgr.WatchTask(taskID, func(status string) {
		s.retryMu.Lock()
		if status == "success" {
			delete(s.retrySet, collectID)
		} else {
			s.retrySet[collectID] = true
		}
		s.retryMu.Unlock()
	})
}

// checkRetry 检查是否有失败的规则需要重试(5分钟后重试一次)
func (s *Scheduler) checkRetry() {
	if s.mgr.RunningCount() > 0 {
		return
	}
	s.retryMu.Lock()
	defer s.retryMu.Unlock()
	if len(s.retrySet) == 0 {
		return
	}
	// 检查最近5分钟内是否有失败日志
	fiveMinAgo := time.Now().Add(-5 * time.Minute).Unix()
	for collectID := range s.retrySet {
		var rule model.Collect
		if err := s.db.First(&rule, collectID).Error; err != nil {
			delete(s.retrySet, collectID)
			continue
		}
		// 检查是否已有重试记录(避免无限重试, 只重试一次)
		var retryCount int64
		s.db.Model(&model.CollectLog{}).
			Where("collect_id = ? AND action = ? AND status = ? AND created_at > ?",
				collectID, "retry", "running", fiveMinAgo).
			Count(&retryCount)
		if retryCount > 0 {
			// 已经重试过, 清除标记
			delete(s.retrySet, collectID)
			continue
		}
		hours := s.modeHours()
		slog.Info("定时采集失败重试", "rule", rule.CollectName)
		s.writeLog(collectID, rule.CollectName, "retry", "running", "定时采集失败后自动重试", nil)
		task, err := s.mgr.StartWithAction(collectID, hours, "retry")
		if err != nil {
			slog.Error("重试采集失败", "rule", rule.CollectName, "err", err)
			s.writeLog(collectID, rule.CollectName, "retry", "fail",
				fmt.Sprintf("重试启动失败: %v", err), nil)
			delete(s.retrySet, collectID) // 不再重试
			continue
		}
		// 清除原始标记(已启动重试)
		delete(s.retrySet, collectID)
		go s.watchTask(task.ID, collectID)
	}
}

// shouldTrigger 判断某规则此刻是否应触发定时采集
func (s *Scheduler) shouldTrigger(rule model.Collect, now time.Time, nowKey string) bool {
	timer := strings.TrimSpace(rule.CollectTimer)
	interval := rule.CollectInterval
	ruleKey := fmt.Sprintf("%d", rule.CollectID)

	// 1. 定时时间模式: 每天固定 HH:MM
	if timer != "" {
		curHHMM := now.Format("15:04")
		for _, t := range strings.Split(timer, ",") {
			t = strings.TrimSpace(t)
			if t == curHHMM {
				// 防止同一分钟内重复触发
				if s.lastFired[ruleKey] == nowKey {
					return false
				}
				s.lastFired[ruleKey] = nowKey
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
