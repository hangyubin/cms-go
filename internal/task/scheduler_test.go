package task

import (
	"strconv"
	"sync"
	"testing"
	"time"

	"iycms/internal/model"
	"iycms/internal/testutil"
)

type fakeStarter struct {
	mu      sync.Mutex
	count   int
	actions []string
}

func (f *fakeStarter) RunningCount() int { return 0 }

func (f *fakeStarter) StartWithAction(collectID, hours int, action string) (*model.CollectTask, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count++
	f.actions = append(f.actions, action)
	return &model.CollectTask{ID: f.count, CollectID: collectID, Status: "running"}, nil
}

func (f *fakeStarter) WatchTask(taskID int, done func(status string)) {
	if done != nil {
		done("success")
	}
}

func (f *fakeStarter) WriteLog(collectID int, ruleName, action, status, message string, detail interface{}) {
}

func (f *fakeStarter) started() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.count
}

func TestScheduler_GlobalIntervalFiresOncePerInterval(t *testing.T) {
	db, _ := testutil.MySQL(t)
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.Local)
	fake := &fakeStarter{}
	s := NewScheduler(db, fake)
	s.now = func() time.Time { return now }

	if err := db.Create(&model.SiteSetting{SKey: "collect_interval_minutes", SValue: "1"}).Error; err != nil {
		t.Fatalf("写入间隔设置失败: %v", err)
	}
	if err := db.Create(&model.SiteSetting{SKey: "collect_interval_mode", SValue: "today"}).Error; err != nil {
		t.Fatalf("写入模式设置失败: %v", err)
	}
	if err := db.Create(&model.Collect{CollectID: 1, CollectName: "规则1", CollectURL: "https://example.com/api"}).Error; err != nil {
		t.Fatalf("写入规则失败: %v", err)
	}

	s.check()
	if got := fake.started(); got != 1 {
		t.Fatalf("首次到达间隔应触发 1 次, 实际 %d", got)
	}

	s.check()
	if got := fake.started(); got != 1 {
		t.Fatalf("同一分钟不应重复触发, 实际 %d", got)
	}

	now = now.Add(2 * time.Minute)
	s.check()
	if got := fake.started(); got != 2 {
		t.Fatalf("超过间隔应再次触发, 实际 %d", got)
	}
}

func TestScheduler_RuleIntervalPersistsAfterTaskCleanup(t *testing.T) {
	db, _ := testutil.MySQL(t)
	fake := &fakeStarter{}
	s := NewScheduler(db, fake)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local)

	if err := db.Create(&model.Collect{CollectID: 1, CollectName: "间隔规则", CollectURL: "https://example.com/api", CollectInterval: 2}).Error; err != nil {
		t.Fatalf("写入规则失败: %v", err)
	}
	// 模拟成功任务已被 Manager 清理: 任务表为空, 调度器必须依赖持久化触发时间。
	if err := db.Where("1 = 1").Delete(&model.CollectTask{}).Error; err != nil {
		t.Fatalf("清理任务表失败: %v", err)
	}

	var rule model.Collect
	if err := db.First(&rule, 1).Error; err != nil {
		t.Fatalf("读取规则失败: %v", err)
	}

	if err := s.saveSetting(s.triggerKey(1), time2str(now.Add(-1*time.Hour))); err != nil {
		t.Fatalf("写入上次触发时间失败: %v", err)
	}
	if s.shouldTrigger(rule, now) {
		t.Fatal("距离上次触发不足 2 小时, 不应触发")
	}

	if err := s.saveSetting(s.triggerKey(1), time2str(now.Add(-3*time.Hour))); err != nil {
		t.Fatalf("写入上次触发时间失败: %v", err)
	}
	if !s.shouldTrigger(rule, now) {
		t.Fatal("距离上次触发超过 2 小时, 应触发")
	}
}

func TestScheduler_FixedTimerDoesNotRepeatInSameMinute(t *testing.T) {
	db, _ := testutil.MySQL(t)
	now := time.Date(2026, 1, 1, 9, 30, 30, 0, time.Local)
	fake := &fakeStarter{}
	s := NewScheduler(db, fake)
	s.now = func() time.Time { return now }

	if err := db.Create(&model.Collect{CollectID: 1, CollectName: "定时规则", CollectURL: "https://example.com/api", CollectTimer: "09:30"}).Error; err != nil {
		t.Fatalf("写入规则失败: %v", err)
	}

	s.check()
	s.check()
	if got := fake.started(); got != 1 {
		t.Fatalf("同一分钟定时应只触发 1 次, 实际 %d", got)
	}

	now = now.Add(time.Minute)
	s.check()
	if got := fake.started(); got != 1 {
		t.Fatalf("非定时分钟不应触发, 实际 %d", got)
	}
}

func time2str(t time.Time) string {
	return strconv.FormatInt(t.Unix(), 10)
}
