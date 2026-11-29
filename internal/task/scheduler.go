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

// Starter 采集任务启动器抽象。
// 生产环境由 collector.Manager 实现；测试中可用 fake 替换，避免真实网络采集。
type Starter interface {
	RunningCount() int
	StartWithAction(collectID, hours int, action string) (*model.CollectTask, error)
	WatchTask(taskID int, done func(status string))
	WriteLog(collectID int, ruleName, action, status, message string, detail interface{})
}

// Scheduler 定时采集调度器
type Scheduler struct {
	db        *gorm.DB
	mgr       Starter
	now       func() time.Time
	stop      chan struct{}
	lastFired map[string]string // ruleKey -> "2006-01-02 15:04" 防止同一分钟重复触发
	retryMu   sync.Mutex
	retrySet  map[int]bool // 已重试过的规则(防止无限重试)
}

func NewScheduler(db *gorm.DB, mgr Starter) *Scheduler {
	return &Scheduler{
		db:        db,
		mgr:       mgr,
		now:       time.Now,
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

func (s *Scheduler) saveSetting(key, value string) error {
	var row model.SiteSetting
	err := s.db.Where("skey = ?", key).First(&row).Error
	if err == nil {
		return s.db.Model(&row).Update("svalue", value).Error
	}
	if err != gorm.ErrRecordNotFound {
		return err
	}
	return s.db.Create(&model.SiteSetting{SKey: key, SValue: value}).Error
}

// IntervalMinutes 采集间隔(分钟), 0 表示关闭
func (s *Scheduler) IntervalMinutes() int {
	n, _ := strconv.Atoi(s.setting("collect_interval_minutes", "0"))
	if n < 0 {
		return 0
	}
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

func (s *Scheduler) triggerKey(collectID int) string {
	return fmt.Sprintf("scheduler_last_trigger_%d", collectID)
}

func (s *Scheduler) lastTriggerAt(collectID int) int64 {
	n, _ := strconv.ParseInt(s.setting(s.triggerKey(collectID), "0"), 10, 64)
	return n
}

func (s *Scheduler) markTriggered(collectID int, now time.Time) {
	ruleKey := fmt.Sprintf("%d", collectID)
	s.lastFired[ruleKey] = now.Format("2006-01-02 15:04")
	if err := s.saveSetting(s.triggerKey(collectID), strconv.FormatInt(now.Unix(), 10)); err != nil {
		slog.Warn("写入调度触发时间失败", "rule_id", collectID, "err", err)
	}
}

// check 每分钟执行: 优先处理系统设置中的全局分钟级自动采集;
// 未启用全局采集时, 再按规则的固定时间/小时间隔触发。
func (s *Scheduler) check() {
	if s.mgr.RunningCount() > 0 {
		return // 有任务在跑, 等待下一轮
	}

	var rules []model.Collect
	if err := s.db.Find(&rules).Error; err != nil {
		slog.Error("读取采集规则失败", "err", err)
		return
	}

	now := s.now()
	if interval := s.IntervalMinutes(); interval > 0 {
		hours := s.modeHours()
		for _, rule := range rules {
			if !s.shouldGlobalTrigger(rule, now, interval) {
				continue
			}
			s.triggerRule(rule, hours, "auto_interval", now)
		}
		// 全局采集模式已按统一间隔接管本轮触发, 不再叠加规则级调度, 避免同轮重复采集。
		return
	}

	for _, rule := range rules {
		if !s.shouldTrigger(rule, now) {
			continue
		}
		s.triggerRule(rule, s.modeHours(), "timer_trigger", now)
	}
}

func (s *Scheduler) triggerRule(rule model.Collect, hours int, action string, now time.Time) bool {
	ruleKey := fmt.Sprintf("%d", rule.CollectID)
	nowKey := now.Format("2006-01-02 15:04")
	if s.lastFired[ruleKey] == nowKey {
		return false
	}

	// 先记录本轮触发时间: 即使启动失败也避免同一分钟反复重试; 失败会进入 checkRetry 流程。
	s.markTriggered(rule.CollectID, now)
	slog.Info("定时采集触发", "rule", rule.CollectName, "action", action, "mode", collector.ModeLabel(hours))
	s.writeLog(rule.CollectID, rule.CollectName, action, "running",
		fmt.Sprintf("定时采集已触发, 模式: %s", collector.ModeLabel(hours)), nil)

	task, err := s.mgr.StartWithAction(rule.CollectID, hours, action)
	if err != nil {
		slog.Error("启动采集规则失败", "rule", rule.CollectName, "err", err)
		s.writeLog(rule.CollectID, rule.CollectName, action, "fail",
			fmt.Sprintf("启动采集失败: %v", err), nil)
		s.retryMu.Lock()
		s.retrySet[rule.CollectID] = true
		s.retryMu.Unlock()
		return false
	}
	slog.Info("已触发规则定时采集", "rule", rule.CollectName, "task_id", task.ID, "mode", collector.ModeLabel(hours))
	// 异步监控任务完成(结果日志由 runLoop 写入), 更新重试标记
	go s.watchTask(task.ID, rule.CollectID)
	return true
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
	fiveMinAgo := s.now().Add(-5 * time.Minute).Unix()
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

func (s *Scheduler) shouldGlobalTrigger(rule model.Collect, now time.Time, interval int) bool {
	ruleKey := fmt.Sprintf("%d", rule.CollectID)
	nowKey := now.Format("2006-01-02 15:04")
	if s.lastFired[ruleKey] == nowKey {
		return false
	}
	last := s.lastTriggerAt(rule.CollectID)
	if last > 0 && now.Sub(time.Unix(last, 0)) < time.Duration(interval)*time.Minute {
		return false
	}
	return true
}

// shouldTrigger 判断某规则此刻是否应触发定时采集
func (s *Scheduler) shouldTrigger(rule model.Collect, now time.Time) bool {
	timer := strings.TrimSpace(rule.CollectTimer)
	interval := rule.CollectInterval
	ruleKey := fmt.Sprintf("%d", rule.CollectID)
	nowKey := now.Format("2006-01-02 15:04")

	// 1. 定时时间模式: 每天固定 HH:MM
	if timer != "" {
		curHHMM := now.Format("15:04")
		for _, t := range strings.Split(timer, ",") {
			t = strings.TrimSpace(t)
			if t == curHHMM {
				// 防止同一分钟内重复触发
				return s.lastFired[ruleKey] != nowKey
			}
		}
		return false // 配置了定时时间, 只在时间点触发, 不再看间隔
	}

	// 2. 间隔小时模式: 每隔 N 小时。上次触发时间持久化在 go_site_setting,
	//    不依赖 go_collect_task(成功任务会被自动清理)。
	if interval > 0 {
		if s.lastFired[ruleKey] == nowKey {
			return false
		}
		last := s.lastTriggerAt(rule.CollectID)
		if last > 0 && now.Sub(time.Unix(last, 0)) < time.Duration(interval)*time.Hour {
			return false
		}
		return true
	}

	return false
}
