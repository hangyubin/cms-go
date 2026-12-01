package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"iycms/internal/model"
)

// RunningTask 运行中的采集任务
type RunningTask struct {
	Task    *model.CollectTask
	Rule    *model.Collect
	BindMap map[int]int // 全局分类绑定映射(远程分类ID -> 本地分类ID)
	Action  string      // 触发方式: manual/timer_trigger/resume/retry(日志动作标识)
	Skipped int         // 因未绑定本地分类而跳过的条目数(不入库)
	// 本任务累计采集结果(由 runLoop 单协程累加, 无需加锁), 替代按时间窗口反查 vod 表,
	// 避免多规则并发时窗口重叠导致的统计误计。
	Added     int
	Updated   int
	typeStats map[string]*typeAcc // 分类名 -> 新增/更新数
	newNames  []string            // 新增影片名示例(最多 50)
	Cancel    context.CancelFunc
	ctx       context.Context
	done      chan struct{} // 任务结束时关闭, 供 WatchTask 可靠等待
	statusMu  sync.Mutex
	finalStat string // 结束状态: finished/failed/stopped
}

// typeAcc 单分类采集计数(运行期累加)
type typeAcc struct {
	Added   int64
	Updated int64
}

// Manager 采集任务管理器
type Manager struct {
	db       *gorm.DB
	pool     *Pool
	maxPages int
	mu       sync.Mutex
	tasks    map[int]*RunningTask
}

func NewManager(db *gorm.DB, pool *Pool, maxPages int) *Manager {
	m := &Manager{
		db:       db,
		pool:     pool,
		maxPages: maxPages,
		tasks:    map[int]*RunningTask{},
	}
	m.recoverCrashed()
	return m
}

// recoverCrashed 启动时恢复异常中断的任务
// 注意: 必须用 Updates 一次性更新, 链式 Update 会立即执行导致第二条 WHERE 匹配不到行
func (m *Manager) recoverCrashed() {
	m.db.Model(&model.CollectTask{}).
		Where("status = ?", "running").
		Updates(map[string]interface{}{
			"status":    "stopped",
			"error_msg": "服务重启中断",
			"end_time":  time.Now().Unix(),
		})
}

// Start 启动一个采集任务(手动触发, 日志动作 manual)
// hours 为采集范围: 0=全部 24=今日(最近一天更新) 168=本周(最近一周更新)
func (m *Manager) Start(collectID, hours int) (*model.CollectTask, error) {
	return m.startTask(collectID, hours, 1, "manual")
}

// StartWithAction 启动一个采集任务并指定触发方式(日志动作标识)
func (m *Manager) StartWithAction(collectID, hours int, action string) (*model.CollectTask, error) {
	return m.startTask(collectID, hours, 1, action)
}

// Resume 从中断处继续采集: 依据旧任务的进度创建新任务, 起始页 = 已完成页 + 1
func (m *Manager) Resume(taskID int) (*model.CollectTask, error) {
	var old model.CollectTask
	if err := m.db.First(&old, taskID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("任务不存在: #%d", taskID)
		}
		return nil, err
	}
	if old.Status == "running" {
		return nil, fmt.Errorf("任务#%d 仍在运行中", taskID)
	}
	startPage := old.CurrentPage + 1
	if old.TotalPages > 0 && startPage > old.TotalPages {
		return nil, fmt.Errorf("任务#%d 已采集到末页, 无需继续", taskID)
	}
	task, err := m.startTask(old.CollectID, old.Hours, startPage, "resume")
	if err != nil {
		return nil, err
	}
	slog.Info("采集任务中断处继续", "task_id", task.ID, "from_task", taskID, "start_page", startPage)
	return task, nil
}

