package main

import (
	"io"
	"strings"
	"sync"
	"time"
)

const maxLogLines = 300

type LogEntry struct {
	Time    string `json:"time"`
	Message string `json:"message"`
}

// LogBuffer captures log lines in a bounded ring buffer while mirroring to an underlying writer.
type LogBuffer struct {
	mu      sync.RWMutex
	entries []LogEntry
	mirror  io.Writer
	partial string
}

func NewLogBuffer(mirror io.Writer) *LogBuffer {
	return &LogBuffer{
		entries: make([]LogEntry, 0, maxLogLines),
		mirror:  mirror,
	}
}

func (lb *LogBuffer) Write(p []byte) (int, error) {
	if lb.mirror != nil {
		_, _ = lb.mirror.Write(p)
	}
	lb.mu.Lock()
	defer lb.mu.Unlock()
	combined := lb.partial + string(p)
	lines := strings.Split(combined, "\n")
	lb.partial = lines[len(lines)-1]
	now := time.Now().Format("15:04:05")
	for _, line := range lines[:len(lines)-1] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		lb.entries = append(lb.entries, LogEntry{Time: now, Message: trimmed})
		if len(lb.entries) > maxLogLines {
			copy(lb.entries, lb.entries[len(lb.entries)-maxLogLines:])
			lb.entries = lb.entries[:maxLogLines]
		}
	}
	return len(p), nil
}

func (lb *LogBuffer) Lines() []LogEntry {
	lb.mu.RLock()
	defer lb.mu.RUnlock()
	out := make([]LogEntry, len(lb.entries))
	copy(out, lb.entries)
	return out
}

func (lb *LogBuffer) Clear() {
	lb.mu.Lock()
	lb.entries = lb.entries[:0]
	lb.partial = ""
	lb.mu.Unlock()
}
