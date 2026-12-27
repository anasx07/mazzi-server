package main

import (
	"io"
	"math"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const metricsHistoryLen = 40

type MetricsSnapshot struct {
	CPUPercent        float64   `json:"cpuPercent"`
	CPUCores          int       `json:"cpuCores"`
	RAMUsedBytes      uint64    `json:"ramUsedBytes"`
	RAMTotalBytes     uint64    `json:"ramTotalBytes"`
	RAMPercent        float64   `json:"ramPercent"`
	DiskUsedBytes     uint64    `json:"diskUsedBytes"`
	DiskTotalBytes    uint64    `json:"diskTotalBytes"`
	DiskPercent       float64   `json:"diskPercent"`
	ProcessRAMBytes   uint64    `json:"processRamBytes"`
	Goroutines        int       `json:"goroutines"`
	ServerUptimeSec   uint64    `json:"serverUptimeSec"`
	OSUptimeSec       uint64    `json:"osUptimeSec"`
	StreamedBytes     uint64    `json:"streamedBytes"`
	StreamSpeedBps    float64   `json:"streamSpeedBps"`
	ActiveStreams     int64     `json:"activeStreams"`
	GOOS              string    `json:"goos"`
	GOARCH            string    `json:"goarch"`
	PublicIP          string    `json:"publicIp,omitempty"`
	CPUHistory        []float64 `json:"cpuHistory"`
	RAMHistory        []float64 `json:"ramHistory"`
	SpeedHistory      []float64 `json:"speedHistory"`
	SampledAt         int64     `json:"sampledAt"`
}

type MetricsCollector struct {
	mu            sync.RWMutex
	dataDir       string
	startedAt     time.Time
	prevCPU       cpuSample
	hasPrevCPU    bool
	prevStreamed  uint64
	prevSampleAt  time.Time
	streamedBytes atomic.Uint64
	activeStreams atomic.Int64
	latest        MetricsSnapshot
	cpuHist       []float64
	ramHist       []float64
	speedHist     []float64
	publicIP      string
}

func detectPublicIP() string {
	client := &http.Client{Timeout: 5 * time.Second}
	for _, endpoint := range []string{"https://api.ipify.org", "https://ifconfig.me/ip"} {
		resp, err := client.Get(endpoint)
		if err != nil {
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 128))
		_ = resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			continue
		}
		candidate := strings.TrimSpace(string(body))
		if net.ParseIP(candidate) != nil {
			return candidate
		}
	}
	return ""
}

func NewMetricsCollector(dataDir string) *MetricsCollector {
	m := &MetricsCollector{
		dataDir:   dataDir,
		startedAt: time.Now(),
		cpuHist:   make([]float64, 0, metricsHistoryLen),
		ramHist:   make([]float64, 0, metricsHistoryLen),
		speedHist: make([]float64, 0, metricsHistoryLen),
	}
	m.prevCPU, m.hasPrevCPU = readCPUSample()
	m.prevSampleAt = time.Now()
	m.sample()
	go func() {
		if ip := detectPublicIP(); ip != "" {
			m.mu.Lock()
			m.publicIP = ip
			m.latest.PublicIP = ip
			m.mu.Unlock()
		}
	}()
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			m.sample()
		}
	}()
	return m
}

func (m *MetricsCollector) AddStreamedBytes(n int64) {
	if n > 0 {
		m.streamedBytes.Add(uint64(n))
	}
}

func (m *MetricsCollector) StreamStart() {
	m.activeStreams.Add(1)
}

func (m *MetricsCollector) StreamEnd() {
	m.activeStreams.Add(-1)
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func appendRing(slice []float64, v float64) []float64 {
	slice = append(slice, v)
	if len(slice) > metricsHistoryLen {
		copy(slice, slice[len(slice)-metricsHistoryLen:])
		slice = slice[:metricsHistoryLen]
	}
	return slice
}

func (m *MetricsCollector) sample() {
	now := time.Now()
	var cpuPct float64
	if cur, ok := readCPUSample(); ok {
		if m.hasPrevCPU && cur.total > m.prevCPU.total {
			totalDiff := float64(cur.total - m.prevCPU.total)
			idleDiff := float64(cur.idle - m.prevCPU.idle)
			cpuPct = round1(((totalDiff - idleDiff) / totalDiff) * 100)
			if cpuPct < 0 {
				cpuPct = 0
			}
			if cpuPct > 100 {
				cpuPct = 100
			}
		}
		m.prevCPU = cur
		m.hasPrevCPU = true
	}

	ramUsed, ramTotal := readMemInfo()
	var ramPct float64
	if ramTotal > 0 {
		ramPct = round1((float64(ramUsed) / float64(ramTotal)) * 100)
	}

	diskUsed, diskTotal := readDiskInfo(m.dataDir)
	var diskPct float64
	if diskTotal > 0 {
		diskPct = round1((float64(diskUsed) / float64(diskTotal)) * 100)
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	curStreamed := m.streamedBytes.Load()
	elapsed := now.Sub(m.prevSampleAt).Seconds()
	var speedBps float64
	if elapsed > 0.2 && curStreamed >= m.prevStreamed {
		speedBps = float64(curStreamed-m.prevStreamed) / elapsed
	}
	m.prevStreamed = curStreamed
	m.prevSampleAt = now

	m.mu.Lock()
	m.cpuHist = appendRing(m.cpuHist, cpuPct)
	m.ramHist = appendRing(m.ramHist, ramPct)
	m.speedHist = appendRing(m.speedHist, math.Round(speedBps/1024*10)/10) // KB/s

	cpuCopy := make([]float64, len(m.cpuHist))
	copy(cpuCopy, m.cpuHist)
	ramCopy := make([]float64, len(m.ramHist))
	copy(ramCopy, m.ramHist)
	speedCopy := make([]float64, len(m.speedHist))
	copy(speedCopy, m.speedHist)

	m.latest = MetricsSnapshot{
		CPUPercent:      cpuPct,
		CPUCores:        runtime.NumCPU(),
		RAMUsedBytes:    ramUsed,
		RAMTotalBytes:   ramTotal,
		RAMPercent:      ramPct,
		DiskUsedBytes:   diskUsed,
		DiskTotalBytes:  diskTotal,
		DiskPercent:     diskPct,
		ProcessRAMBytes: ms.Alloc + ms.StackInuse,
		Goroutines:      runtime.NumGoroutine(),
		ServerUptimeSec: uint64(now.Sub(m.startedAt).Seconds()),
		OSUptimeSec:     readOSUptimeSec(),
		StreamedBytes:   curStreamed,
		StreamSpeedBps:  math.Round(speedBps),
		ActiveStreams:   m.activeStreams.Load(),
		GOOS:            runtime.GOOS,
		GOARCH:          runtime.GOARCH,
		PublicIP:        m.publicIP,
		CPUHistory:      cpuCopy,
		RAMHistory:      ramCopy,
		SpeedHistory:    speedCopy,
		SampledAt:       now.UnixMilli(),
	}
	m.mu.Unlock()
}

func (m *MetricsCollector) Snapshot() MetricsSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.latest
}
