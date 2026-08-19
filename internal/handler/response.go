package handler

import (
	"net/http"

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
