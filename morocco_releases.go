package main

import (
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	moroccoReleasesKVKey    = "morocco_new_releases"
	moroccoSeedArtistsKVKey = "morocco_seed_artists"
	moroccoReleasesTTL      = 6 * time.Hour
	moroccoMaxSeedPool      = 36
	moroccoMaxReleases      = 20
)

type MoroccoSeedArtist struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Picture string `json:"picture,omitempty"`
	AddedAt int64  `json:"addedAt"`
}

type MoroccoReleaseItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Artist      string `json:"artist"`
	TotalTracks int    `json:"totalTracks"`
	CoverURL    string `json:"coverUrl,omitempty"`
	ReleaseDate string `json:"releaseDate,omitempty"`
	RecordType  string `json:"recordType,omitempty"`
	SpotifyURL  string `json:"spotifyUrl,omitempty"`
}

type MoroccoReleasesResponse struct {
	Releases    []MoroccoReleaseItem `json:"releases"`
	UpdatedAt   int64                `json:"updatedAt"`
	Source      string               `json:"source"`
	SeedCount   int                  `json:"seedCount"`
	ArtistsUsed int                  `json:"artistsUsed"`
}

type DeezerArtistSearchItem struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Picture string `json:"picture,omitempty"`
	NbFan   int64  `json:"nbFan"`
}

type moroccoReleasesCacheState struct {
	mu           sync.RWMutex
	data         MoroccoReleasesResponse
	refreshing   bool
	debounceTimer *time.Timer
}

var moroccoReleasesState = &moroccoReleasesCacheState{}

// scheduleMoroccoReleasesRefresh coalesces rapid add/remove edits into a single
// background refresh after 5 seconds so we never burst Deezer's 50 req/5s quota.
func (e *TasteEngine) scheduleMoroccoReleasesRefresh() {
	moroccoReleasesState.mu.Lock()
	if moroccoReleasesState.debounceTimer != nil {
		moroccoReleasesState.debounceTimer.Stop()
	}
	moroccoReleasesState.debounceTimer = time.AfterFunc(5*time.Second, func() {
		e.RefreshMoroccoReleases()
	})
	moroccoReleasesState.mu.Unlock()
}

func cleanDeezerArtistID(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "dz_")
	if s == "" {
		return ""
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return s
}

func (e *TasteEngine) loadMoroccoSeedArtists() []MoroccoSeedArtist {
	var raw string
	if err := e.db.QueryRow(`SELECT value FROM settings_kv WHERE key = ?`, moroccoSeedArtistsKVKey).Scan(&raw); err != nil {
		return []MoroccoSeedArtist{}
	}
	var list []MoroccoSeedArtist
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return []MoroccoSeedArtist{}
	}
	if list == nil {
		return []MoroccoSeedArtist{}
	}
	return list
}

