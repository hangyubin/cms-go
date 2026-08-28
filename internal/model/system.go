package model

import (
	"fmt"
	"os"
	"runtime"
)

// CPUStats CPU 统计信息
type CPUStats struct {
	Percent float64 `json:"percent"`
	Model   string  `json:"model"`
}

// MemStats 内存统计信息
type MemStats struct {
	Used    uint64 `json:"used"`
	Total   uint64 `json:"total"`
	Percent float64 `json:"percent"`
}

// DiskStats 硬盘统计信息
type DiskStats struct {
	Used    uint64 `json:"used"`
	Total   uint64 `json:"total"`
	Percent float64 `json:"percent"`
}

// GetCPUStats 获取CPU使用率（简化版，返回0）
func GetCPUStats() (*CPUStats, error) {
	return &CPUStats{
		Percent: 0,
		Model:   runtime.GOOS + " " + runtime.GOARCH,
	}, nil
}

// GetMemStats 获取内存使用情况（使用runtime.MemStats）
func GetMemStats() (*MemStats, error) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	
	// 估算系统总内存（Go无法直接获取，这里用近似值）
	total := m.Sys * 2 // 假设已用内存约为系统内存的一半
	if total == 0 {
		total = 1
	}
	
	return &MemStats{
		Used:    m.Alloc,
		Total:   total,
		Percent: float64(m.Alloc) / float64(total) * 100,
	}, nil
}

// GetDiskStats 获取硬盘使用情况
func GetDiskStats() (*DiskStats, error) {
	// 获取当前工作目录所在分区的使用情况
	path, _ := os.Getwd()
	
	var stat os.FileInfo
	var err error
	if stat, err = os.Stat(path); err != nil {
		return nil, err
	}
	
	// 由于Go标准库无法直接获取磁盘使用情况，返回模拟数据
	_ = stat
	return &DiskStats{
		Used:    0,
		Total:   1,
		Percent: 0,
	}, nil
}

// GetOSInfo 获取操作系统信息
func GetOSInfo() string {
	return fmt.Sprintf("%s %s", runtime.GOOS, runtime.GOARCH)
}

// GetUptime 获取程序运行时间
func GetUptime() string {
	// Go标准库无法获取系统运行时间，这里返回程序启动后的时间
	// 实际项目中建议使用 gopsutil 或调用系统命令
	return "N/A (需要gopsutil库)"
}
