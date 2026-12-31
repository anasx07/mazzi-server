package main

import (
	"sync"
	"time"
)

const liveSessionTTL = 90 * time.Second
const concurrentIPWindow = 45 * time.Second

// PublicLiveTrack is the sanitized live-listening payload safe to expose to Mutual Friends.
// It intentionally omits IP address, device ID, device name, OS, and client ID.
type PublicLiveTrack struct {
	TrackID   string `json:"trackId"`
	Title     string `json:"title"`
	Artist    string `json:"artist"`
	UpdatedAt int64  `json:"updatedAt"`
}

func (s LiveSession) toPublic() PublicLiveTrack {
	return PublicLiveTrack{
		TrackID:   s.TrackID,
		Title:     s.Title,
		Artist:    s.Artist,
		UpdatedAt: s.UpdatedAt,
	}
}

// LiveSession represents a recent active streaming/listening session in memory (admin-only).
type LiveSession struct {
	ClientID   string `json:"clientId"`
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName"`
	DeviceOS   string `json:"deviceOs"`
	IP         string `json:"ip"`
	TrackID    string `json:"trackId"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	UpdatedAt  int64  `json:"updatedAt"`
}

// LiveTracker tracks real-time listening sessions and detects concurrent multi-IP streaming.
type LiveTracker struct {
	mu       sync.Mutex
	sessions map[string]LiveSession // key: clientID|deviceID
}

func NewLiveTracker() *LiveTracker {
	return &LiveTracker{
		sessions: make(map[string]LiveSession),
	}
}

func (lt *LiveTracker) pruneLocked(now time.Time) {
	cutoff := now.Add(-liveSessionTTL).UnixMilli()
	for k, s := range lt.sessions {
		if s.UpdatedAt < cutoff {
			delete(lt.sessions, k)
		}
	}
}

func (lt *LiveTracker) Record(clientID string, dev DeviceInfo, trackID, title, artist string) {
	if clientID == "" {
		clientID = "admin"
	}
	now := time.Now()
	key := clientID + "|" + dev.ID
	lt.mu.Lock()
	lt.pruneLocked(now)
	lt.sessions[key] = LiveSession{
		ClientID:   clientID,
		DeviceID:   dev.ID,
		DeviceName: dev.Name,
		DeviceOS:   dev.OS,
		IP:         dev.IP,
		TrackID:    trackID,
		Title:      title,
		Artist:     artist,
		UpdatedAt:  now.UnixMilli(),
	}
	lt.mu.Unlock()
}

func (lt *LiveTracker) ListAll() []LiveSession {
	now := time.Now()
	lt.mu.Lock()
	lt.pruneLocked(now)
	out := make([]LiveSession, 0, len(lt.sessions))
	for _, s := range lt.sessions {
		out = append(out, s)
	}
	lt.mu.Unlock()
	return out
}

func (lt *LiveTracker) ForClient(clientID string) (sessions []LiveSession, concurrentIPs int) {
	now := time.Now()
	ipCutoff := now.Add(-concurrentIPWindow).UnixMilli()
	ips := make(map[string]struct{})
	lt.mu.Lock()
	lt.pruneLocked(now)
	for _, s := range lt.sessions {
		if s.ClientID != clientID {
			continue
		}
		sessions = append(sessions, s)
		if s.UpdatedAt >= ipCutoff && s.IP != "" {
			ips[s.IP] = struct{}{}
		}
	}
	lt.mu.Unlock()
	return sessions, len(ips)
}
