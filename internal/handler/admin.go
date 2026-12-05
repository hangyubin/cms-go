package handler

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"iycms/internal/collector"
	"iycms/internal/middleware"
	"iycms/internal/model"
	"iycms/internal/service"
	"iycms/internal/util"
)

// AdminHandler 后台 API
type AdminHandler struct {
	svc      *service.AdminService
	collectM *collector.Manager
}

func NewAdminHandler(svc *service.AdminService, collectM *collector.Manager) *AdminHandler {
	return &AdminHandler{svc: svc, collectM: collectM}
}

// ---------- 认证 ----------

// Login 管理员登录
func (h *AdminHandler) Login(c *gin.Context) {
	var req struct {
		Username string `json:"username" binding:"required"`
		Password string `json:"password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "请输入用户名和密码")
		return
	}
	id, name, err := h.svc.Login(req.Username, req.Password, c.ClientIP())
	if err != nil {
		Fail(c, err.Error())
		return
	}
	token, err := middleware.GenerateToken(id, name)
	if err != nil {
		Fail(c, "生成 token 失败")
		return
	}
	OK(c, gin.H{"token": token, "name": name})
}

// LoginConfig 登录页外观配置(公开接口, 登录前可访问: 背景预设 + 自定义主题色)
func (h *AdminHandler) LoginConfig(c *gin.Context) {
	settings, err := h.svc.GetSettings()
	if err != nil {
		OK(c, gin.H{"bg": "dark", "bg_img": "", "c1": "#ff711f", "c2": "#e50914"})
		return
	}
	get := func(k, def string) string {
		if v, ok := settings[k]; ok && v != "" {
			return v
		}
		return def
	}
	OK(c, gin.H{
		"bg":     get("login_bg", "dark"),
		"bg_img": get("login_bg_img", ""),
		"c1":     get("login_c1", "#ff711f"),
		"c2":     get("login_c2", "#e50914"),
	})
}

// ChangePassword 修改当前登录管理员密码
func (h *AdminHandler) ChangePassword(c *gin.Context) {
	var req struct {
		OldPassword string `json:"old_password" binding:"required"`
		NewPassword string `json:"new_password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "请输入原密码和新密码")
		return
	}
	if len([]rune(req.NewPassword)) < 6 {
		Fail(c, "新密码长度至少 6 位")
		return
	}
	if err := h.svc.ChangePassword(c.GetInt("admin_id"), req.OldPassword, req.NewPassword); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "密码修改成功", nil)
}

// Dashboard 统计面板
func (h *AdminHandler) Dashboard(c *gin.Context) {
	data := h.svc.Dashboard()
	OK(c, gin.H{
		"vod_count":     data.VodCount,
		"today_added":   data.TodayAdded,
		"pending_vod":   data.PendingVod,
		"type_count":    data.TypeCount,
		"actor_count":   data.ActorCount,
		"rule_count":    data.RuleCount,
		"total_hits":    data.TotalHits,
		"play_today":    data.PlayToday,
		"running_tasks": h.collectM.RunningCount(),
		"top_vods":      data.TopVods,
		"recent_logs":   data.RecentLogs,
	})
}

// SystemInfo 系统信息(服务器状态 + Go 运行时 + 数据库概要)
func (h *AdminHandler) SystemInfo(c *gin.Context) {
	info := model.GetSystemInfo()
	db := h.svc.DBInfo()
	OK(c, gin.H{
		"cpu_percent":    info.CPUPercent,
		"cpu_model":      info.CPUModel,
		"cpu_cores":      info.CPUCores,
		"load_avg":       info.LoadAvg,
		"mem_used":       info.MemUsed,
		"mem_total":      info.MemTotal,
		"mem_percent":    info.MemPercent,
		"disk_used":      info.DiskUsed,
		"disk_total":     info.DiskTotal,
		"disk_percent":   info.DiskPercent,
		"os_name":        info.OSName,
		"hostname":       info.Hostname,
		"arch":           info.Arch,
		"system_uptime":  info.SystemUptime,
		"process_uptime": info.ProcessUptime,
		"start_time":     info.StartTime,
		"go_version":     info.GoVersion,
		"goroutines":     info.Goroutines,
		"heap_alloc":     info.HeapAlloc,
		"sys_mem":        info.SysMem,
		"num_gc":         info.NumGC,
		"db_version":     db.Version,
		"db_name":        db.Name,
		"db_size":        db.SizeMB,
		"db_tables":      db.TableCount,
	})
}

