package collector

import (
	"crypto/md5"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"iycms/internal/model"
)

// uploadRoot 采集图片保存目录(相对程序工作目录), 由静态路由 /uploads 提供访问
const uploadRoot = "uploads"

// imageDownloadLimit 单张图片最大字节数, 防止异常大文件占满磁盘
const imageDownloadLimit = 10 << 20 // 10MB

// imageClient 图片下载客户端(独立于采集请求, 避免与资源站接口的间隔/重试策略耦合)
var imageClient = &http.Client{Timeout: 20 * time.Second}

// imageSem 全局下载并发限制: 多个采集 worker 同时下载时避免对资源站图片服务造成过大压力
var imageSem = make(chan struct{}, 6)

// imageExts 支持的图片扩展名白名单
var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true,
}

// IsLocalImage 判断图片地址是否已是本地路径(空串视为无需处理)
func IsLocalImage(u string) bool {
	u = strings.TrimSpace(u)
	if u == "" {
		return true
	}
	if strings.HasPrefix(u, "/"+uploadRoot+"/") || strings.HasPrefix(u, uploadRoot+"/") {
		return true
	}
	lower := strings.ToLower(u)
	return !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://")
}

// DownloadImage 下载远程图片到本地 uploads/vod/YYYYMM/ 目录, 返回可直接访问的本地路径(/uploads/...)。
// 任何失败(网络/写文件/非 200)都返回原始地址, 保证前台图片仍可正常显示, 不会因下载失败丢图。
func DownloadImage(remoteURL string) string {
	u := strings.TrimSpace(remoteURL)
	if IsLocalImage(u) {
		return u
	}

	ext := strings.ToLower(path.Ext(u))
	if i := strings.IndexAny(ext, "?#"); i >= 0 {
		ext = ext[:i]
	}
	if !imageExts[ext] {
		ext = ".jpg"
	}
	sum := md5.Sum([]byte(u))
	name := hex.EncodeToString(sum[:]) + ext
	dir := filepath.Join(uploadRoot, "vod", time.Now().Format("200601"))
	local := filepath.Join(dir, name)
	localURL := "/" + filepath.ToSlash(local)

	// 相同地址已下载过则直接复用, 避免重复采集反复下载
	if fi, err := os.Stat(local); err == nil && fi.Size() > 0 {
		return localURL
	}

	imageSem <- struct{}{}
	defer func() { <-imageSem }()

	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return u
	}
	// 部分资源站图片开启防盗链, 带上来源页 Referer 提高成功率
	if pu, perr := url.Parse(u); perr == nil && pu.Host != "" {
		req.Header.Set("Referer", pu.Scheme+"://"+pu.Host+"/")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36")

	resp, err := imageClient.Do(req)
	if err != nil {
		return u
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return u
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return u
	}
	f, err := os.Create(local)
	if err != nil {
		return u
	}
	if _, err := io.Copy(f, io.LimitReader(resp.Body, imageDownloadLimit)); err != nil {
		f.Close()
		_ = os.Remove(local)
		return u
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(local)
		return u
	}
	return localURL
}

// downloadVodPics 并发下载一批影片的封面 / 缩略图 / 轮播图。
// 仅当规则开启"采集图片到本地"时调用; 失败项保留远程地址。
func downloadVodPics(list []*model.Vod) {
	if len(list) == 0 {
		return
	}
	// 固定少量 worker, 避免一页几百条时瞬间创建大量 goroutine
	const workers = 8
	ch := make(chan *model.Vod)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for v := range ch {
				if v.VodPic != "" {
					v.VodPic = DownloadImage(v.VodPic)
				}
				if v.VodPicThumb != "" {
					v.VodPicThumb = DownloadImage(v.VodPicThumb)
				}
				if v.VodPicSlide != "" {
					v.VodPicSlide = downloadPicList(v.VodPicSlide)
				}
			}
		}()
	}
	for _, v := range list {
		ch <- v
	}
	close(ch)
	wg.Wait()
}

// downloadPicList 轮播图可能为 $$$ 分隔的多图, 逐张下载后按原分隔符拼回
func downloadPicList(value string) string {
	if !strings.Contains(value, "$$$") {
		return DownloadImage(value)
	}
	parts := strings.Split(value, "$$$")
	for i := range parts {
		parts[i] = DownloadImage(parts[i])
	}
	return strings.Join(parts, "$$$")
}
