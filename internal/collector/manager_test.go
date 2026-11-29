package collector

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"iycms/internal/model"
	"iycms/internal/testutil"
)

func TestTruncUTF8(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"hello", 3, "hel"},
		{"hello", 10, "hello"}, // n >= len 原样返回
		{"", 5, ""},
		{"x", 0, "x"}, // n<=0 原样返回
		// 每个汉字 3 字节; n=4 会切在第二个字中间, 须回退到 3 字节边界
		{"你好", 4, "你"},
		{"你好", 3, "你"},
		{"你好", 6, "你好"},
		{"a你b", 4, "a你"}, // "a你"=4 字节, 刚好完整
	}
	for _, c := range cases {
		got := truncUTF8(c.in, c.n)
		if got != c.want {
			t.Errorf("truncUTF8(%q,%d) = %q, want %q", c.in, c.n, got, c.want)
		}
		if !utf8.ValidString(got) {
			t.Errorf("truncUTF8(%q,%d) 产生非法 UTF-8: %q", c.in, c.n, got)
		}
	}
}

// TestWatchTaskDoneChannel 验证 WatchTask 通过 done 信号可靠感知结束状态(修复 #7)
func TestWatchTaskDoneChannel(t *testing.T) {
	db, _ := testutil.MySQL(t)
	m := NewManager(db, nil, 0)

	cases := []struct {
		name   string
		final  string
		expect string
	}{
		{"finished→success", "finished", "success"},
		{"failed→fail", "failed", "fail"},
		{"stopped→fail", "stopped", "fail"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rt := &RunningTask{
				Task: &model.CollectTask{ID: 70, CollectID: 7},
				done: make(chan struct{}),
			}
			m.mu.Lock()
			m.tasks[70] = rt
			m.mu.Unlock()

			got := make(chan string, 1)
			go m.WatchTask(70, func(s string) { got <- s })

			// 模拟 runLoop 结束: 先写 finalStat 再关 done
			rt.statusMu.Lock()
			rt.finalStat = c.final
			rt.statusMu.Unlock()
			close(rt.done)

			select {
			case s := <-got:
				if s != c.expect {
					t.Fatalf("WatchTask 回调 = %q, 期望 %q", s, c.expect)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("WatchTask 超时未回调")
			}
		})
	}
}

// TestWriteLogTruncatesAndPrunes 验证日志字段截断与过期清理(修复 #6)
func TestWriteLogTruncatesAndPrunes(t *testing.T) {
	db, _ := testutil.MySQL(t)
	m := NewManager(db, nil, 0)

	// 超长 message / rule_name 必须按列宽截断且不破坏 UTF-8
	longMsg := strings.Repeat("采集消息内容", 60) // 6 字*60=360 字节 > 255
	longRule := strings.Repeat("规则", 40)    // 6*40=240? 2 字=6 字节*40=240 <60? 60 字节
	m.WriteLog(5, longRule, "manual", "success", longMsg, nil)

	var log model.CollectLog
	if err := db.Where("collect_id = ?", 5).Order("id DESC").First(&log).Error; err != nil {
		t.Fatalf("查询日志失败: %v", err)
	}
	if len(log.Message) > 255 || !utf8.ValidString(log.Message) {
		t.Errorf("message 未正确截断: len=%d valid=%v", len(log.Message), utf8.ValidString(log.Message))
	}
	if len(log.RuleName) > 60 || !utf8.ValidString(log.RuleName) {
		t.Errorf("rule_name 未正确截断: len=%d", len(log.RuleName))
	}

	// 写入一条 31 天前的旧日志, 再写一条 success 日志应触发过期清理
	old := &model.CollectLog{
		CollectID: 5, RuleName: "旧日志", Action: "manual", Status: "success",
		Message: "old", CreatedAt: time.Now().Add(-31 * 24 * time.Hour).Unix(),
	}
	if err := db.Create(old).Error; err != nil {
		t.Fatalf("创建旧日志失败: %v", err)
	}
	m.WriteLog(5, "规则", "manual", "success", "触发清理", nil)

	var remain int64
	if err := db.Model(&model.CollectLog{}).Where("id = ?", old.ID).Count(&remain).Error; err != nil {
		t.Fatalf("查询旧日志失败: %v", err)
	}
	if remain != 0 {
		t.Fatalf("过期日志未被清理, 仍剩 %d 条", remain)
	}
}
