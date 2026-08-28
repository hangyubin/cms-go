package middleware

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// CORS 跨域中间件(基于白名单校验 Origin)
// allowedOrigins: 逗号分隔的允许来源列表(如 "https://a.com,http://localhost:8080")
// 空值时仅允许同源请求; 含 "*" 时允许任意来源(仅开发环境使用)
func CORS(allowedOrigins string) gin.HandlerFunc {
	whitelist := buildOriginWhitelist(allowedOrigins)
	wildcard := whitelist["*"]

	if wildcard {
		slog.Warn("CORS 配置为允许任意来源(*), 生产环境请指定具体域名")
	} else if len(whitelist) == 0 {
		slog.Info("CORS 未配置允许来源, 仅允许同源请求")
	}

	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if origin != "" {
			if wildcard || whitelist[origin] {
				c.Header("Access-Control-Allow-Origin", origin)
				c.Header("Access-Control-Allow-Credentials", "true")
				c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization")
			}
		}
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// buildOriginWhitelist 解析逗号分隔的来源列表为 map
func buildOriginWhitelist(raw string) map[string]bool {
	m := map[string]bool{}
	for _, s := range strings.Split(raw, ",") {
		s = strings.TrimSpace(s)
		if s != "" {
			m[s] = true
		}
	}
	return m
}
