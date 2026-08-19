package collector

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"iycms/internal/model"
)

// RunningTask 运行中的采集任务
type RunningTask struct {
	Task    *model.CollectTask
	Rule    *model.Collect
	BindMap map[int]int // 全局分类绑定映射(远程分类ID -> 本地分类ID)
	Cancel  context.CancelFunc
	ctx     context.Context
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

// Start 启动一个采集任务
// hours 为采集范围: 0=全部 24=今日(最近一天更新) 168=本周(最近一周更新)
func (m *Manager) Start(collectID, hours int) (*model.CollectTask, error) {
	return m.startTask(collectID, hours, 1)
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
	task, err := m.startTask(old.CollectID, old.Hours, startPage)
	if err != nil {
		return nil, err
	}
	log.Printf("[采集] 任务#%d 由任务#%d 中断处继续(从第%d页)", task.ID, taskID, startPage)
	return task, nil
}

// startTask 创建并启动任务(Start/Resume 公共逻辑)
func (m *Manager) startTask(collectID, hours, startPage int) (*model.CollectTask, error) {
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

	ctx, cancel := context.WithCancel(context.Background())
	rt := &RunningTask{
		Task:    task,
		Rule:    &rule,
		BindMap: m.LoadBindMap(rule.CollectURL),
		Cancel:  cancel,
		ctx:     ctx,
	}
	m.mu.Lock()
	m.tasks[task.ID] = rt
	m.mu.Unlock()

	log.Printf("[采集] 任务#%d 启动: %s (范围=%s 起始页=%d)", task.ID, rule.CollectName, modeName(hours), startPage)
	go m.runLoop(rt)
	return task, nil
}

// modeName 采集范围名
func modeName(hours int) string {
	switch hours {
	case 24:
		return "今日"
	case 168:
		return "本周"
	}
	return "全部"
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

	// 查询本地分类名称(展示用)
	localName := ""
	if localTypeID > 0 {
		var t model.Type
		if err := m.db.Where("type_id = ?", localTypeID).First(&t).Error; err != nil {
			return fmt.Errorf("本地分类不存在: #%d", localTypeID)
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

// LoadBindMap 加载某采集接口的绑定映射: 远程分类ID -> 本地分类ID(仅 >0 的)
func (m *Manager) LoadBindMap(collectURL string) map[int]int {
	cjflag := model.CjFlag(strings.TrimSpace(collectURL))
	var list []model.CollectBind
	m.db.Where("cjflag = ?", cjflag).Find(&list)
	out := make(map[int]int, len(list))
	for _, b := range list {
		if b.LocalTypeID > 0 {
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
		m.mu.Lock()
		delete(m.tasks, rt.Task.ID)
		m.mu.Unlock()
		// 已完成的任务自动清理, 只保留运行中/中断的任务记录
		if rt.Task.Status == "finished" {
			m.db.Delete(&model.CollectTask{}, rt.Task.ID)
			log.Printf("[采集] 任务#%d 已完成, 已自动清理", rt.Task.ID)
		} else {
			m.db.Save(rt.Task)
			log.Printf("[采集] 任务#%d 结束: %s", rt.Task.ID, rt.Task.Status)
		}
	}()
	go m.pool.Run(rt.ctx, jobs, results)

	window := m.pool.Workers()
	page := 1     // 下一个待提交页码
	if rt.Task.StartPage > 1 {
		page = rt.Task.StartPage // 从中断处继续
	}
	inFlight := 0 // 已提交未返回的页数
	donePages := 0
	pageCount := 0  // 已知总页数(0=未知, 等第一页结果)
	noMore := false // 不再提交新页
	consecFails := 0 // 连续失败页计数(网络/DNS 故障时自动中止, 避免无意义请求翻完剩余页)

	for {
		// 尽量填满滑动窗口
		for !noMore && inFlight < window {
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
		rt.Task.CurrentPage = rt.Task.StartPage - 1 + donePages // 绝对页码(续采保持进度连续)
		if res.Err != nil {
			rt.Task.FailCount++
			consecFails++
			rt.Task.ErrorMsg = fmt.Sprintf("第%d页: %v", res.Page, res.Err)
			log.Printf("[采集] 任务#%d 第%d页失败: %v", rt.Task.ID, res.Page, res.Err)
			// 连续多页失败视为接口不可用(多为 DNS/网络故障), 中止任务等待人工续采
			if consecFails >= 5 {
				rt.Task.Status = "failed"
				rt.Task.ErrorMsg = fmt.Sprintf("连续%d页请求失败, 已自动中止(多为网络/DNS故障, 可稍后续采): %v", consecFails, res.Err)
				log.Printf("[采集] 任务#%d 连续%d页失败, 自动中止", rt.Task.ID, consecFails)
				return
			}
		} else {
			consecFails = 0
			rt.Task.SuccessCount += res.ItemsCount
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
