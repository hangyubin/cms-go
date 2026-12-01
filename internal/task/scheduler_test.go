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
	hourses []int
}

func (f *fakeStarter) RunningCount() int { return 0 }

func (f *fakeStarter) StartWithAction(collectID, hours int, action string) (*model.CollectTask, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count++
	f.actions = append(f.actions, action)
	f.hourses = append(f.hourses, hours)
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

func (f *fakeStarter) lastAction() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.actions) == 0 {
		return ""
	}
	return f.actions[len(f.actions)-1]
}

func (f *fakeStarter) lastHours() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.hourses) == 0 {
		return -1
	}
	return f.hourses[len(f.hourses)-1]
}

// 间隔模式: 到达间隔触发一次, 同一分钟不重复, 超过间隔再次触发, 动作应为 interval
func TestScheduler_IntervalFiresOncePerInterval(t *testing.T) {
	db, _ := testutil.MySQL(t)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local)
	fake := &fakeStarter{}
	s := NewScheduler(db, fake)
	s.now = func() time.Time { return now }

	if err := db.Create(&model.Collect{
		CollectID: 1, CollectName: "间隔规则", CollectURL: "https://example.com/api",
		CollectInterval: 2, CollectAutoRange: "all",
	}).Error; err != nil {
		t.Fatalf("写入规则失败: %v", err)
	}
	// 上次触发在 3 小时前, 间隔 2 小时 → 应触发
	if err := s.saveSetting(s.triggerKey(1), time2str(now.Add(-3*time.Hour))); err != nil {
		t.Fatalf("写入上次触发时间失败: %v", err)
	}

	s.check()
	if got := fake.started(); got != 1 {
		t.Fatalf("到达间隔应触发 1 次, 实际 %d", got)
	}
	if fake.lastAction() != "interval" {
		t.Fatalf("间隔触发动作应为 interval, 实际 %q", fake.lastAction())
	}
	if fake.lastHours() != 0 {
		t.Fatalf("范围 all 应为 0 小时, 实际 %d", fake.lastHours())
	}

	// 同一分钟不应重复触发
	s.check()
	if got := fake.started(); got != 1 {
		t.Fatalf("同一分钟不应重复触发, 实际 %d", got)
	}

	// 推进 3 小时后再次触发
	now = now.Add(3 * time.Hour)
	s.check()
	if got := fake.started(); got != 2 {
		t.Fatalf("超过间隔应再次触发, 实际 %d", got)
	}
}

// 间隔模式依赖持久化的上次触发时间(成功任务会被 Manager 清理), 不依赖任务表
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
	if _, _, fire := s.decide(rule, now); fire {
		t.Fatal("距离上次触发不足 2 小时, 不应触发")
	}

	if err := s.saveSetting(s.triggerKey(1), time2str(now.Add(-3*time.Hour))); err != nil {
		t.Fatalf("写入上次触发时间失败: %v", err)
	}
	if action, _, fire := s.decide(rule, now); !fire || action != "interval" {
		t.Fatalf("距离上次触发超过 2 小时应触发 interval, 实际 fire=%v action=%q", fire, action)
	}
}

// 定时模式: 到点触发一次, 同一分钟不重复, 非定时分钟不触发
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
	if fake.lastAction() != "timer_trigger" {
		t.Fatalf("定时触发动作应为 timer_trigger, 实际 %q", fake.lastAction())
	}

	now = now.Add(time.Minute)
	s.check()
	if got := fake.started(); got != 1 {
		t.Fatalf("非定时分钟不应触发, 实际 %d", got)
	}
}

// 调度模式推导与互斥: timer 与 interval 同时配置时 timer 优先; 范围映射正确
func TestScheduler_ModeAndRange(t *testing.T) {
	cases := []struct {
		name   string
		rule   model.Collect
		mode   string
		hours  int
	}{
		{"全关", model.Collect{}, "off", 24},
		{"仅定时", model.Collect{CollectTimer: "02:00"}, "time", 24},
		{"仅间隔", model.Collect{CollectInterval: 6}, "interval", 24},
		{"定时优先于间隔", model.Collect{CollectTimer: "02:00", CollectInterval: 6}, "time", 24},
		{"范围本周", model.Collect{CollectInterval: 6, CollectAutoRange: "week"}, "interval", 168},
		{"范围全部", model.Collect{CollectInterval: 6, CollectAutoRange: "all"}, "interval", 0},
		{"范围非法默认今日", model.Collect{CollectInterval: 6, CollectAutoRange: "xxx"}, "interval", 24},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := scheduleMode(c.rule); got != c.mode {
				t.Fatalf("scheduleMode 应为 %q, 实际 %q", c.mode, got)
			}
			if got := ruleRangeHours(c.rule); got != c.hours {
				t.Fatalf("ruleRangeHours 应为 %d, 实际 %d", c.hours, got)
			}
		})
	}
}

func time2str(t time.Time) string {
	return strconv.FormatInt(t.Unix(), 10)
}
