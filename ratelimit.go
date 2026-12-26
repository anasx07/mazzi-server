package main

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	loginMaxFailures = 5
	loginWindow      = 1 * time.Minute
)

type loginBucket struct {
	attempts []time.Time
}

type LoginRateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*loginBucket
}

var loginLimiter = &LoginRateLimiter{
	buckets: make(map[string]*loginBucket),
}

func clientIPFromRequest(r *http.Request) string {
	// Behind Caddy reverse proxy, prefer the first IP in X-Forwarded-For or X-Real-IP.
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if first != "" {
			return first
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func (l *LoginRateLimiter) pruneLocked(now time.Time) {
	cutoff := now.Add(-loginWindow)
	for ip, b := range l.buckets {
		kept := b.attempts[:0]
		for _, t := range b.attempts {
			if t.After(cutoff) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(l.buckets, ip)
		} else {
			b.attempts = kept
		}
	}
}

// Check returns (allowed, retryAfterSeconds).
func (l *LoginRateLimiter) Check(ip string) (bool, int) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked(now)

	b, ok := l.buckets[ip]
	if !ok || len(b.attempts) < loginMaxFailures {
		return true, 0
	}
	oldest := b.attempts[0]
	retry := int(time.Until(oldest.Add(loginWindow)).Seconds()) + 1
	if retry < 1 {
		retry = 1
	}
	return false, retry
}

func (l *LoginRateLimiter) RecordFailure(ip string) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[ip]
	if !ok {
		b = &loginBucket{}
		l.buckets[ip] = b
	}
	b.attempts = append(b.attempts, now)
}

func (l *LoginRateLimiter) Reset(ip string) {
	l.mu.Lock()
	delete(l.buckets, ip)
	l.mu.Unlock()
}
