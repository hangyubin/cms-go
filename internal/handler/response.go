package handler

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"iycms/internal/service"
)

// 统一响应格式: {code, msg, data}

func OK(c *gin.Context, data interface{}) {
	c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "ok", "data": data})
}

func OKMsg(c *gin.Context, msg string, data interface{}) {
	c.JSON(http.StatusOK, gin.H{"code": 0, "msg": msg, "data": data})
}

func Fail(c *gin.Context, msg string) {
	c.JSON(http.StatusOK, gin.H{"code": 1, "msg": msg})
}

func FailCode(c *gin.Context, code int, msg string) {
	c.JSON(http.StatusOK, gin.H{"code": code, "msg": msg})
}

// PageResult 分页响应
func PageResult(c *gin.Context, pd *service.PageData, list interface{}) {
	c.JSON(http.StatusOK, gin.H{
		"code": 0, "msg": "ok",
		"data": gin.H{
			"page":      pd.Page,
			"pagecount": pd.PageCount,
			"total":     pd.Total,
			"pagesize":  pd.PageSize,
			"list":      list,
		},
	})
}

// parseIntParam 解析路径参数为 int, 失败时返回 (0, true) 并已写入错误响应
func parseIntParam(c *gin.Context, key string) (int, bool) {
	v, err := strconv.Atoi(c.Param(key))
	if err != nil || v <= 0 {
		Fail(c, fmt.Sprintf("参数 %s 无效", key))
		return 0, false
	}
	return v, true
}

// intQuerySafe 解析查询参数为 int, 失败时返回 (0, true) 并已写入错误响应
func intQuerySafe(c *gin.Context, key string) (int, bool) {
	s := c.Query(key)
	if s == "" {
		return 0, true // 允许空值(非必需参数)
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		Fail(c, fmt.Sprintf("参数 %s 无效", key))
		return 0, false
	}
	return v, true
}

// intQueryDefault 解析查询参数为 int, 空值时返回默认值
func intQueryDefault(c *gin.Context, key string, def int) int {
	s := c.Query(key)
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return v
}
