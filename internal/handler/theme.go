package handler

import (
	"github.com/gin-gonic/gin"

	"iycms/internal/theme"
)

// ThemeHandler 主题管理 API(后台: 列出/切换前台模板)
type ThemeHandler struct {
	mgr *theme.Manager
}

func NewThemeHandler(mgr *theme.Manager) *ThemeHandler {
	return &ThemeHandler{mgr: mgr}
}

// List 列出全部可用主题
func (h *ThemeHandler) List(c *gin.Context) {
	OK(c, h.mgr.List())
}

// Switch 切换当前主题(运行时生效)
func (h *ThemeHandler) Switch(c *gin.Context) {
	var req struct {
		Name string `json:"name" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Name == "" {
		Fail(c, "请指定主题名称")
		return
	}
	if err := h.mgr.Switch(req.Name); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "已切换主题: "+req.Name, gin.H{"name": req.Name, "build_tag": h.mgr.BuildTag()})
}

// GetConfig 读取当前主题配置(后台配置面板)
func (h *ThemeHandler) GetConfig(c *gin.Context) {
	OK(c, h.mgr.GetConfig())
}

// SaveConfig 保存当前主题配置(写入主题目录, 前台立即生效)
func (h *ThemeHandler) SaveConfig(c *gin.Context) {
	var cfg theme.Config
	if err := c.ShouldBindJSON(&cfg); err != nil {
		Fail(c, "配置参数错误")
		return
	}
	if err := h.mgr.SaveConfig(&cfg); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "已保存主题配置, 前台立即生效", nil)
}

// Upload 上传主题 zip 包并解压到 templates/ 目录
func (h *ThemeHandler) Upload(c *gin.Context) {
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		Fail(c, "请选择 zip 文件")
		return
	}
	defer file.Close()

	// 限制文件大小 50MB
	const maxSize = 50 << 20
	if header.Size > maxSize {
		Fail(c, "文件超过 50MB 限制")
		return
	}
	if header.Size == 0 {
		Fail(c, "文件为空")
		return
	}

	name, err := h.mgr.InstallTheme(file, header.Size)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "主题安装成功: "+name, gin.H{"name": name})
}