func (e *TasteEngine) saveMoroccoSeedArtists(list []MoroccoSeedArtist) error {
	if list == nil {
		list = []MoroccoSeedArtist{}
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	_, err = e.db.Exec(
		`INSERT INTO settings_kv (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		moroccoSeedArtistsKVKey, string(b), time.Now().UnixMilli(),
	)
	return err
}

func (e *TasteEngine) loadMoroccoReleasesFromDB() bool {
	var raw string
	var updatedAt int64
	if err := e.db.QueryRow(`SELECT value, updated_at FROM settings_kv WHERE key = ?`, moroccoReleasesKVKey).Scan(&raw, &updatedAt); err != nil {
		return false
	}
	var parsed MoroccoReleasesResponse
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || len(parsed.Releases) == 0 {
		return false
	}
	if parsed.UpdatedAt == 0 {
		parsed.UpdatedAt = updatedAt
	}
	moroccoReleasesState.mu.Lock()
	moroccoReleasesState.data = parsed
	moroccoReleasesState.mu.Unlock()
	return true
}

func bestDeezerAlbumCover(m map[string]any) string {
	for _, k := range []string{"cover_xl", "cover_big", "cover_medium", "cover"} {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (e *TasteEngine) RefreshMoroccoReleases() MoroccoReleasesResponse {
	moroccoReleasesState.mu.Lock()
	if moroccoReleasesState.refreshing {
		cur := moroccoReleasesState.data
		moroccoReleasesState.mu.Unlock()
		return cur
	}
	moroccoReleasesState.refreshing = true
	moroccoReleasesState.mu.Unlock()

	defer func() {
		moroccoReleasesState.mu.Lock()
		moroccoReleasesState.refreshing = false
		moroccoReleasesState.mu.Unlock()
	}()

	type artistSeed struct {
		id   string
		name string
	}
	seenArtists := make(map[string]bool)
	pool := make([]artistSeed, 0, moroccoMaxSeedPool)
	addArtist := func(rawID, name string) {
		id := cleanDeezerArtistID(rawID)
		if id == "" || seenArtists[id] {
			return
		}
		seenArtists[id] = true
		pool = append(pool, artistSeed{id: id, name: strings.TrimSpace(name)})
	}

	// Priority #1: Admin-curated Moroccan seed artists (deduplicated by Deezer ID).
	customSeeds := e.loadMoroccoSeedArtists()
	for _, a := range customSeeds {
		addArtist(a.ID, a.Name)
	}

	// Priority #2: Artists from the cached Morocco Top 15 chart.
	moroccoChartState.mu.RLock()
	chartTracks := append([]TasteTrack(nil), moroccoChartState.data.Tracks...)
	moroccoChartState.mu.RUnlock()
	for _, t := range chartTracks {
		if len(pool) >= moroccoMaxSeedPool {
			break
		}
		if t.ArtistID != "" {
			addArtist(t.ArtistID, primaryArtistName(t.Artist))
		}
	}

	// Priority #3: Supplement from Deezer "Rap Maroc" & "Top Morocco" playlists.
	for _, q := range []string{"Rap Maroc", "Top Morocco"} {
		if len(pool) >= moroccoMaxSeedPool {
			break
		}
		searchURL := "https://api.deezer.com/search/playlist?q=" + url.QueryEscape(q) + "&limit=3"
		plSearch, err := e.getJSON(searchURL)
		if err != nil {
			continue
		}
		arr, _ := plSearch["data"].([]any)
		if len(arr) == 0 {
			continue
		}
		first, _ := arr[0].(map[string]any)
		plIDFloat, ok := first["id"].(float64)
		if !ok || plIDFloat <= 0 {
			continue
		}
		tracksURL := "https://api.deezer.com/playlist/" + strconv.FormatInt(int64(plIDFloat), 10) + "/tracks?limit=50"
		plTracks, err := e.getJSON(tracksURL)
		if err != nil {
			continue
		}
		trackArr, _ := plTracks["data"].([]any)
		for _, rawItem := range trackArr {
			if len(pool) >= moroccoMaxSeedPool {
				break
			}
			item, _ := rawItem.(map[string]any)
			artistMap, _ := item["artist"].(map[string]any)
			if artistMap == nil {
				continue
			}
			idFloat, ok := artistMap["id"].(float64)
			name, _ := artistMap["name"].(string)
			if ok && idFloat > 0 && name != "" {
				addArtist(strconv.FormatInt(int64(idFloat), 10), name)
			}
		}
	}

	if len(pool) > moroccoMaxSeedPool {
		pool = pool[:moroccoMaxSeedPool]
	}

	if len(pool) == 0 {
		moroccoReleasesState.mu.RLock()
		cur := moroccoReleasesState.data
		moroccoReleasesState.mu.RUnlock()
		return cur
	}

	// Fetch latest 10 releases per artist concurrently (max 3 in flight with gentle pacing
	// to stay comfortably below Deezer's 50 requests / 5 seconds quota).
	type artistAlbumsResult struct {
		albums []MoroccoReleaseItem
	}
	results := make([]artistAlbumsResult, len(pool))
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i, a := range pool {
		wg.Add(1)
		go func(idx int, seed artistSeed) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() {
				time.Sleep(120 * time.Millisecond)
				<-sem
			}()

			u := "https://api.deezer.com/artist/" + seed.id + "/albums?limit=10"
			raw, err := e.getJSON(u)
			if err != nil {
				return
			}
			// Deezer returns {"error": {"type": "Exception", "code": 4, "message": "Quota limit exceeded"}}
			// with HTTP 200 when rate-limited.
			if _, hasErr := raw["error"]; hasErr {
				return
			}
			dataArr, _ := raw["data"].([]any)
			items := make([]MoroccoReleaseItem, 0, len(dataArr))
			for _, rawAlbum := range dataArr {
				m, _ := rawAlbum.(map[string]any)
				if m == nil {
					continue
				}
				idFloat, ok := m["id"].(float64)
				title, _ := m["title"].(string)
				if !ok || idFloat <= 0 || strings.TrimSpace(title) == "" {
					continue
				}
				rd, _ := m["release_date"].(string)
				rd = strings.TrimSpace(rd)
				if len(rd) < 10 || rd == "0000-00-00" {
					continue
				}
				recType, _ := m["record_type"].(string)
				recType = strings.ToLower(strings.TrimSpace(recType))
				link, _ := m["link"].(string)
				items = append(items, MoroccoReleaseItem{
					ID:          "dz_" + strconv.FormatInt(int64(idFloat), 10),
					Name:        strings.TrimSpace(title),
					Artist:      seed.name,
					CoverURL:    bestDeezerAlbumCover(m),
					ReleaseDate: rd,
					RecordType:  recType,
					SpotifyURL:  link,
				})
			}
			results[idx] = artistAlbumsResult{albums: items}
		}(i, a)
	}
	wg.Wait()

	// Deduplicate by album ID.
	seenAlbums := make(map[string]bool)
	allAlbums := make([]MoroccoReleaseItem, 0, 128)
	for _, r := range results {
		for _, al := range r.albums {
			if seenAlbums[al.ID] {
				continue
			}
			seenAlbums[al.ID] = true
			allAlbums = append(allAlbums, al)
		}
	}

	sort.Slice(allAlbums, func(i, j int) bool {
		return allAlbums[i].ReleaseDate > allAlbums[j].ReleaseDate
	})

	// Prefer last 120 days; fall back to top 20 newest overall.
	cutoff := time.Now().AddDate(0, 0, -120).Format("2006-01-02")
	recent := make([]MoroccoReleaseItem, 0, moroccoMaxReleases)
	for _, al := range allAlbums {
		if al.ReleaseDate >= cutoff {
			recent = append(recent, al)
			if len(recent) >= moroccoMaxReleases {
				break
			}
		}
	}
	final := recent
	if len(final) < 8 {
		if len(allAlbums) > moroccoMaxReleases {
			final = allAlbums[:moroccoMaxReleases]
		} else {
			final = allAlbums
		}
	}

	// Never overwrite a valid cache with an empty result (e.g. transient Deezer rate-limit).
	if len(final) == 0 {
		moroccoReleasesState.mu.RLock()
		prev := moroccoReleasesState.data
		moroccoReleasesState.mu.RUnlock()
		if len(prev.Releases) > 0 {
			log.Printf("charts: Morocco New Releases refresh returned 0 items (likely rate-limited); keeping previous %d cached items", len(prev.Releases))
			return prev
		}
	}

	now := time.Now().UnixMilli()
	resp := MoroccoReleasesResponse{
		Releases:    final,
		UpdatedAt:   now,
		Source:      "seed+chart+deezer",
		SeedCount:   len(customSeeds),
		ArtistsUsed: len(pool),
	}

	moroccoReleasesState.mu.Lock()
	moroccoReleasesState.data = resp
	moroccoReleasesState.mu.Unlock()

	if b, err := json.Marshal(resp); err == nil {
		_, _ = e.db.Exec(
			`INSERT INTO settings_kv (key, value, updated_at) VALUES (?, ?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			moroccoReleasesKVKey, string(b), now,
		)
	}
	log.Printf("charts: refreshed Morocco New Releases (%d items from %d artists, %d custom seeds)", len(final), len(pool), len(customSeeds))
	return resp
}

func (s *Server) StartMoroccoReleasesWarmer() {
	loaded := s.taste.loadMoroccoReleasesFromDB()
	go func() {
		// Give Morocco chart warmer a moment on cold start so chart tracks are ready.
		time.Sleep(2 * time.Second)
		if !loaded {
			s.taste.RefreshMoroccoReleases()
		} else {
			moroccoReleasesState.mu.RLock()
			age := time.Since(time.UnixMilli(moroccoReleasesState.data.UpdatedAt))
			moroccoReleasesState.mu.RUnlock()
			if age >= moroccoReleasesTTL {
				s.taste.RefreshMoroccoReleases()
			}
		}
		ticker := time.NewTicker(moroccoReleasesTTL)
		defer ticker.Stop()
		for range ticker.C {
			s.taste.RefreshMoroccoReleases()
		}
	}()
}

func (s *Server) handleMoroccoReleases(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"

	moroccoReleasesState.mu.RLock()
	cached := moroccoReleasesState.data
	moroccoReleasesState.mu.RUnlock()

	if len(cached.Releases) == 0 {
		cached = s.taste.RefreshMoroccoReleases()
		writeJSON(w, http.StatusOK, cached)
		return
	}

	age := time.Since(time.UnixMilli(cached.UpdatedAt))
	if force || age >= moroccoReleasesTTL {
		go s.taste.RefreshMoroccoReleases()
	}
	writeJSON(w, http.StatusOK, cached)
}

func (s *Server) handleAdminGetMoroccoArtists(w http.ResponseWriter, r *http.Request) {
	seeds := s.taste.loadMoroccoSeedArtists()
	moroccoReleasesState.mu.RLock()
	cached := moroccoReleasesState.data
	refreshing := moroccoReleasesState.refreshing
	moroccoReleasesState.mu.RUnlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"artists":      seeds,
		"releaseCount": len(cached.Releases),
		"artistsUsed":  cached.ArtistsUsed,
		"updatedAt":    cached.UpdatedAt,
		"refreshing":   refreshing,
	})
}

