package model

import (
	"bufio"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// processStart 进程启动时间(用于展示运行时长)
var processStart = time.Now()

// SystemInfo 服务器与进程运行状态(后台首页展示)
type SystemInfo struct {
	CPUPercent    float64 `json:"cpu_percent"`
	CPUModel      string  `json:"cpu_model"`
	CPUCores      int     `json:"cpu_cores"`
	LoadAvg       string  `json:"load_avg"`
	MemUsed       uint64  `json:"mem_used"`
	MemTotal      uint64  `json:"mem_total"`
	MemPercent    float64 `json:"mem_percent"`
	DiskUsed      uint64  `json:"disk_used"`
	DiskTotal     uint64  `json:"disk_total"`
	DiskPercent   float64 `json:"disk_percent"`
	OSName        string  `json:"os_name"`
	Hostname      string  `json:"hostname"`
	Arch          string  `json:"arch"`
	SystemUptime  string  `json:"system_uptime"`
	ProcessUptime string  `json:"process_uptime"`
	StartTime     string  `json:"start_time"`
	GoVersion     string  `json:"go_version"`
	Goroutines    int     `json:"goroutines"`
	HeapAlloc     uint64  `json:"heap_alloc"`
	SysMem        uint64  `json:"sys_mem"`
	NumGC         uint32  `json:"num_gc"`
}

// GetSystemInfo 采集一次完整的服务器运行状态
func GetSystemInfo() *SystemInfo {
	info := &SystemInfo{
		CPUCores:      runtime.NumCPU(),
		CPUModel:      cpuModel(),
		CPUPercent:    cpuPercent(),
		OSName:        osName(),
		Hostname:      hostname(),
		Arch:          runtime.GOOS + "/" + runtime.GOARCH,
		SystemUptime:  systemUptime(),
		ProcessUptime: formatDuration(time.Since(processStart)),
		StartTime:     processStart.Format("2006-01-02 15:04:05"),
		LoadAvg:       loadAvg(),
		GoVersion:     runtime.Version(),
		Goroutines:    runtime.NumGoroutine(),
	}
	info.MemUsed, info.MemTotal, info.MemPercent = memStats()
	info.DiskUsed, info.DiskTotal, info.DiskPercent = diskStats()

	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	info.HeapAlloc = m.Alloc
	info.SysMem = m.Sys
	info.NumGC = m.NumGC
	return info
}

// cpuTimes 读取 /proc/stat 的整机 CPU 累计时间(总时间/空闲时间, 单位 jiffies)
func cpuTimes() (total, idle uint64, ok bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return 0, 0, false
	}
	fields := strings.Fields(sc.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, false
	}
	// user nice system idle iowait irq softirq steal ...
	for i := 1; i <= 8 && i < len(fields); i++ {
		v, _ := strconv.ParseUint(fields[i], 10, 64)
		total += v
		if i == 4 || i == 5 { // idle + iowait
			idle += v
		}
	}
	return total, idle, total > 0
}

// cpuPercent 通过两次采样 /proc/stat 计算整机 CPU 使用率(采样间隔 120ms)
func cpuPercent() float64 {
	t1, i1, ok := cpuTimes()
	if !ok {
		return 0
	}
	time.Sleep(120 * time.Millisecond)
	t2, i2, ok := cpuTimes()
	if !ok {
		return 0
	}
	dt, di := t2-t1, i2-i1
	if dt == 0 || di > dt {
		return 0
	}
	return float64(dt-di) / float64(dt) * 100
}

// cpuModel 读取 /proc/cpuinfo 中的处理器型号
func cpuModel() string {
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return runtime.GOOS + " " + runtime.GOARCH
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "model name") || strings.HasPrefix(line, "Model") || strings.HasPrefix(line, "Hardware") {
			if i := strings.Index(line, ":"); i >= 0 {
				if v := strings.TrimSpace(line[i+1:]); v != "" {
					return v
				}
			}
		}
	}
	return runtime.GOOS + " " + runtime.GOARCH
}

// memStats 读取 /proc/meminfo 计算内存使用情况(字节)
func memStats() (used, total uint64, percent float64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 1, 0
	}
	defer f.Close()
	vals := map[string]uint64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		i := strings.Index(line, ":")
		if i < 0 {
			continue
		}
		key := line[:i]
		fields := strings.Fields(line[i+1:])
		if len(fields) == 0 {
			continue
		}
		v, _ := strconv.ParseUint(fields[0], 10, 64)
		vals[key] = v * 1024 // kB -> 字节
	}
	total = vals["MemTotal"]
	avail, ok := vals["MemAvailable"]
	if !ok {
		avail = vals["MemFree"] + vals["Buffers"] + vals["Cached"]
	}
	if total == 0 {
		return 0, 1, 0
	}
	if avail > total {
		avail = total
	}
	used = total - avail
	return used, total, float64(used) / float64(total) * 100
}

// diskStats 获取工作目录所在分区容量(字节)
func diskStats() (used, total uint64, percent float64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(".", &st); err != nil {
		return 0, 1, 0
	}
	total = uint64(st.Blocks) * uint64(st.Bsize)
	free := uint64(st.Bavail) * uint64(st.Bsize)
	if total == 0 {
		return 0, 1, 0
	}
	if free > total {
		free = total
	}
	used = total - free
	return used, total, float64(used) / float64(total) * 100
}

// osName 读取 /etc/os-release 获得发行版名称
func osName() string {
	data, err := os.ReadFile("/etc/os-release")
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				v := strings.TrimPrefix(line, "PRETTY_NAME=")
				return strings.Trim(v, "\"'")
			}
		}
	}
	return runtime.GOOS + " " + runtime.GOARCH
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "unknown"
	}
	return h
}

// systemUptime 读取 /proc/uptime 获得系统运行时长
func systemUptime() string {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return "N/A"
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return "N/A"
	}
	sec, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return "N/A"
	}
	return formatDuration(time.Duration(sec) * time.Second)
}

// loadAvg 读取 /proc/loadavg 的 1/5/15 分钟平均负载
func loadAvg() string {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return "N/A"
	}
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return "N/A"
	}
	return fmt.Sprintf("%s / %s / %s", fields[0], fields[1], fields[2])
}

// formatDuration 将时长格式化为 "X天 X小时 X分"
func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%d天 %d小时 %d分", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%d小时 %d分", hours, mins)
	}
	return fmt.Sprintf("%d分", mins)
}
