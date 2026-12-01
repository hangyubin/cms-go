package handler

import (
	"errors"
	"fmt"
	"log/slog"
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

// FailErr 面向前台公开接口的错误响应:
//   - 命中 service.PublicError 时展示其消息(如"视频不存在"等用户可读提示)
//   - 其余内部错误(数据库/解析失败等)记录日志并返回通用提示, 避免把表名/SQL 等内部细节泄露给访客
func FailErr(c *gin.Context, err error) {
	if err == nil {
		return
	}
	var pe *service.PublicError
	if errors.As(err, &pe) {
		Fail(c, pe.Msg)
		return
	}
	slog.Warn("前台接口错误", "path", c.Request.URL.Path, "err", err)
	Fail(c, "请求失败, 请稍后重试")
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
