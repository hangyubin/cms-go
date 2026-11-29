package collector

import (
	"context"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"sync"
	"time"
)

// userAgents 随机 UA 池(防资源站通过固定 UA 识别爬虫封 IP)
var userAgents = []string{
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/119.0 Safari/537.36 Edg/119.0",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:121.0) Gecko/20100101 Firefox/121.0",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.1 Safari/605.1.15",
	"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36",
	"Mozilla/5.0 (iPhone; CPU iPhone OS 17_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.1 Mobile/15E148 Safari/604.1",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/118.0 Safari/537.36",
}

// randomUserAgent 从 UA 池中随机选择。math/rand 顶层函数在并发下安全。
func randomUserAgent() string {
	return userAgents[rand.Intn(len(userAgents))]
}

// Fetcher HTTP 抓取器: 连接池 + 固定间隔限速 + 随机UA + 抖动延迟 + 超时 + 重试
// 防封 IP 策略:
//   - 全局固定间隔(所有 worker 共享同一间隔锁), 两次请求间隔固定 interval 秒
//   - 每次请求随机 UA
//   - 请求间随机抖动延迟, 打破固定速率的规律性
type Fetcher struct {
	client   *http.Client
	retry    int
	interval time.Duration // 两次请求的最小间隔
	mu       sync.Mutex
	lastReq  time.Time
}

// NewFetcher 创建抓取器
// intervalMs: 两次请求的固定间隔毫秒数(如 500 = 每 500ms 一个请求); timeoutSec: 单请求超时; retry: 失败重试次数
func NewFetcher(intervalMs, timeoutSec, retry int) *Fetcher {
	if intervalMs <= 0 {
		intervalMs = 500
	}
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	return &Fetcher{
		client: &http.Client{
			Timeout: time.Duration(timeoutSec) * time.Second,
			Transport: &http.Transport{
				MaxIdleConns:        20,
				MaxIdleConnsPerHost: 10,
				IdleConnTimeout:     30 * time.Second,
			},
		},
		retry:    retry,
		interval: time.Duration(intervalMs) * time.Millisecond,
	}
}

// waitInterval 等待直到距上次请求满 interval 秒(所有 worker 串行排队)
func (f *Fetcher) waitInterval(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	wait := f.interval - time.Since(f.lastReq)
	if wait > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	f.lastReq = time.Now()
	return nil
}

// Get 带固定间隔/抖动/重试的 GET 请求, 返回 (响应体, 最后一次 HTTP 状态码, 错误)
func (f *Fetcher) Get(ctx context.Context, url string) ([]byte, int, error) {
	var lastErr error
	var lastStatus int
	for i := 0; i <= f.retry; i++ {
		if err := f.waitInterval(ctx); err != nil {
			return nil, 0, err
		}
		// 随机抖动: 在固定间隔之上加 0~500ms 随机延迟, 打破请求规律性
		if err := sleepJitter(ctx, 500*time.Millisecond); err != nil {
			return nil, 0, err
		}
		body, status, err := f.doGet(ctx, url)
		lastStatus = status
		if err == nil {
			return body, status, nil
		}
		lastErr = err
		// 退避重试: 429 限流用更长退避(3s, 6s, 12s), 其他错误用指数退避(1s, 2s, 4s)
		backoff := time.Duration(1<<i) * time.Second
		if status == http.StatusTooManyRequests {
			backoff = time.Duration(3*(1<<i)) * time.Second
		}
		select {
		case <-ctx.Done():
			return nil, lastStatus, ctx.Err()
		case <-time.After(backoff):
		}
	}
	return nil, lastStatus, fmt.Errorf("请求失败(已重试%d次): %w", f.retry, lastErr)
}

// sleepJitter 随机抖动延迟(上限 d), 可被 ctx 取消
func sleepJitter(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	jitter := time.Duration(rand.Int63n(int64(d)))
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(jitter):
		return nil
	}
}

func (f *Fetcher) doGet(ctx context.Context, url string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	// 随机 UA + 常见浏览器请求头
	req.Header.Set("User-Agent", randomUserAgent())
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("Connection", "keep-alive")

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, url)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20)) // 32MB 上限
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}
