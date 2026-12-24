//go:build linux

package main

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

type cpuSample struct {
	idle  uint64
	total uint64
}

func readCPUSample() (cpuSample, bool) {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuSample{}, false
	}
	lines := strings.Split(string(raw), "\n")
	if len(lines) == 0 {
		return cpuSample{}, false
	}
	fields := strings.Fields(lines[0])
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuSample{}, false
	}
	var total, idle uint64
	for i := 1; i < len(fields); i++ {
		v, err := strconv.ParseUint(fields[i], 10, 64)
		if err != nil {
			continue
		}
		total += v
		if i == 4 || i == 5 { // idle + iowait
			idle += v
		}
	}
	return cpuSample{idle: idle, total: total}, total > 0
}

func readMemInfo() (usedBytes, totalBytes uint64) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	var memTotalKB, memAvailKB uint64
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				memTotalKB, _ = strconv.ParseUint(fields[1], 10, 64)
			}
		} else if strings.HasPrefix(line, "MemAvailable:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				memAvailKB, _ = strconv.ParseUint(fields[1], 10, 64)
			}
		}
	}
	if memTotalKB == 0 {
		return 0, 0
	}
	totalBytes = memTotalKB * 1024
	if memAvailKB <= memTotalKB {
		usedBytes = (memTotalKB - memAvailKB) * 1024
	}
	return usedBytes, totalBytes
}

func readDiskInfo(path string) (usedBytes, totalBytes uint64) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, 0
	}
	totalBytes = stat.Blocks * uint64(stat.Bsize)
	freeBytes := stat.Bavail * uint64(stat.Bsize)
	if freeBytes <= totalBytes {
		usedBytes = totalBytes - freeBytes
	}
	return usedBytes, totalBytes
}

func readOSUptimeSec() uint64 {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0
	}
	sec, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || sec < 0 {
		return 0
	}
	return uint64(sec)
}