// ---------- 分类 ----------

func (h *AdminHandler) ListTypes(c *gin.Context) {
	mid, _ := strconv.Atoi(c.Query("mid"))
	list, err := h.svc.ListTypes(mid)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, list)
}

// TypePinyin 生成分类名拼音(前端自动填充英文标识)
func (h *AdminHandler) TypePinyin(c *gin.Context) {
	name := c.Query("name")
	OK(c, gin.H{"pinyin": util.Slugify(name)})
}

func (h *AdminHandler) SaveType(c *gin.Context) {
	var t model.Type
	if err := c.ShouldBindJSON(&t); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}
	if err := h.svc.SaveType(&t); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "保存成功", t)
}

// BatchSaveTypes 批量新增分类(支持二级分类)
func (h *AdminHandler) BatchSaveTypes(c *gin.Context) {
	var items []model.Type
	if err := c.ShouldBindJSON(&items); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}
	if len(items) == 0 {
		Fail(c, "请至少填写一个分类")
		return
	}
	n, err := h.svc.BatchSaveTypes(items)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "成功新增 "+strconv.Itoa(n)+" 个分类", gin.H{"saved": n})
}

func (h *AdminHandler) DeleteType(c *gin.Context) {
	id, ok := parseIntParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.DeleteType(id); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "删除成功", nil)
}

// ---------- 视频 ----------

func (h *AdminHandler) ListVods(c *gin.Context) {
	q := service.AdminVodQuery{
		TypeID:    intQuery(c, "type_id"),
		Keyword:   c.Query("keyword"),
		Status:    intQuery(c, "status"),
		Recommend: intQueryDefault(c, "recommend", -1),
		IsEnd:     intQuery(c, "isend"),
		Sort:      c.Query("sort"),
		Area:      c.Query("area"),
		Year:      c.Query("year"),
		Lang:      c.Query("lang"),
		Player:    c.Query("player"),
		HasPlay:   intQuery(c, "has_play"),
		Pic:       intQuery(c, "pic"),
		Page:      intQuery(c, "page"),
		PageSize:  intQuery(c, "pagesize"),
	}
	pd, list, err := h.svc.ListVods(q)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	PageResult(c, pd, list)
}

// VodFilterOptions 视频筛选选项(地区/年份/语言)
func (h *AdminHandler) VodFilterOptions(c *gin.Context) {
	data, err := h.svc.VodFilterOptions()
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, data)
}

// UploadVodImage 上传视频海报/缩略图/轮播图, 返回本地可访问 URL。
func (h *AdminHandler) UploadVodImage(c *gin.Context) {
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		Fail(c, "请选择图片文件")
		return
	}
	defer file.Close()
	const maxSize = 10 << 20
	if header.Size <= 0 || header.Size > maxSize {
		Fail(c, "图片不能为空且不能超过 10MB")
		return
	}
	buf := make([]byte, 512)
	n, err := file.Read(buf)
	if err != nil && err != io.EOF {
		Fail(c, "读取图片失败")
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		Fail(c, "读取图片失败")
		return
	}
	exts := map[string]string{
		"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp",
	}
	ext, ok := exts[http.DetectContentType(buf[:n])]
	if !ok {
		Fail(c, "仅支持 JPG、PNG、GIF、WebP 图片")
		return
	}
	dir := filepath.Join("uploads", "vod", time.Now().Format("200601"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		Fail(c, "创建图片目录失败")
		return
	}
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		Fail(c, "生成图片文件名失败")
		return
	}
	name := fmt.Sprintf("%d_%s%s", time.Now().Unix(), hex.EncodeToString(nonce[:]), ext)
	dst := filepath.Join(dir, name)
	if err := c.SaveUploadedFile(header, dst); err != nil {
		Fail(c, "保存图片失败")
		return
	}
	OKMsg(c, "图片上传成功", gin.H{"url": "/" + filepath.ToSlash(dst)})
}

func (h *AdminHandler) GetVod(c *gin.Context) {
	id, ok := parseIntParam(c, "id")
	if !ok {
		return
	}
	vod, err := h.svc.GetVod(id)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, vod)
}

