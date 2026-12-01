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

// ruleRangeHours 该规则自动采集的范围小时数: today=24(今日增量, 默认) week=168 all=0(全部)
// 每条规则独立配置, 不再使用全局设置
func ruleRangeHours(rule model.Collect) int {
	switch strings.TrimSpace(rule.CollectAutoRange) {
	case "week":
		return 168
	case "all":
		return 0
	}
	return 24
}

// scheduleMode 推导规则的调度模式(单一入口, 消除"全局>定时>间隔"的隐式优先级):
//
//	time     = 每天定时(collect_timer 非空)
//	interval = 间隔采集(collect_interval > 0)
//	off      = 不启用自动采集
//
// collect_timer 与 collect_interval 互斥(保存时由 service 归一化), 这里 timer 优先兜底
func scheduleMode(rule model.Collect) string {
	if strings.TrimSpace(rule.CollectTimer) != "" {
		return "time"
	}
	if rule.CollectInterval > 0 {
		return "interval"
	}
	return "off"
}

// timerPoints 解析 collect_timer 为 HH:MM 列表, 忽略格式不合法的项(保存层已校验)
func timerPoints(rule model.Collect) []string {
	out := make([]string, 0)
	for _, t := range strings.Split(rule.CollectTimer, ",") {
		t = strings.TrimSpace(t)
		if validHHMM(t) {
			out = append(out, t)
		}
	}
	return out
}

// validHHMM 校验 HH:MM 格式(时 0-23, 分 0-59)
func validHHMM(s string) bool {
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	h := (int(s[0]-'0'))*10 + int(s[1]-'0')
	m := (int(s[3]-'0'))*10 + int(s[4]-'0')
	return h >= 0 && h <= 23 && m >= 0 && m <= 59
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

// check 每分钟执行: 遍历所有规则, 由 decide 统一判定是否触发自动采集。
// 调度配置全部在规则级别(定时/间隔/范围), 不再有全局设置覆盖规则级配置。
func (s *Scheduler) check() {
	if s.mgr.RunningCount() > 0 {
		return // 有任务在跑, 等待下一轮(同一时间只允许一个采集任务)
	}

	var rules []model.Collect
	if err := s.db.Find(&rules).Error; err != nil {
		slog.Error("读取采集规则失败", "err", err)
		return
	}

	now := s.now()
	for _, rule := range rules {
		action, hours, fire := s.decide(rule, now)
		if !fire {
			continue
		}
		s.triggerRule(rule, hours, action, now)
	}
}

// decide 判定某规则此刻是否应触发自动采集, 返回 (动作, 采集范围小时数, 是否触发)。
// 动作: timer_trigger=每天定时到点  interval=间隔到期。
// 两层防重: 内存 lastFired 防同一分钟重复; 持久化 lastTriggerAt 防间隔内重复。
func (s *Scheduler) decide(rule model.Collect, now time.Time) (action string, hours int, fire bool) {
	if scheduleMode(rule) == "off" {
		return "", 0, false
	}
	ruleKey := strconv.Itoa(rule.CollectID)
	nowKey := now.Format("2006-01-02 15:04")
	if s.lastFired[ruleKey] == nowKey {
		return "", 0, false // 同一分钟已触发过
	}
	hours = ruleRangeHours(rule)

	if scheduleMode(rule) == "time" {
		cur := now.Format("15:04")
		for _, t := range timerPoints(rule) {
			if t == cur {
				return "timer_trigger", hours, true
			}
		}
		return "", 0, false
	}

	// interval 模式: 距离上次触发已满 N 小时(从未触发则立即触发一次)
	last := s.lastTriggerAt(rule.CollectID)
	if last > 0 && now.Sub(time.Unix(last, 0)) < time.Duration(rule.CollectInterval)*time.Hour {
		return "", 0, false
	}
	return "interval", hours, true
}

func (s *Scheduler) triggerRule(rule model.Collect, hours int, action string, now time.Time) bool {
	ruleKey := fmt.Sprintf("%d", rule.CollectID)
	nowKey := now.Format("2006-01-02 15:04")
	if s.lastFired[ruleKey] == nowKey {
		return false
	}

	// 先记录本轮触发时间: 即使启动失败也避免同一分钟反复重试; 失败会进入 checkRetry 流程。
	s.markTriggered(rule.CollectID, now)
	slog.Info("自动采集触发", "rule", rule.CollectName, "action", action, "range", collector.ModeLabel(hours))
	s.writeLog(rule.CollectID, rule.CollectName, action, "running",
		fmt.Sprintf("自动采集已触发, 范围: %s", collector.ModeLabel(hours)), nil)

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
	slog.Info("已触发规则自动采集", "rule", rule.CollectName, "task_id", task.ID, "range", collector.ModeLabel(hours))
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
		hours := ruleRangeHours(rule)
		slog.Info("自动采集失败重试", "rule", rule.CollectName)
		s.writeLog(collectID, rule.CollectName, "retry", "running", "自动采集失败后重试", nil)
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
