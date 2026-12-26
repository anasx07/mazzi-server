package main

import (
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	moroccoChartKVKey = "chart_morocco"
	moroccoChartTTL   = 6 * time.Hour
	moroccoRSSURL     = "https://rss.applemarketingtools.com/api/v2/ma/music/most-played/15/songs.json"
)

type MoroccoChartResponse struct {
	Tracks    []TasteTrack `json:"tracks"`
	UpdatedAt int64        `json:"updatedAt"`
	Source    string       `json:"source"`
}

type chartCacheState struct {
	mu         sync.RWMutex
	data       MoroccoChartResponse
	refreshing bool
}

var moroccoChartState = &chartCacheState{}

func (e *TasteEngine) loadMoroccoChartFromDB() bool {
	var raw string
	var updatedAt int64
	if err := e.db.QueryRow(`SELECT value, updated_at FROM settings_kv WHERE key = ?`, moroccoChartKVKey).Scan(&raw, &updatedAt); err != nil {
		return false
	}
	var parsed MoroccoChartResponse
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || len(parsed.Tracks) == 0 {
		return false
	}
	if parsed.UpdatedAt == 0 {
		parsed.UpdatedAt = updatedAt
	}
	moroccoChartState.mu.Lock()
	moroccoChartState.data = parsed
	moroccoChartState.mu.Unlock()
	return true
}

func (e *TasteEngine) resolveDeezerTrack(title, artist string) (TasteTrack, bool) {
	primary := primaryArtistName(artist)
	query := strings.TrimSpace(primary + " " + title)
	if query == "" {
		return TasteTrack{}, false
	}
	u := "https://api.deezer.com/search/track?q=" + url.QueryEscape(query) + "&limit=3"
	raw, err := e.getJSON(u)
	if err != nil {
		return TasteTrack{}, false
	}
	parsed := parseDeezerTrackList(raw)
	if len(parsed) == 0 {
		return TasteTrack{}, false
	}
	target := strings.ToLower(strings.TrimSpace(title))
	for _, t := range parsed {
		tl := strings.ToLower(t.Title)
		if tl == target || strings.Contains(tl, target) || strings.Contains(target, tl) {
			return t, true
		}
	}
	return parsed[0], true
}

func (e *TasteEngine) RefreshMoroccoChart() MoroccoChartResponse {
	moroccoChartState.mu.Lock()
	if moroccoChartState.refreshing {
		cur := moroccoChartState.data
		moroccoChartState.mu.Unlock()
		return cur
	}
	moroccoChartState.refreshing = true
	moroccoChartState.mu.Unlock()

	defer func() {
		moroccoChartState.mu.Lock()
		moroccoChartState.refreshing = false
		moroccoChartState.mu.Unlock()
	}()

	rss, err := e.getJSON(moroccoRSSURL)
	if err != nil {
		log.Printf("charts: failed to fetch Apple Morocco RSS: %v", err)
		moroccoChartState.mu.RLock()
		cur := moroccoChartState.data
		moroccoChartState.mu.RUnlock()
		return cur
	}

	feed, _ := rss["feed"].(map[string]any)
	results, _ := feed["results"].([]any)
	fallbacks := make([]TasteTrack, 0, len(results))
	for _, item := range results {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, _ := m["id"].(string)
		title, _ := m["name"].(string)
		artist, _ := m["artistName"].(string)
		if id == "" || title == "" {
			continue
		}
		cover, _ := m["artworkUrl100"].(string)
		cover = strings.Replace(cover, "100x100bb", "600x600bb", 1)
		link, _ := m["url"].(string)
		fallbacks = append(fallbacks, TasteTrack{
			ID:         "ma_" + id,
			Title:      title,
			Artist:     artist,
			Album:      "Top Morocco",
			CoverURL:   cover,
			SpotifyURL: link,
		})
	}

	if len(fallbacks) == 0 {
		moroccoChartState.mu.RLock()
		cur := moroccoChartState.data
		moroccoChartState.mu.RUnlock()
		return cur
	}

	// Resolve Apple RSS rank -> canonical Deezer track with bounded concurrency (5).
	resolved := make([]TasteTrack, len(fallbacks))
	sem := make(chan struct{}, 5)
	var wg sync.WaitGroup
	for i, fb := range fallbacks {
		wg.Add(1)
		go func(idx int, fallback TasteTrack) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if dz, ok := e.resolveDeezerTrack(fallback.Title, fallback.Artist); ok {
				resolved[idx] = dz
			} else {
				resolved[idx] = fallback
			}
		}(i, fb)
	}
	wg.Wait()

	now := time.Now().UnixMilli()
	resp := MoroccoChartResponse{
		Tracks:    resolved,
		UpdatedAt: now,
		Source:    "apple-rss+deezer",
	}

	moroccoChartState.mu.Lock()
	moroccoChartState.data = resp
	moroccoChartState.mu.Unlock()

	if b, err := json.Marshal(resp); err == nil {
		_, _ = e.db.Exec(
			`INSERT INTO settings_kv (key, value, updated_at) VALUES (?, ?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			moroccoChartKVKey, string(b), now,
		)
	}
	log.Printf("charts: refreshed Morocco Top %d (unified via Deezer)", len(resolved))
	return resp
}

func (s *Server) StartMoroccoChartWarmer() {
	loaded := s.taste.loadMoroccoChartFromDB()
	go func() {
		if !loaded {
			s.taste.RefreshMoroccoChart()
		} else {
			moroccoChartState.mu.RLock()
			age := time.Since(time.UnixMilli(moroccoChartState.data.UpdatedAt))
			moroccoChartState.mu.RUnlock()
			if age >= moroccoChartTTL {
				s.taste.RefreshMoroccoChart()
			}
		}
		ticker := time.NewTicker(moroccoChartTTL)
		defer ticker.Stop()
		for range ticker.C {
			s.taste.RefreshMoroccoChart()
		}
	}()
}

func (s *Server) handleMoroccoChart(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"

	moroccoChartState.mu.RLock()
	cached := moroccoChartState.data
	moroccoChartState.mu.RUnlock()

	if len(cached.Tracks) == 0 {
		// Cold empty state: resolve synchronously once.
		cached = s.taste.RefreshMoroccoChart()
		writeJSON(w, http.StatusOK, cached)
		return
	}

	age := time.Since(time.UnixMilli(cached.UpdatedAt))
	if force || age >= moroccoChartTTL {
		// Return stale immediately (<1ms) and refresh in background.
		go s.taste.RefreshMoroccoChart()
	}
	writeJSON(w, http.StatusOK, cached)
}