func (h *AdminHandler) SaveVod(c *gin.Context) {
	var v model.Vod
	if err := c.ShouldBindJSON(&v); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}
	if v.VodName == "" {
		Fail(c, "视频名称不能为空")
		return
	}
	if err := h.svc.SaveVod(&v); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "保存成功", v)
}

func (h *AdminHandler) DeleteVod(c *gin.Context) {
	id, ok := parseIntParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.DeleteVod(id); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "删除成功", nil)
}

// DeleteVodsByType 按分类批量删除视频
func (h *AdminHandler) DeleteVodsByType(c *gin.Context) {
	typeID, ok1 := intQuerySafe(c, "type_id")
	if !ok1 {
		return
	}
	status, ok2 := intQuerySafe(c, "status")
	if !ok2 {
		return
	}
	n, err := h.svc.DeleteVodsByType(typeID, status)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, fmt.Sprintf("已删除 %d 条视频", n), gin.H{"deleted": n})
}

// ClearVods 清空全部视频数据
func (h *AdminHandler) ClearVods(c *gin.Context) {
	n, err := h.svc.ClearVods()
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, fmt.Sprintf("已清空 %d 条视频数据", n), gin.H{"deleted": n})
}

// BatchUpdateVods 批量更新视频(按筛选条件批量改字段)
func (h *AdminHandler) BatchUpdateVods(c *gin.Context) {
	var req struct {
		FilterTypeID int               `json:"filter_type_id"`
		FilterStatus int               `json:"filter_status"`
		Update       map[string]string `json:"update"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}
	n, err := h.svc.BatchUpdateVods(
		map[string]int{"type_id": req.FilterTypeID, "status": req.FilterStatus},
		req.Update,
	)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, fmt.Sprintf("已批量更新 %d 条视频", n), gin.H{"updated": n})
}

// BatchVods 按选中 ID 批量操作视频(删除/审核/待审/移动分类)
func (h *AdminHandler) BatchVods(c *gin.Context) {
	var req struct {
		IDs    []int  `json:"ids"`
		Action string `json:"action"` // delete/audit/unaudit/move/recommend/finish/unfinished
		TypeID int    `json:"type_id"`
		Value  *int   `json:"value"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}
	n, err := h.svc.BatchVods(req.IDs, req.Action, req.TypeID, req.Value)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, fmt.Sprintf("已处理 %d 条视频", n), gin.H{"affected": n})
}

// ---------- 播放器 ----------

func (h *AdminHandler) ListPlayers(c *gin.Context) {
	list, err := h.svc.ListPlayers()
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, list)
}

func (h *AdminHandler) SavePlayer(c *gin.Context) {
	var p model.Player
	if err := c.ShouldBindJSON(&p); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}
	if err := h.svc.SavePlayer(&p); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "保存成功", p)
}

func (h *AdminHandler) DeletePlayer(c *gin.Context) {
	id, ok := parseIntParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.DeletePlayer(id); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "删除成功", nil)
}

// ---------- 采集规则 ----------

func (h *AdminHandler) ListCollects(c *gin.Context) {
	list, err := h.svc.ListCollects()
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, list)
}

func (h *AdminHandler) SaveCollect(c *gin.Context) {
	var rule model.Collect
	if err := c.ShouldBindJSON(&rule); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}
	if rule.CollectName == "" || rule.CollectURL == "" {
		Fail(c, "规则名称和接口地址不能为空")
		return
	}
	if err := h.svc.SaveCollect(&rule); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "保存成功", rule)
}

func (h *AdminHandler) DeleteCollect(c *gin.Context) {
	id, ok := parseIntParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.DeleteCollect(id); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "删除成功", nil)
}

// ---------- 采集任务 ----------