// startTask 创建并启动任务(Start/Resume 公共逻辑)
func (m *Manager) startTask(collectID, hours, startPage int, action string) (*model.CollectTask, error) {
	if hours != 0 && hours != 24 && hours != 168 {
		return nil, fmt.Errorf("无效的采集范围: %d (仅支持 0/24/168)", hours)
	}
	if startPage < 1 {
		startPage = 1
	}
	m.mu.Lock()
	for _, t := range m.tasks {
		if t.Task.CollectID == collectID {
			m.mu.Unlock()
			return nil, fmt.Errorf("该采集规则已有任务在运行 (任务#%d)", t.Task.ID)
		}
	}
	m.mu.Unlock()

	// 加载规则
	var rule model.Collect
	if err := m.db.First(&rule, collectID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("采集规则不存在: #%d", collectID)
		}
		return nil, err
	}

	// 创建任务记录
	now := time.Now().Unix()
	task := &model.CollectTask{
		CollectID:   rule.CollectID,
		CollectName: rule.CollectName,
		Status:      "running",
		Hours:       hours,
		StartPage:   startPage,
		StartTime:   now,
	}
	if err := m.db.Create(task).Error; err != nil {
		return nil, err
	}

	// 加载分类绑定(仅保留本地分类真实存在的有效绑定)。
	// 与苹果CMS一致: 未绑定本地分类的数据不采集入库, 在入库环节逐条跳过(任务照常运行)。
	bindMap := m.LoadBindMap(rule.CollectURL)
	if len(bindMap) == 0 {
		slog.Warn("采集规则无有效分类绑定, 数据将被全部跳过(不入库)", "rule", rule.CollectName)
		m.WriteLog(task.CollectID, rule.CollectName, action, "running",
			"提示: 该规则没有有效的分类绑定, 未绑定的数据将被跳过(不入库)", nil)
	}

	ctx, cancel := context.WithCancel(context.Background())
	rt := &RunningTask{
		Task:      task,
		Rule:      &rule,
		BindMap:   bindMap,
		Action:    action,
		Cancel:    cancel,
		ctx:       ctx,
		done:      make(chan struct{}),
		typeStats: map[string]*typeAcc{},
		newNames:  make([]string, 0, 50),
	}
	m.mu.Lock()
	m.tasks[task.ID] = rt
	m.mu.Unlock()

	slog.Info("采集任务启动", "task_id", task.ID, "rule", rule.CollectName, "mode", ModeLabel(hours), "start_page", startPage)
	go m.runLoop(rt)
	return task, nil
}

// ModeLabel 采集范围名(供 collector/task 包共享)
func ModeLabel(hours int) string {
	switch hours {
	case 24:
		return "今日"
	case 168:
		return "本周"
	}
	return "全部"
}

// collectLogRetentionDays 采集日志自动保留天数, 超过即清理, 防止日志表无限增长
const collectLogRetentionDays = 30

