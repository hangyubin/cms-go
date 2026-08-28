package middleware

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

// ipLimiter 单个 IP 的限流器
type ipLimiter struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// RateLimiter 基于 IP 的内存限流中间件(防暴力破解)
// maxPerMin: 每分钟允许的最大请求数
func RateLimiter(maxPerMin int) gin.HandlerFunc {
	if maxPerMin <= 0 {
		maxPerMin = 10
	}
	var (
		mu       sync.Mutex
		visitors = make(map[string]*ipLimiter)
	)
	// 允许每秒 r 个请求, 桶容量为 maxPerMin(突发上限)
	r := rate.Every(time.Minute / time.Duration(maxPerMin))

	// 后台协程: 定期清理过期 IP 记录, 防止内存泄漏
	go func() {
		ticker := time.NewTicker(3 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			mu.Lock()
			for ip, v := range visitors {
				if time.Since(v.lastSeen) > 5*time.Minute {
					delete(visitors, ip)
				}
			}
			mu.Unlock()
		}
	}()

	getLimiter := func(ip string) *rate.Limiter {
		mu.Lock()
		defer mu.Unlock()
		v, ok := visitors[ip]
		if !ok {
			v = &ipLimiter{limiter: rate.NewLimiter(r, maxPerMin)}
			visitors[ip] = v
		}
		v.lastSeen = time.Now()
		return v.limiter
	}

	return func(c *gin.Context) {
		ip := c.ClientIP()
		limiter := getLimiter(ip)
		if !limiter.Allow() {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"code": 429,
				"msg":  "请求过于频繁, 请稍后再试",
			})
			return
		}
		c.Next()
	}
}
