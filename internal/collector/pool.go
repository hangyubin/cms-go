package collector

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"iycms/internal/model"
)

// Job 单页采集任务
type Job struct {
	Rule    *model.Collect
	Page    int
	Hours   int         // 采集范围: 0=全部 24=今日 168=本周 (maccms 标准 h 参数)
	BindMap map[int]int // 全局分类绑定映射: 远程分类ID -> 本地分类ID(苹果CMS模式)
}

// JobResult 单页采集结果
type JobResult struct {
	Page       int
	TotalCount int           // 接口总条数
	PageCount  int           // 接口总页数
	Added      int           // 新增
	Updated    int           // 更新
	Skipped    int           // 未绑定本地分类而跳过(不入库)
	Vods       []VodSaveItem // 本页逐条影片处理明细(苹果CMS式过程日志)
	ItemsCount int           // 本页条目
	URL        string        // 实际请求的资源站 URL(供日志排查)
	StatusCode int           // HTTP 状态码(0 表示请求未发出/未获取到响应)
	DurationMs int64         // 本页请求+处理耗时(毫秒)
	Err        error
}

// Pool 并发采集 worker 池
type Pool struct {
	fetcher  *Fetcher
	pipeline *Pipeline
	workers  int
}

func NewPool(f *Fetcher, p *Pipeline, workers int) *Pool {
	if workers <= 0 {
		workers = 10
	}
	return &Pool{fetcher: f, pipeline: p, workers: workers}
}

// Workers 返回并发 worker 数
func (p *Pool) Workers() int { return p.workers }

// Run 启动 worker 池: 从 jobs 取任务, 处理结果统一发往 results, 直到 ctx 取消或 jobs 关闭
func (p *Pool) Run(ctx context.Context, jobs <-chan Job, results chan<- JobResult) {
	var wg sync.WaitGroup
	for i := 0; i < p.workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case job, ok := <-jobs:
					if !ok {
						return
					}
					res := p.process(ctx, id, job)
					select {
					case results <- res:
					case <-ctx.Done():
						return
					}
				}
			}
		}(i)
	}
	wg.Wait()
}

func (p *Pool) process(ctx context.Context, id int, job Job) JobResult {
	result := JobResult{Page: job.Page}
	// 防止 panic 导致 worker 退出
	defer func() {
		if r := recover(); r != nil {
			result.Err = fmt.Errorf("worker %d 异常: %v", id, r)
		}
	}()

	url := buildRuleURL(job.Rule, job.Page, job.Hours)
	result.URL = url
	start := time.Now()
	body, status, err := p.fetcher.Get(ctx, url)
	result.StatusCode = status
	result.DurationMs = time.Since(start).Milliseconds()
	if err != nil {
		result.Err = err
		return result
	}

	page, items, err := ParseAny(body, job.Rule.CollectType)
	if err != nil {
		result.Err = err
		return result
	}

	// 仅测试模式(collect_opt=1): 不实际入库, 只统计解析结果
	if job.Rule.CollectOpt == 1 {
		result.ItemsCount = len(items)
		result.TotalCount = page.Total
		result.PageCount = page.PageCount
		slog.Info("采集测试模式", "worker", id, "page", job.Page, "parsed", len(items))
		return result
	}

	added, updated, skipped, vods, err := p.pipeline.SaveBatch(items, job.BindMap, job.Rule)
	if err != nil {
		result.Err = err
		return result
	}
	result.Added = added
	result.Updated = updated
	result.Skipped = skipped
	result.Vods = vods
	result.ItemsCount = len(items)
	result.TotalCount = page.Total
	result.PageCount = page.PageCount
	slog.Info("采集页完成", "worker", id, "page", job.Page, "parsed", len(items), "added", added, "updated", updated, "skipped", skipped)
	return result
}

// RemoteType 远程分类(带资源站分类ID, 与苹果CMS绑定机制一致)
type RemoteType struct {
	TypeID   string `json:"type_id"`   // 资源站分类ID
	TypeName string `json:"type_name"` // 资源站分类名
}

// FetchRemoteTypes 抓取资源库远程分类列表, 供绑定分类
// 与苹果CMS一致: 用 ac=list 请求资源站, 解析返回的 <class><ty> 节点(一次拿全部分类)。
// 若资源站不支持 ac=list(未返回分类), 则回退为翻页聚合(videolist 的 tid/type 字段去重)。
func (p *Pool) FetchRemoteTypes(ctx context.Context, rule *model.Collect) ([]RemoteType, error) {
	// 1. 优先用 ac=list 一次获取全部分类
	body, _, err := p.fetcher.Get(ctx, buildListURL(rule))
	if err == nil {
		if types, perr := ParseTypes(body, rule.CollectType); perr == nil && len(types) > 0 {
			return types, nil
		}
	}

	// 2. 回退: 翻页聚合(部分资源站 ac=list 不返回 class 节点)
	return p.fetchTypesByPaging(ctx, rule)
}

// fetchTypesByPaging 翻页聚合远程分类(兜底方案)
func (p *Pool) fetchTypesByPaging(ctx context.Context, rule *model.Collect) ([]RemoteType, error) {
	const maxPages = 50
	seen := map[string]RemoteType{}
	for pg := 1; pg <= maxPages; pg++ {
		body, _, err := p.fetcher.Get(ctx, buildRuleURL(rule, pg, 0))
		if err != nil {
			if len(seen) > 0 {
				break
			}
			return nil, err
		}
		_, items, err := ParseAny(body, rule.CollectType)
		if err != nil {
			if len(seen) > 0 {
				break
			}
			return nil, err
		}
		if len(items) == 0 {
			break
		}
		for _, it := range items {
			name := strings.TrimSpace(it.TypeName)
			if name == "" {
				continue
			}
			id := strings.TrimSpace(it.TypeID)
			key := name
			if id != "" {
				key = "id:" + id
			}
			if _, ok := seen[key]; !ok {
				seen[key] = RemoteType{TypeID: id, TypeName: name}
			}
		}
	}
	list := make([]RemoteType, 0, len(seen))
	for _, v := range seen {
		list = append(list, v)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].TypeID != list[j].TypeID {
			return list[i].TypeID < list[j].TypeID
		}
		return list[i].TypeName < list[j].TypeName
	})
	return list, nil
}

// buildRuleURL 构造资源库分页接口 URL
// 标准 maccms 资源库: {url}&ac=videolist&pg={page}[&h={hours}]
// h 参数为接口标准时间过滤: 24=最近一天更新, 168=最近一周更新
func buildRuleURL(rule *model.Collect, page, hours int) string {
	base := strings.TrimSpace(rule.CollectURL)
	sep := "&"
	if !strings.Contains(base, "?") {
		sep = "?"
	}
	extra := rule.CollectParam
	if extra != "" && !strings.HasSuffix(extra, "&") {
		extra += "&"
	}
	u := fmt.Sprintf("%s%s%sac=videolist&pg=%d", base, sep, extra, page)
	if hours > 0 {
		u += fmt.Sprintf("&h=%d", hours)
	}
	return u
}

// buildListURL 构造 ac=list 请求(与苹果CMS一致, 用于获取资源站分类列表)
func buildListURL(rule *model.Collect) string {
	base := strings.TrimSpace(rule.CollectURL)
	sep := "&"
	if !strings.Contains(base, "?") {
		sep = "?"
	}
	extra := rule.CollectParam
	if extra != "" && !strings.HasSuffix(extra, "&") {
		extra += "&"
	}
	return fmt.Sprintf("%s%s%sac=list", base, sep, extra)
}
