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

func isTrustedProxyIP(host string) bool {
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func clientIPFromRequest(r *http.Request) string {
	remoteHost := r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && host != "" {
		remoteHost = host
	}
	// Only trust forwarding headers when the direct peer is a local/private reverse proxy (e.g. Caddy on loopback).
	if isTrustedProxyIP(remoteHost) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			// Reverse proxies append the connecting client IP at the end of X-Forwarded-For;
			// taking the rightmost valid IP prevents clients from spoofing via a prepended header.
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				candidate := strings.TrimSpace(parts[i])
				if ip := net.ParseIP(candidate); ip != nil {
					return ip.String()
				}
			}
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			if ip := net.ParseIP(xri); ip != nil {
				return ip.String()
			}
		}
	}
	return remoteHost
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