func (h *AdminHandler) StartCollect(c *gin.Context) {
	id, ok := parseIntParam(c, "id")
	if !ok {
		return
	}
	// mode: all=全部 today=今日 week=本周 (默认 all)
	var hours int
	switch c.Query("mode") {
	case "today":
		hours = 24
	case "week":
		hours = 168
	case "", "all":
		hours = 0
	default:
		Fail(c, "无效的采集模式: "+c.Query("mode"))
		return
	}
	task, err := h.collectM.StartWithAction(id, hours, "manual")
	if err != nil {
		Fail(c, err.Error())
		return
	}
	// 手动采集: 写启动日志(结果日志由任务结束时自动写入, 含分类/影片统计)
	h.collectM.WriteLog(task.CollectID, task.CollectName, "manual", "running",
		fmt.Sprintf("手动采集已启动, 模式: %s", collector.ModeLabel(hours)), nil)
	OKMsg(c, "采集任务已启动", task)
}

func (h *AdminHandler) StopCollect(c *gin.Context) {
	id, ok := parseIntParam(c, "id")
	if !ok {
		return
	}
	if err := h.collectM.Stop(id); err != nil {
		Fail(c, err.Error())
		return
	}
	// 写手动停止日志
	if task, err := h.collectM.Progress(id); err == nil {
		h.collectM.WriteLog(task.CollectID, task.CollectName, "manual", "stopped", "手动停止采集", nil)
	}
	OKMsg(c, "已停止", nil)
}

// RemoteTypes 获取规则的远程分类列表(供绑定分类)
func (h *AdminHandler) RemoteTypes(c *gin.Context) {
	id, ok := parseIntParam(c, "id")
	if !ok {
		return
	}
	types, err := h.collectM.FetchRemoteTypes(id)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, types)
}

// PreviewRemoteTypes 根据前端填写的规则内容(无需已保存)实时获取远程分类列表
// 用于「手动绑定分类」: 用户填写接口地址后即可获取远程分类并绑定本地分类
func (h *AdminHandler) PreviewRemoteTypes(c *gin.Context) {
	var rule model.Collect
	if err := c.ShouldBindJSON(&rule); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}
	types, err := h.collectM.FetchRemoteTypesByRule(&rule)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, types)
}

// ImportRemoteTypes 从资源站接口抓取远程分类并批量导入本地分类
// 请求体: {collect_url, collect_type} — 自动跳过已存在的同名分类
func (h *AdminHandler) ImportRemoteTypes(c *gin.Context) {
	var rule model.Collect
	if err := c.ShouldBindJSON(&rule); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}
	if rule.CollectURL == "" {
		Fail(c, "请先填写资源站接口地址")
		return
	}
	types, err := h.collectM.FetchRemoteTypesByRule(&rule)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	if len(types) == 0 {
		Fail(c, "未从资源站获取到分类")
		return
	}
	names := make([]string, 0, len(types))
	for _, t := range types {
		names = append(names, t.TypeName)
	}
	added, skipped, err := h.svc.ImportRemoteTypes(names)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, fmt.Sprintf("获取到 %d 个远程分类, 新增 %d 个, 跳过已存在 %d 个", len(names), added, skipped),
		gin.H{"total": len(names), "added": added, "skipped": skipped})
}

// ---------- 采集分类绑定(苹果CMS模式) ----------