func (s *Server) handleAdminAddMoroccoArtist(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Picture string `json:"picture"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	cleanID := cleanDeezerArtistID(body.ID)
	name := strings.TrimSpace(body.Name)
	if cleanID == "" || name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid Deezer artist id and name are required"})
		return
	}

	list := s.taste.loadMoroccoSeedArtists()
	for _, existing := range list {
		if cleanDeezerArtistID(existing.ID) == cleanID {
			writeJSON(w, http.StatusOK, map[string]any{
				"artists":   list,
				"duplicate": true,
			})
			return
		}
	}

	list = append(list, MoroccoSeedArtist{
		ID:      "dz_" + cleanID,
		Name:    name,
		Picture: strings.TrimSpace(body.Picture),
		AddedAt: time.Now().UnixMilli(),
	})
	if err := s.taste.saveMoroccoSeedArtists(list); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	s.taste.scheduleMoroccoReleasesRefresh()
	writeJSON(w, http.StatusOK, map[string]any{
		"artists": list,
	})
}

func (s *Server) handleAdminDeleteMoroccoArtist(w http.ResponseWriter, r *http.Request) {
	targetID := cleanDeezerArtistID(r.PathValue("id"))
	if targetID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid artist id"})
		return
	}

	list := s.taste.loadMoroccoSeedArtists()
	filtered := make([]MoroccoSeedArtist, 0, len(list))
	removed := false
	for _, a := range list {
		if cleanDeezerArtistID(a.ID) == targetID {
			removed = true
			continue
		}
		filtered = append(filtered, a)
	}
	if removed {
		if err := s.taste.saveMoroccoSeedArtists(filtered); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		s.taste.scheduleMoroccoReleasesRefresh()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"artists": filtered,
		"removed": removed,
	})
}

func (s *Server) handleAdminRefreshMoroccoReleases(w http.ResponseWriter, r *http.Request) {
	resp := s.taste.RefreshMoroccoReleases()
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAdminSearchDeezerArtists(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusOK, map[string]any{"artists": []DeezerArtistSearchItem{}})
		return
	}
	u := "https://api.deezer.com/search/artist?q=" + url.QueryEscape(q) + "&limit=8"
	raw, err := s.taste.getJSON(u)
	if err != nil {
		// Return 503 (not 502) so the panel does not display "server restarting".
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Deezer API temporarily unreachable — try again in a few seconds"})
		return
	}
	if errObj, hasErr := raw["error"].(map[string]any); hasErr {
		msg, _ := errObj["message"].(string)
		if msg == "" {
			msg = "Deezer API rate limit reached — wait a few seconds and retry"
		}
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": msg})
		return
	}
	arr, _ := raw["data"].([]any)
	out := make([]DeezerArtistSearchItem, 0, len(arr))
	for _, item := range arr {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		idFloat, ok := m["id"].(float64)
		name, _ := m["name"].(string)
		if !ok || idFloat <= 0 || strings.TrimSpace(name) == "" {
			continue
		}
		pic, _ := m["picture_medium"].(string)
		if pic == "" {
			pic, _ = m["picture"].(string)
		}
		fansFloat, _ := m["nb_fan"].(float64)
		out = append(out, DeezerArtistSearchItem{
			ID:      "dz_" + strconv.FormatInt(int64(idFloat), 10),
			Name:    strings.TrimSpace(name),
			Picture: strings.TrimSpace(pic),
			NbFan:   int64(fansFloat),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"artists": out})
}