// truncUTF8 按字节数安全截断: 截断点落在多字节字符中间时回退到上一个完整字符边界,
// 避免产生非法 UTF-8 字节序列导致 "Data too long" / "Incorrect string value" 报错。
func truncUTF8(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	cut := s[:n]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

// WriteLog 写入采集日志(定时/手动/重试/续采共用)
// 自动按列宽截断 rule_name/message, 避免超长文案导致写入失败; 并在写入汇总日志时清理过期日志。
func (m *Manager) WriteLog(collectID int, ruleName, action, status, message string, detail interface{}) {
	detailJSON := ""
	if detail != nil {
		if b, err := json.Marshal(detail); err == nil {
			detailJSON = string(b)
		}
	}
	log := &model.CollectLog{
		CollectID: collectID,
		RuleName:  truncUTF8(ruleName, 60),
		Action:    action,
		Status:    status,
		Message:   truncUTF8(message, 255),
		Detail:    detailJSON,
		CreatedAt: time.Now().Unix(),
	}
	if err := m.db.Create(log).Error; err != nil {
		slog.Error("写入采集日志失败", "err", err)
		return
	}
	// 汇总/结果日志写入后触发一次过期清理(过程日志 running 不触发, 避免每页都跑 DELETE)
	if status != "running" {
		m.pruneLogs()
	}
}

// pruneLogs 删除超过保留期的采集日志(created_at 有索引, 清理成本低)
func (m *Manager) pruneLogs() {
	cutoff := time.Now().Add(-collectLogRetentionDays * 24 * time.Hour).Unix()
	if err := m.db.Where("created_at < ?", cutoff).Delete(&model.CollectLog{}).Error; err != nil {
		slog.Warn("清理过期采集日志失败", "err", err)
	}
}

// WatchTask 监控采集任务直到结束, 通过回调通知最终结果("success"/"fail")。
// 优先等待 runLoop 在内存中关闭的 done 信号(可靠); 仅当任务已不在内存时回退查库。
// 结果日志已由 runLoop 在任务结束时写入, 此处仅用于调度器的重试标记等。
func (m *Manager) WatchTask(taskID int, done func(status string)) {
	notify := func(s string) {
		if done != nil {
			done(s)
		}
	}

	// 优先等待内存结束信号: 比轮询 DB 可靠 —— finished 任务结束后会被自动删除,
	// 同规则更新的中断任务记录也可能被清理, 单纯轮询会把失败误判为成功。
	m.mu.Lock()
	rt, ok := m.tasks[taskID]
	m.mu.Unlock()
	if ok {
		<-rt.done
		rt.statusMu.Lock()
		stat := rt.finalStat
		rt.statusMu.Unlock()
		if stat == "finished" {
			notify("success")
		} else {
			notify("fail")
		}
		return
	}

	// 回退: 任务已不在内存(可能在 WatchTask 调用前就结束并被清理)。
	// 有限轮询等待落库, 避免在 runLoop 保存最终状态前的毫秒级间隙读到陈旧的 running。
	for i := 0; i < 20; i++ {
		task, err := m.Progress(taskID)
		if err != nil || task.Status == "finished" {
			notify("success") // 记录已清理(完成自动删除)或标记完成
			return
		}
		if task.Status != "running" {
			notify("fail") // stopped/failed
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	notify("fail") // 超时仍 running, 视为异常
}

// writeTaskLog 任务结束时写结果日志(含分类统计与新增影片)
func (m *Manager) writeTaskLog(rt *RunningTask) {
	t := rt.Task
	if t == nil || t.CollectID == 0 {
		return
	}
	duration := time.Since(time.Unix(t.StartTime, 0)).Seconds()

	// 完成页数: 优先用接口总页数; 接口未返回总页数时, 用实际采集到的页码(CurrentPage)兜底,
	// 避免日志显示 "0 页"。
	donePages := t.TotalPages
	if donePages == 0 {
		donePages = t.CurrentPage
	}

	// 统计数据来自本任务运行期累加(rt.Added/Updated/typeStats/newNames), 不反查 vod 表时间窗口,
	// 避免多规则并发采集时窗口重叠导致的误计。
	totalAdded := int64(rt.Added)
	totalUpdated := int64(rt.Updated)
	stats := m.buildTypeStats(rt.typeStats)

	detail := map[string]interface{}{
		"task_id":    t.ID,
		"pages":      donePages,
		"total":      t.TotalCount,
		"success":    t.SuccessCount,
		"fail":       t.FailCount,
		"skipped":    rt.Skipped,
		"duration":   duration,
		"start_page": t.StartPage,
		"added":      totalAdded,
		"updated":    totalUpdated,
		"types":      stats,
		"new_names":  rt.newNames,
	}
	switch t.Status {
	case "finished":
		m.WriteLog(t.CollectID, t.CollectName, rt.Action, "success",
			fmt.Sprintf("采集完成: %d页, 新增%d部, 更新%d部, 跳过%d条, 失败%d条, 耗时%.1f秒",
				donePages, totalAdded, totalUpdated, rt.Skipped, t.FailCount, duration), detail)
	case "stopped":
		m.WriteLog(t.CollectID, t.CollectName, rt.Action, "stopped",
			fmt.Sprintf("采集被停止: 已完成%d页, 新增%d部, 更新%d部, 跳过%d条, 失败%d条, 耗时%.1f秒",
				donePages, totalAdded, totalUpdated, rt.Skipped, t.FailCount, duration), detail)
	default:
		m.WriteLog(t.CollectID, t.CollectName, rt.Action, "fail",
			fmt.Sprintf("采集%s: %s", t.Status, t.ErrorMsg), detail)
	}
}

// typeStat 分类采集统计(写入日志 detail, 供后台展示)
type typeStat struct {
	TypeID   int    `json:"type_id"`
	TypeName string `json:"type_name"`
	Added    int64  `json:"added"`
	Updated  int64  `json:"updated"`
}

// buildTypeStats 由运行期累加的分类计数构建日志统计, 并补查 type_id(供前端展示)
func (m *Manager) buildTypeStats(acc map[string]*typeAcc) []typeStat {
	stats := []typeStat{}
	if len(acc) == 0 {
		return stats
	}
	var types []model.Type
	m.db.Select("type_id, type_name").Find(&types)
	nameToID := make(map[string]int, len(types))
	for _, t := range types {
		nameToID[t.TypeName] = t.TypeID
	}
	for name, a := range acc {
		stats = append(stats, typeStat{TypeID: nameToID[name], TypeName: name, Added: a.Added, Updated: a.Updated})
	}
	sort.Slice(stats, func(i, j int) bool { return stats[i].TypeName < stats[j].TypeName })
	return stats
}

// ClearFinished 清空已结束的采集任务记录(运行中的保留)
func (m *Manager) ClearFinished() (int64, error) {
	res := m.db.Where("status <> ?", "running").Delete(&model.CollectTask{})
	return res.RowsAffected, res.Error
}

// FetchRemoteTypes 抓取规则的远程分类列表(供绑定分类)
func (m *Manager) FetchRemoteTypes(collectID int) ([]RemoteType, error) {
	var rule model.Collect
	if err := m.db.First(&rule, collectID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("采集规则不存在: #%d", collectID)
		}
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return m.pool.FetchRemoteTypes(ctx, &rule)
}

// FetchRemoteTypesByRule 根据规则内容(无需已保存 ID)抓取远程分类列表,
// 供前端在保存规则前实时获取远程分类并手动绑定本地分类
func (m *Manager) FetchRemoteTypesByRule(rule *model.Collect) ([]RemoteType, error) {
	if strings.TrimSpace(rule.CollectURL) == "" {
		return nil, fmt.Errorf("请先填写接口地址")
	}
	if rule.CollectType == 0 {
		rule.CollectType = 1 // 默认 XML
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return m.pool.FetchRemoteTypes(ctx, rule)
}

// BindType 绑定远程分类到本地分类(苹果CMS模式)
// collectURL 用于计算 cjflag, remoteTypeID 为远程分类ID, localTypeID 为本地分类ID(0=取消绑定/不采集)
func (m *Manager) BindType(collectURL string, remoteTypeID int, remoteName string, localTypeID int) error {
	url := strings.TrimSpace(collectURL)
	if url == "" {
		return fmt.Errorf("采集接口地址不能为空")
	}
	cjflag := model.CjFlag(url)
	bindKey := fmt.Sprintf("%s_%d", cjflag, remoteTypeID)

	// 查询本地分类名称(展示用), 同时校验分类可用: 必须是启用的视频分类
	localName := ""
	if localTypeID > 0 {
		var t model.Type
		if err := m.db.Where("type_id = ?", localTypeID).First(&t).Error; err != nil {
			return fmt.Errorf("本地分类不存在: #%d", localTypeID)
		}
		if t.TypeMid != 1 {
			return fmt.Errorf("只能绑定视频分类(当前分类模块为 %d)", t.TypeMid)
		}
		if t.TypeStatus != 1 {
			return fmt.Errorf("本地分类「%s」已禁用, 请先启用后再绑定", t.TypeName)
		}
		localName = t.TypeName
	}

	var bind model.CollectBind
	err := m.db.Where("bind_key = ?", bindKey).First(&bind).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		bind = model.CollectBind{
			BindKey:      bindKey,
			CjFlag:       cjflag,
			RemoteTypeID: remoteTypeID,
			RemoteName:   remoteName,
			LocalTypeID:  localTypeID,
			LocalName:    localName,
		}
		return m.db.Create(&bind).Error
	}
	if err != nil {
		return err
	}
	return m.db.Model(&bind).Updates(map[string]interface{}{
		"remote_name":   remoteName,
		"local_type_id": localTypeID,
		"local_name":    localName,
	}).Error
}

// ListBinds 查询某采集接口(cjflag)的全部绑定
func (m *Manager) ListBinds(collectURL string) ([]model.CollectBind, error) {
	cjflag := model.CjFlag(strings.TrimSpace(collectURL))
	var list []model.CollectBind
	if err := m.db.Where("cjflag = ?", cjflag).Order("remote_type_id ASC").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// ClearBinds 清除某采集接口(cjflag)的全部绑定
func (m *Manager) ClearBinds(collectURL string) (int64, error) {
	cjflag := model.CjFlag(strings.TrimSpace(collectURL))
	res := m.db.Where("cjflag = ?", cjflag).Delete(&model.CollectBind{})
	return res.RowsAffected, res.Error
}

// LoadBindMap 加载某采集接口的绑定映射: 远程分类ID -> 本地分类ID
// 仅保留本地分类真实存在(type 表中可查到)的绑定; 失效绑定(分类表重建/删除)视为未绑定,
// 对应条目不入库, 避免入库后分类显示为数字编号
func (m *Manager) LoadBindMap(collectURL string) map[int]int {
	cjflag := model.CjFlag(strings.TrimSpace(collectURL))
	var list []model.CollectBind
	m.db.Where("cjflag = ?", cjflag).Find(&list)
	out := make(map[int]int, len(list))
	if len(list) == 0 {
		return out
	}
	// 收集绑定的本地分类ID并校验是否仍存在于 type 表
	localIDs := make([]int, 0, len(list))
	for _, b := range list {
		if b.LocalTypeID > 0 {
			localIDs = append(localIDs, b.LocalTypeID)
		}
	}
	valid := map[int]bool{}
	if len(localIDs) > 0 {
		var types []model.Type
		m.db.Where("type_id IN ?", localIDs).Select("type_id").Find(&types)
		for _, t := range types {
			valid[t.TypeID] = true
		}
	}
	for _, b := range list {
		if b.LocalTypeID > 0 && valid[b.LocalTypeID] {
			out[b.RemoteTypeID] = b.LocalTypeID
		}
	}
	return out
}

// Stop 停止任务
func (m *Manager) Stop(taskID int) error {
	m.mu.Lock()
	rt, ok := m.tasks[taskID]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("任务不存在或已结束: #%d", taskID)
	}
	rt.Cancel()
	return nil
}

// Progress 查询任务状态
func (m *Manager) Progress(taskID int) (*model.CollectTask, error) {
	var t model.CollectTask
	if err := m.db.First(&t, taskID).Error; err != nil {
		return nil, err
	}
	// 若正在运行, 附加实时状态
	m.mu.Lock()
	_, running := m.tasks[taskID]
	m.mu.Unlock()
	if running {
		t.Status = "running"
	}
	return &t, nil
}

// ListTasks 任务列表
func (m *Manager) ListTasks(limit int) ([]model.CollectTask, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var tasks []model.CollectTask
	err := m.db.Order("id DESC").Limit(limit).Find(&tasks).Error
	// 标记运行中的
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range tasks {
		if _, ok := m.tasks[tasks[i].ID]; ok {
			tasks[i].Status = "running"
		}
	}
	return tasks, err
}

// RunningCount 运行中任务数
func (m *Manager) RunningCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.tasks)
}

// runLoop 任务主循环: 滑动窗口并发提交页码到 worker 池
// 保持最多 workers 个页在途, 每收到一个结果补充提交下一页, 直到:
//   - 达到接口总页数(pagecount) 或 配置最大页数(maxPages)
//   - 某页返回 0 条目(接口已无更多数据, 兜底防止无分页信息时死循环)
//   - 任务被停止
func (m *Manager) runLoop(rt *RunningTask) {
	jobs := make(chan Job)
	results := make(chan JobResult, m.pool.Workers())
	defer func() {
		close(jobs) // 通知 worker 退出, 防止 goroutine 泄漏
		if r := recover(); r != nil {
			rt.Task.ErrorMsg = fmt.Sprintf("任务异常: %v", r)
		}
		rt.Task.EndTime = time.Now().Unix()
		if rt.Task.Status == "running" {
			rt.Task.Status = "stopped"
		}
		// 记录最终状态并关闭结束信号: 必须在删除内存任务前完成, WatchTask 据此可靠感知结束
		rt.statusMu.Lock()
		rt.finalStat = rt.Task.Status
		rt.statusMu.Unlock()
		close(rt.done)
		m.mu.Lock()
		delete(m.tasks, rt.Task.ID)
		m.mu.Unlock()
		// 已完成的任务自动清理, 只保留运行中/中断的任务记录
		if rt.Task.Status == "finished" {
			m.db.Delete(&model.CollectTask{}, rt.Task.ID)
			slog.Info("采集任务已完成并自动清理", "task_id", rt.Task.ID)
		} else {
			m.db.Save(rt.Task)
			slog.Info("采集任务结束", "task_id", rt.Task.ID, "status", rt.Task.Status)
		}
		// 中断记录只保留每个规则最近一次: 清理同规则更旧的已停止/失败任务
		if err := m.db.Where("collect_id = ? AND id <> ? AND status IN ?",
			rt.Task.CollectID, rt.Task.ID, []string{"stopped", "failed"}).
			Delete(&model.CollectTask{}).Error; err != nil {
			slog.Warn("清理旧中断任务记录失败", "err", err)
		}
		// 任务结束时写结果日志(统计数据来自本任务运行期累加, 不依赖任务记录是否被清理)
		m.writeTaskLog(rt)
	}()
	go m.pool.Run(rt.ctx, jobs, results)

	window := m.pool.Workers()
	page := 1 // 下一个待提交页码
	if rt.Task.StartPage > 1 {
		page = rt.Task.StartPage // 从中断处继续
	}
	inFlight := 0 // 已提交未返回的页数
	donePages := 0
	pageCount := 0   // 已知总页数(0=未知, 等第一页结果)
	noMore := false  // 不再提交新页
	consecFails := 0 // 连续失败页计数(网络/DNS 故障时自动中止, 避免无意义请求翻完剩余页)

	for {
		// 尽量填满滑动窗口
		for !noMore && inFlight < window {
			// 尚未获知接口总页数时, 只保持 1 页在途探测: 避免在途页超出真实总页数造成重复抓取
			// (部分资源站对超界页码仍返回最后一页数据)。拿到 pagecount 后再填满窗口并发。
			if pageCount == 0 && inFlight >= 1 {
				break
			}
			if pageCount > 0 && page > pageCount {
				break
			}
			if m.maxPages > 0 && page > m.maxPages {
				break
			}
			select {
			case <-rt.ctx.Done():
				rt.Task.Status = "stopped"
				return
			case jobs <- Job{Rule: rt.Rule, Page: page, Hours: rt.Task.Hours, BindMap: rt.BindMap}:
				page++
				inFlight++
			}
		}

		// 无在途且无新页可提交 => 全部完成
		if inFlight == 0 {
			rt.Task.Status = "finished"
			return
		}

		var res JobResult
		select {
		case <-rt.ctx.Done():
			rt.Task.Status = "stopped"
			return
		case res = <-results:
			inFlight--
			donePages++
		}

		if res.PageCount > 0 {
			pageCount = res.PageCount
			rt.Task.TotalPages = res.PageCount
		}
		if res.TotalCount > 0 {
			rt.Task.TotalCount = res.TotalCount
		}
		rt.Skipped += res.Skipped // 累计未绑定分类而跳过的条目数
		// 累加本任务采集结果(新增/更新/按分类/新增片名), 供结束日志使用, 不依赖 vod 表时间窗口反查
		rt.Added += res.Added
		rt.Updated += res.Updated
		for _, vi := range res.Vods {
			if vi.Status != "added" && vi.Status != "updated" {
				continue
			}
			acc := rt.typeStats[vi.TypeName]
			if acc == nil {
				acc = &typeAcc{}
				rt.typeStats[vi.TypeName] = acc
			}
			if vi.Status == "added" {
				acc.Added++
				if len(rt.newNames) < 50 {
					rt.newNames = append(rt.newNames, vi.Name)
				}
			} else {
				acc.Updated++
			}
		}
		rt.Task.CurrentPage = rt.Task.StartPage - 1 + donePages // 绝对页码(续采保持进度连续)
		if res.Err != nil {
			rt.Task.FailCount++
			consecFails++
			rt.Task.ErrorMsg = fmt.Sprintf("第%d页: %v", res.Page, res.Err)
			// 采集过程日志: 记录每页失败原因
			m.WriteLog(rt.Task.CollectID, rt.Task.CollectName, rt.Action, "running",
				fmt.Sprintf("第%d页采集失败: %v", res.Page, res.Err),
				map[string]interface{}{
					"page":        res.Page,
					"failed":      true,
					"url":         res.URL,
					"status_code": res.StatusCode,
					"duration_ms": res.DurationMs,
				})
			slog.Warn("采集页失败", "task_id", rt.Task.ID, "page", res.Page, "err", res.Err)
			// 连续多页失败视为接口不可用(多为 DNS/网络故障), 中止任务等待人工续采
			if consecFails >= 5 {
				rt.Task.Status = "failed"
				rt.Task.ErrorMsg = fmt.Sprintf("连续%d页请求失败, 已自动中止(多为网络/DNS故障, 可稍后续采): %v", consecFails, res.Err)
				slog.Warn("采集连续失败自动中止", "task_id", rt.Task.ID, "consec_fails", consecFails)
				return
			}
		} else {
			consecFails = 0
			rt.Task.SuccessCount += res.ItemsCount
			// 采集过程日志: 记录每页结果(含逐条影片处理明细, 后台可实时查看苹果CMS式采集过程)
			m.WriteLog(rt.Task.CollectID, rt.Task.CollectName, rt.Action, "running",
				fmt.Sprintf("第%d页采集完成: 解析%d条, 新增%d部, 更新%d部, 跳过%d条",
					res.Page, res.ItemsCount, res.Added, res.Updated, res.Skipped),
				map[string]interface{}{
					"page":        res.Page,
					"parsed":      res.ItemsCount,
					"added":       res.Added,
					"updated":     res.Updated,
					"skipped":     res.Skipped,
					"url":         res.URL,
					"status_code": res.StatusCode,
					"duration_ms": res.DurationMs,
					"vods":        res.Vods,
				})
			// 空页且无报错: 接口已无更多数据, 停止翻页
			// (部分接口对超界页码仍返回最后一页数据, 此时靠 pagecount 终止)
			if res.ItemsCount == 0 {
				noMore = true
				if rt.Task.TotalPages == 0 {
					rt.Task.TotalPages = donePages
				}
			}
		}
		m.db.Save(rt.Task)
	}
}
