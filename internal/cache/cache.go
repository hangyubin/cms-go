package cache

import (
	"sync"
	"time"
)

type entry struct {
	value   interface{}
	expireAt time.Time
}

// Cache 简单内存 TTL 缓存
type Cache struct {
	mu    sync.RWMutex
	items map[string]entry
	ttl   time.Duration
}

func New(ttl time.Duration) *Cache {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	c := &Cache{items: map[string]entry{}, ttl: ttl}
	go c.gc()
	return c
}

func (c *Cache) Get(key string) (interface{}, bool) {
	c.mu.RLock()
	e, ok := c.items[key]
	c.mu.RUnlock()
	if !ok {
		return nil, false
	}
	if time.Now().After(e.expireAt) {
		c.mu.Lock()
		delete(c.items, key)
		c.mu.Unlock()
		return nil, false
	}
	return e.value, true
}

func (c *Cache) Set(key string, value interface{}) {
	c.mu.Lock()
	c.items[key] = entry{value: value, expireAt: time.Now().Add(c.ttl)}
	c.mu.Unlock()
}

func (c *Cache) Del(key string) {
	c.mu.Lock()
	delete(c.items, key)
	c.mu.Unlock()
}

func (c *Cache) gc() {
	ticker := time.NewTicker(c.ttl)
	defer ticker.Stop()
	for range ticker.C {
		now := time.Now()
		c.mu.Lock()
		for k, e := range c.items {
			if now.After(e.expireAt) {
				delete(c.items, k)
			}
		}
		c.mu.Unlock()
	}
}

// Default 全局缓存。首页等前台只读缓存使用较短 TTL,
// 后台新增/采集后前台能在短时间内自动刷新(并在采集成功后主动 Del 失效)。
var Default = New(60 * time.Second)