// BindType 绑定远程分类到本地分类
func (h *AdminHandler) BindType(c *gin.Context) {
	var req struct {
		CollectURL   string `json:"collect_url"`
		RemoteTypeID int    `json:"remote_type_id"`
		RemoteName   string `json:"remote_name"`
		LocalTypeID  int    `json:"local_type_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}
	if req.CollectURL == "" || req.RemoteTypeID <= 0 {
		Fail(c, "缺少采集接口地址或远程分类ID")
		return
	}
	if err := h.collectM.BindType(req.CollectURL, req.RemoteTypeID, req.RemoteName, req.LocalTypeID); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "绑定成功", nil)
}

// ListBinds 查询某采集接口的全部绑定
func (h *AdminHandler) ListBinds(c *gin.Context) {
	url := c.Query("collect_url")
	if url == "" {
		Fail(c, "缺少采集接口地址")
		return
	}
	list, err := h.collectM.ListBinds(url)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, list)
}

// ClearBinds 清除某采集接口的全部绑定
func (h *AdminHandler) ClearBinds(c *gin.Context) {
	url := c.Query("collect_url")
	if url == "" {
		Fail(c, "缺少采集接口地址")
		return
	}
	n, err := h.collectM.ClearBinds(url)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, fmt.Sprintf("已清除 %d 条绑定", n), nil)
}

// ResumeCollect 从中断处继续采集
func (h *AdminHandler) ResumeCollect(c *gin.Context) {
	id, ok := parseIntParam(c, "id")
	if !ok {
		return
	}
	task, err := h.collectM.Resume(id)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	// 续采: 写启动日志(结果日志由任务结束时自动写入)
	h.collectM.WriteLog(task.CollectID, task.CollectName, "resume", "running",
		fmt.Sprintf("从中断处继续采集, 起始页: %d", task.StartPage), nil)
	OKMsg(c, "已从中断处继续", task)
}

// ClearTasks 清空已结束的采集任务记录
func (h *AdminHandler) ClearTasks(c *gin.Context) {
	n, err := h.collectM.ClearFinished()
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, fmt.Sprintf("已清理 %d 条任务记录", n), nil)
}

func (h *AdminHandler) ListTasks(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	tasks, err := h.collectM.ListTasks(limit)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, tasks)
}

func (h *AdminHandler) TaskProgress(c *gin.Context) {
	id, ok := parseIntParam(c, "id")
	if !ok {
		return
	}
	task, err := h.collectM.Progress(id)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, task)
}

// ---------- 设置 ----------

func (h *AdminHandler) GetSettings(c *gin.Context) {
	data, err := h.svc.GetSettings()
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, data)
}

func (h *AdminHandler) SaveSettings(c *gin.Context) {
	var kv map[string]string
	if err := c.ShouldBindJSON(&kv); err != nil {
		Fail(c, "参数错误")
		return
	}
	if err := h.svc.SaveSettings(kv); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "保存成功", nil)
}

// Me 当前登录信息
func (h *AdminHandler) Me(c *gin.Context) {
	OK(c, gin.H{
		"admin_id":   c.GetInt("admin_id"),
		"admin_name": c.GetString("admin_name"),
	})
}

// ---------- 演员管理 ----------

func (h *AdminHandler) ListActors(c *gin.Context) {
	q := service.ActorQuery{
		Keyword:  c.Query("keyword"),
		TypeID:   intQuery(c, "type_id"),
		Status:   intQueryDefault(c, "status", -1),
		Sex:      intQueryDefault(c, "sex", -1),
		Sort:     c.Query("sort"),
		Page:     intQuery(c, "page"),
		PageSize: intQuery(c, "pagesize"),
	}
	pd, list, err := h.svc.ListActors(q)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	PageResult(c, pd, list)
}

func (h *AdminHandler) SaveActor(c *gin.Context) {
	var a model.Actor
	if err := c.ShouldBindJSON(&a); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}
	if err := h.svc.SaveActor(&a); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "保存成功", a)
}

func (h *AdminHandler) DeleteActor(c *gin.Context) {
	id, ok := parseIntParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.DeleteActor(id); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "删除成功", nil)
}

// ---------- 采集日志 ----------

func (h *AdminHandler) ListCollectLogs(c *gin.Context) {
	collectID := intQuery(c, "collect_id")
	status := c.Query("status")
	action := c.Query("action")
	page := intQuery(c, "page")
	pageSize := intQuery(c, "pagesize")
	pd, list, err := h.svc.ListCollectLogs(collectID, status, action, page, pageSize)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	PageResult(c, pd, list)
}

func (h *AdminHandler) ClearCollectLogs(c *gin.Context) {
	var req struct {
		KeepDays int `json:"keep_days"`
	}
	_ = c.ShouldBindJSON(&req)
	n, err := h.svc.ClearCollectLogs(req.KeepDays)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, fmt.Sprintf("已清理 %d 条日志", n), gin.H{"deleted": n})
}

// ---------- 数据库管理 ----------

func (h *AdminHandler) ListTables(c *gin.Context) {
	list, err := h.svc.ListTables()
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OK(c, list)
}

func (h *AdminHandler) OptimizeTable(c *gin.Context) {
	var req struct {
		Table string `json:"table" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误")
		return
	}
	if err := h.svc.OptimizeTable(req.Table); err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, "优化完成", nil)
}

func (h *AdminHandler) OptimizeAllTables(c *gin.Context) {
	n, err := h.svc.OptimizeAllTables()
	if err != nil {
		Fail(c, err.Error())
		return
	}
	OKMsg(c, fmt.Sprintf("已优化 %d 个表", n), gin.H{"count": n})
}
