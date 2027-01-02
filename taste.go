package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type TasteEventRequest struct {
	TrackID    string `json:"trackId"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	ArtistID   string `json:"artistId"`
	Album      string `json:"album"`
	CoverURL   string `json:"coverUrl"`
	DurationMs int64  `json:"durationMs"`
	Event      string `json:"event"` // play | complete | skip | like | unlike | playlist_add
}

type TasteTrack struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	ArtistID   string `json:"artistId,omitempty"`
	Album      string `json:"album"`
	DurationMs int64  `json:"durationMs"`
	CoverURL   string `json:"coverUrl,omitempty"`
	SpotifyURL string `json:"spotifyUrl,omitempty"`
	LastPlayed int64  `json:"lastPlayedAt,omitempty"`
	PlayCount  int    `json:"playCount,omitempty"`
}

type SeedArtistInfo struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Score float64 `json:"score"`
}

type ForYouResponse struct {
	SeedArtists []SeedArtistInfo `json:"seedArtists"`
	Tracks      []TasteTrack     `json:"tracks"`
	FriendPicks int              `json:"friendPicks,omitempty"`
	Vibe        string           `json:"vibe,omitempty"`
	GeneratedAt int64            `json:"generatedAt"`
}

type cacheItem struct {
	data      any
	expiresAt time.Time
}

type TasteEngine struct {
	db     *MazziDB
	http   *http.Client
	mu     sync.RWMutex
	cache  map[string]cacheItem
	forYou map[string]cacheItem
}

func NewTasteEngine(db *MazziDB) *TasteEngine {
	return &TasteEngine{
		db: db,
		http: &http.Client{
			Timeout: 10 * time.Second,
		},
		cache:  make(map[string]cacheItem),
		forYou: make(map[string]cacheItem),
	}
}

func (e *TasteEngine) getCached(key string) (any, bool) {
	e.mu.RLock()
	item, ok := e.cache[key]
	e.mu.RUnlock()
	if !ok || time.Now().After(item.expiresAt) {
		return nil, false
	}
	return item.data, true
}

func (e *TasteEngine) setCached(key string, data any, ttl time.Duration) {
	e.mu.Lock()
	e.cache[key] = cacheItem{data: data, expiresAt: time.Now().Add(ttl)}
	e.mu.Unlock()
}

func (e *TasteEngine) invalidateForYou(clientID string) {
	prefix := clientID + ":"
	e.mu.Lock()
	delete(e.forYou, clientID)
	for k := range e.forYou {
		if strings.HasPrefix(k, prefix) {
			delete(e.forYou, k)
		}
	}
	delete(e.cache, "collab:"+clientID)
	e.mu.Unlock()
}

// dayPartForHour maps an hour (0..23) to a vibe bucket.
func dayPartForHour(hour int) string {
	h := ((hour % 24) + 24) % 24
	switch {
	case h >= 5 && h < 12:
		return "morning"
	case h >= 12 && h < 18:
		return "afternoon"
	case h >= 18 && h < 23:
		return "evening"
	default:
		return "late_night"
	}
}

// requestDayPart resolves the listener's current day-part using optional ?hour=
// or X-Local-Hour header (0..23), falling back to the server's clock.
func requestDayPart(r *http.Request) string {
	raw := strings.TrimSpace(r.URL.Query().Get("hour"))
	if raw == "" {
		raw = strings.TrimSpace(r.Header.Get("X-Local-Hour"))
	}
	if raw != "" {
		if h, err := strconv.Atoi(raw); err == nil && h >= 0 && h <= 23 {
			return dayPartForHour(h)
		}
	}
	return dayPartForHour(time.Now().Hour())
}

// dayPartBias returns a gentle multiplicative boost when an event occurred in
// the same time-of-day vibe bucket as the listener's current session.
func dayPartBias(eventMs int64, currentPart string) float64 {
	if currentPart == "" || eventMs <= 0 {
		return 1.0
	}
	if dayPartForHour(time.UnixMilli(eventMs).Hour()) == currentPart {
		return 1.35
	}
	return 1.0
}

func (e *TasteEngine) getJSON(rawURL string) (map[string]any, error) {
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "MazziServer/"+serverVersion)
	resp, err := e.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("deezer http %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func cleanDeezerID(raw string) string {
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

var artistSplitRe = regexp.MustCompile(`(?i)\s*(?:,|&|×|;|\bfeat\.?|\bft\.?|\bfeaturing|\bwith|\bx)\s*`)

func primaryArtistName(raw string) string {
	s := strings.TrimSpace(raw)
	for _, sep := range []string{",", "&", "×", " feat.", " ft."} {
		if idx := strings.Index(strings.ToLower(s), sep); idx > 0 {
			s = s[:idx]
		}
	}
	return strings.TrimSpace(s)
}

// splitArtists extracts the primary artist (index 0) and any featured collaborators
// from strings like "Bayadis, Inkonnu & Tchubi" or "Drake feat. Travis Scott".
// Returns unique artists preserving order, capped at 6 to avoid noisy credits.
func splitArtists(raw string) []string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	parts := artistSplitRe.Split(s, -1)
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, p := range parts {
		name := strings.TrimSpace(strings.Trim(p, "()[]"))
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
		if len(out) >= 6 {
			break
		}
	}
	return out
}

func (e *TasteEngine) resolveArtistID(artistID, artistName string) string {
	if id := cleanDeezerID(artistID); id != "" {
		return id
	}
	name := primaryArtistName(artistName)
	if name == "" {
		return ""
	}
	cacheKey := "aid:" + strings.ToLower(name)
	if v, ok := e.getCached(cacheKey); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	u := "https://api.deezer.com/search/artist?q=" + url.QueryEscape(name) + "&limit=1"
	j, err := e.getJSON(u)
	if err != nil {
		return ""
	}
	data, _ := j["data"].([]any)
	if len(data) == 0 {
		return ""
	}
	first, _ := data[0].(map[string]any)
	if idNum, ok := first["id"].(float64); ok && idNum > 0 {
		idStr := strconv.FormatInt(int64(idNum), 10)
		e.setCached(cacheKey, idStr, 24*time.Hour)
		return idStr
	}
	return ""
}

func parseDeezerTrackList(raw map[string]any) []TasteTrack {
	arr, _ := raw["data"].([]any)
	out := make([]TasteTrack, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		idNum, ok := m["id"].(float64)
		if !ok || idNum <= 0 {
			continue
		}
		title, _ := m["title"].(string)
		if strings.TrimSpace(title) == "" {
			continue
		}
		artistName := "Unknown Artist"
		artistID := ""
		if a, ok := m["artist"].(map[string]any); ok {
			if n, ok := a["name"].(string); ok && n != "" {
				artistName = n
			}
			if aid, ok := a["id"].(float64); ok && aid > 0 {
				artistID = "dz_" + strconv.FormatInt(int64(aid), 10)
			}
		}
		albumName := "Single"
		cover := ""
		if al, ok := m["album"].(map[string]any); ok {
			if n, ok := al["title"].(string); ok && n != "" {
				albumName = n
			}
			for _, k := range []string{"cover_xl", "cover_big", "cover_medium"} {
				if c, ok := al[k].(string); ok && c != "" {
					cover = c
					break
				}
			}
		}
		var durMs int64
		if d, ok := m["duration"].(float64); ok && d > 0 {
			durMs = int64(d) * 1000
		}
		link, _ := m["link"].(string)
		out = append(out, TasteTrack{
			ID:         "dz_" + strconv.FormatInt(int64(idNum), 10),
			Title:      title,
			Artist:     artistName,
			ArtistID:   artistID,
			Album:      albumName,
			DurationMs: durMs,
			CoverURL:   cover,
			SpotifyURL: link,
		})
	}
	return out
}

func (e *TasteEngine) fetchDeezerTracks(cacheKey, apiURL string, ttl time.Duration) []TasteTrack {
	if v, ok := e.getCached(cacheKey); ok {
		if list, ok := v.([]TasteTrack); ok {
			return list
		}
	}
	j, err := e.getJSON(apiURL)
	if err != nil {
		return nil
	}
	tracks := parseDeezerTrackList(j)
	if len(tracks) > 0 {
		e.setCached(cacheKey, tracks, ttl)
	}
	return tracks
}

func (e *TasteEngine) fetchRelatedArtistIDs(artistID string) []string {
	cacheKey := "rel:" + artistID
	if v, ok := e.getCached(cacheKey); ok {
		if list, ok := v.([]string); ok {
			return list
		}
	}
	j, err := e.getJSON("https://api.deezer.com/artist/" + artistID + "/related?limit=6")
	if err != nil {
		return nil
	}
	arr, _ := j["data"].([]any)
	ids := make([]string, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if idNum, ok := m["id"].(float64); ok && idNum > 0 {
			ids = append(ids, strconv.FormatInt(int64(idNum), 10))
		}
	}
	if len(ids) > 0 {
		e.setCached(cacheKey, ids, 12*time.Hour)
	}
	return ids
}

func (s *Server) requestClientID(r *http.Request) string {
	res := authFromContext(r)
	if res.ClientID == "" {
		return "admin"
	}
	return res.ClientID
}

func eventWeight(ev string) float64 {
	switch ev {
	case "play":
		return 1.0
	case "complete":
		return 2.5
	case "playlist_add":
		return 4.0
	case "like":
		return 5.0
	case "unlike":
		return -2.0
	case "skip":
		return -1.5
	default:
		return 0
	}
}

func (s *Server) handleTasteEvent(w http.ResponseWriter, r *http.Request) {
	var req TasteEventRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	req.TrackID = strings.TrimSpace(req.TrackID)
	req.Title = strings.TrimSpace(req.Title)
	req.Artist = strings.TrimSpace(req.Artist)
	req.Event = strings.ToLower(strings.TrimSpace(req.Event))
	if req.TrackID == "" || req.Title == "" || req.Artist == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "trackId, title, and artist are required"})
		return
	}
	if eventWeight(req.Event) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid event type"})
		return
	}

	clientID := s.requestClientID(r)
	now := time.Now().UnixMilli()
	if _, err := s.taste.db.Exec(`
		INSERT INTO taste_events (client_id, track_id, title, artist, artist_id, album, cover_url, duration_ms, event_type, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		clientID, req.TrackID, req.Title, req.Artist, strings.TrimSpace(req.ArtistID),
		strings.TrimSpace(req.Album), strings.TrimSpace(req.CoverURL), req.DurationMs, req.Event, now,
	); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	if req.Event == "play" && clientID != "admin" {
		s.auth.AddClientPlay(clientID)
	}
	if req.Event == "like" || req.Event == "complete" || req.Event == "playlist_add" {
		s.taste.invalidateForYou(clientID)
	}
	if req.Event == "play" && s.live != nil {
		authRes := authFromContext(r)
		s.live.Record(clientID, authRes.Device, req.TrackID, req.Title, req.Artist)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTasteRecent(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 50 {
			limit = n
		}
	}
	clientID := s.requestClientID(r)
	rows, err := s.taste.db.Query(`
		SELECT track_id, title, artist, artist_id, album, cover_url, duration_ms, MAX(created_at) AS last_at, COUNT(*) AS plays
		FROM taste_events
		WHERE client_id = ? AND event_type IN ('play', 'complete')
		GROUP BY track_id
		ORDER BY last_at DESC
		LIMIT ?`, clientID, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()

	tracks := make([]TasteTrack, 0)
	for rows.Next() {
		var t TasteTrack
		if err := rows.Scan(&t.ID, &t.Title, &t.Artist, &t.ArtistID, &t.Album, &t.CoverURL, &t.DurationMs, &t.LastPlayed, &t.PlayCount); err != nil {
			continue
		}
		tracks = append(tracks, t)
	}
	writeJSON(w, http.StatusOK, map[string]any{"tracks": tracks})
}

type diversityOptions struct {
	excluded       map[string]bool
	recentCooldown map[string]bool
	skipCounts     map[string]int
	maxPerArtist   int
}

// diversifyTracks deduplicates tracks, enforces a skip filter, demotes recently
// played tracks behind fresh ones, caps tracks per primary artist, and avoids
// placing the same primary artist back-to-back whenever alternatives exist.
func diversifyTracks(candidates []TasteTrack, limit int, opts diversityOptions) []TasteTrack {
	if limit <= 0 || len(candidates) == 0 {
		return []TasteTrack{}
	}
	seen := make(map[string]bool, len(candidates))
	fresh := make([]TasteTrack, 0, len(candidates))
	cooldown := make([]TasteTrack, 0)

	for _, t := range candidates {
		if opts.excluded != nil && opts.excluded[t.ID] {
			continue
		}
		if opts.skipCounts != nil && opts.skipCounts[t.ID] >= 2 {
			continue
		}
		dedupeKey := strings.ToLower(strings.TrimSpace(t.Title)) + "|" + strings.ToLower(primaryArtistName(t.Artist))
		if seen[t.ID] || seen[dedupeKey] {
			continue
		}
		seen[t.ID] = true
		seen[dedupeKey] = true
		if opts.recentCooldown != nil && opts.recentCooldown[t.ID] {
			cooldown = append(cooldown, t)
		} else {
			fresh = append(fresh, t)
		}
	}

	out := make([]TasteTrack, 0, limit)
	artistCounts := make(map[string]int)
	lastArtist := ""

	pickFrom := func(pool []TasteTrack, respectCap bool, avoidConsecutive bool) []TasteTrack {
		remaining := make([]TasteTrack, 0, len(pool))
		for _, t := range pool {
			if len(out) >= limit {
				remaining = append(remaining, t)
				continue
			}
			aKey := strings.ToLower(primaryArtistName(t.Artist))
			if respectCap && opts.maxPerArtist > 0 && aKey != "" && artistCounts[aKey] >= opts.maxPerArtist {
				remaining = append(remaining, t)
				continue
			}
			if avoidConsecutive && aKey != "" && aKey == lastArtist {
				remaining = append(remaining, t)
				continue
			}
			out = append(out, t)
			if aKey != "" {
				artistCounts[aKey]++
				lastArtist = aKey
			}
		}
		return remaining
	}

	// Pass 1: fresh tracks respecting artist cap & no consecutive same artist.
	// Run iteratively so skipped consecutive tracks can be picked right after another artist plays.
	remFresh := fresh
	for len(out) < limit && len(remFresh) > 0 {
		before := len(out)
		remFresh = pickFrom(remFresh, true, true)
		if len(out) == before {
			break
		}
	}
	// Pass 2: cooldown tracks respecting artist cap & no consecutive same artist.
	remCool := cooldown
	for len(out) < limit && len(remCool) > 0 {
		before := len(out)
		remCool = pickFrom(remCool, true, true)
		if len(out) == before {
			break
		}
	}
	// Pass 3 (graceful relaxation): allow consecutive same-artist still within cap.
	if len(out) < limit {
		remFresh = pickFrom(remFresh, true, false)
		remCool = pickFrom(remCool, true, false)
	}
	// Pass 4 (last resort): fill remaining slots without cap so short catalogs aren't empty.
	if len(out) < limit {
		pickFrom(remFresh, false, false)
		pickFrom(remCool, false, false)
	}
	return out
}

type tasteEventRow struct {
	clientID   string
	trackID    string
	title      string
	artist     string
	artistID   string
	album      string
	coverURL   string
	durationMs int64
	eventType  string
	createdAt  int64
}

type collaborativeResult struct {
	picks       []TasteTrack
	trackScores map[string]float64 // normalized [0, 1] friend affinity per track ID
}

// positiveCosineSim computes cosine similarity strictly over positive artist affinities,
// returning both the similarity score [0, 1] and the count of overlapping artists.
func positiveCosineSim(a, b map[string]float64) (float64, int) {
	if len(a) == 0 || len(b) == 0 {
		return 0, 0
	}
	var dot, normA, normB float64
	overlap := 0
	for k, va := range a {
		if va <= 0 {
			continue
		}
		normA += va * va
		if vb, ok := b[k]; ok && vb > 0 {
			dot += va * vb
			overlap++
		}
	}
	if overlap == 0 || normA == 0 {
		return 0, 0
	}
	for _, vb := range b {
		if vb > 0 {
			normB += vb * vb
		}
	}
	if normB == 0 {
		return 0, 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB)), overlap
}

const (
	followedArtistBonus  = 4.0 // Explicit follow carries strong positive affinity.
	featuredArtistFactor = 0.5 // Featuring artists earn half weight vs. primary artist.
)

// computeCollaborativePicks finds mutual friends (cosine artist overlap >= 0.15 with >= 2 shared artists)
// and ranks tracks those friends liked, added to playlists, or completed.
// Returned picks exclude tracks targetClientID has already played/liked or skipped >= 2 times.
// No friend identities are ever exposed in the returned tracks.
func computeCollaborativePicks(events []tasteEventRow, targetClientID string, nowMs int64, isCached func(string) bool, limit int, followsByClient ...map[string][]string) collaborativeResult {
	res := collaborativeResult{
		picks:       []TasteTrack{},
		trackScores: make(map[string]float64),
	}
	if targetClientID == "" {
		return res
	}
	var follows map[string][]string
	if len(followsByClient) > 0 {
		follows = followsByClient[0]
	}
	if len(events) == 0 && len(follows) == 0 {
		return res
	}

	// Copy & sort newest-first so like/unlike resolution is deterministic regardless of input order.
	sorted := make([]tasteEventRow, len(events))
	copy(sorted, events)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].createdAt > sorted[j].createdAt
	})

	artistVecs := make(map[string]map[string]float64)
	trackMeta := make(map[string]TasteTrack)
	targetSeen := make(map[string]bool)
	targetSkips := make(map[string]int)

	type friendEndorse struct {
		likeSet   bool
		liked     bool
		score     float64
		latestMs  int64
	}
	friendTracks := make(map[string]map[string]*friendEndorse)

	for _, ev := range sorted {
		if ev.trackID == "" || ev.artist == "" {
			continue
		}
		if _, ok := artistVecs[ev.clientID]; !ok {
			artistVecs[ev.clientID] = make(map[string]float64)
		}
		ageDays := math.Max(0, float64(nowMs-ev.createdAt)/(1000*60*60*24))
		decay := math.Exp(-ageDays / 21.0)
		baseW := eventWeight(ev.eventType) * decay
		for idx, aName := range splitArtists(ev.artist) {
			aKey := strings.ToLower(aName)
			factor := 1.0
			if idx > 0 {
				factor = featuredArtistFactor
			}
			artistVecs[ev.clientID][aKey] += baseW * factor
		}

		// Track best available metadata for each track ID.
		meta, hasMeta := trackMeta[ev.trackID]
		if !hasMeta || (meta.CoverURL == "" && ev.coverURL != "") || (meta.DurationMs == 0 && ev.durationMs > 0) {
			if ev.title != "" {
				trackMeta[ev.trackID] = TasteTrack{
					ID:         ev.trackID,
					Title:      ev.title,
					Artist:     ev.artist,
					ArtistID:   ev.artistID,
					Album:      ev.album,
					CoverURL:   ev.coverURL,
					DurationMs: ev.durationMs,
				}
			}
		}

		if ev.clientID == targetClientID {
			switch ev.eventType {
			case "play", "complete", "like", "playlist_add":
				targetSeen[ev.trackID] = true
			case "skip":
				targetSkips[ev.trackID]++
			}
			continue
		}

		ftMap, ok := friendTracks[ev.clientID]
		if !ok {
			ftMap = make(map[string]*friendEndorse)
			friendTracks[ev.clientID] = ftMap
		}
		fe, ok := ftMap[ev.trackID]
		if !ok {
			fe = &friendEndorse{}
			ftMap[ev.trackID] = fe
		}
		if ev.createdAt > fe.latestMs {
			fe.latestMs = ev.createdAt
		}
		switch ev.eventType {
		case "like":
			if !fe.likeSet {
				fe.likeSet = true
				fe.liked = true
				fe.score += 3.5 * decay
			}
		case "unlike":
			if !fe.likeSet {
				fe.likeSet = true
				fe.liked = false
			}
		case "playlist_add":
			fe.score += 3.0 * decay
		case "complete":
			fe.score += 2.0 * decay
		}
	}

	// Seed explicit artist follows into each client's affinity vector.
	for cid, names := range follows {
		if _, ok := artistVecs[cid]; !ok {
			artistVecs[cid] = make(map[string]float64, len(names))
		}
		for _, n := range names {
			aKey := strings.ToLower(primaryArtistName(n))
			if aKey != "" {
				artistVecs[cid][aKey] += followedArtistBonus
			}
		}
	}

	targetVec := artistVecs[targetClientID]
	if len(targetVec) == 0 {
		return res
	}

	type neighbor struct {
		clientID string
		sim      float64
	}
	neighbors := make([]neighbor, 0)
	for otherID, otherVec := range artistVecs {
		if otherID == targetClientID {
			continue
		}
		sim, overlap := positiveCosineSim(targetVec, otherVec)
		if overlap >= 2 && sim >= 0.15 {
			neighbors = append(neighbors, neighbor{clientID: otherID, sim: sim})
		}
	}
	if len(neighbors) == 0 {
		return res
	}
	sort.Slice(neighbors, func(i, j int) bool {
		return neighbors[i].sim > neighbors[j].sim
	})
	if len(neighbors) > 5 {
		neighbors = neighbors[:5]
	}

	rawScores := make(map[string]float64)
	maxRaw := 0.0
	for _, nb := range neighbors {
		ftMap := friendTracks[nb.clientID]
		for tid, fe := range ftMap {
			if fe.score <= 0 {
				continue
			}
			// If friend explicitly unliked after liking, skip pure-like contribution.
			if fe.likeSet && !fe.liked && fe.score < 2.0 {
				continue
			}
			s := nb.sim * fe.score
			rawScores[tid] += s
			if rawScores[tid] > maxRaw {
				maxRaw = rawScores[tid]
			}
		}
	}
	if len(rawScores) == 0 || maxRaw <= 0 {
		return res
	}

	type scoredPick struct {
		track TasteTrack
		score float64
	}
	candidates := make([]scoredPick, 0, len(rawScores))
	for tid, raw := range rawScores {
		norm := raw / maxRaw
		if norm > 1.0 {
			norm = 1.0
		}
		res.trackScores[tid] = norm

		if targetSeen[tid] || targetSkips[tid] >= 2 {
			continue
		}
		meta, ok := trackMeta[tid]
		if !ok || meta.Title == "" || meta.Artist == "" {
			continue
		}
		pickScore := norm
		if isCached != nil && isCached(tid) {
			pickScore += 0.35 // Prefer already-cached VPS tracks for 0ms instant playback.
		}
		candidates = append(candidates, scoredPick{track: meta, score: pickScore})
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].score > candidates[j].score
	})

	if limit > 0 {
		seenKey := make(map[string]bool, limit)
		for _, c := range candidates {
			if len(res.picks) >= limit {
				break
			}
			dedupeKey := strings.ToLower(strings.TrimSpace(c.track.Title)) + "|" + strings.ToLower(primaryArtistName(c.track.Artist))
			if seenKey[dedupeKey] {
				continue
			}
			seenKey[dedupeKey] = true
			res.picks = append(res.picks, c.track)
		}
	}
	return res
}

// loadCollaborativeResult loads cached or freshly computed mutual-friend picks for clientID.
func (s *Server) loadCollaborativeResult(clientID string, limit int) collaborativeResult {
	cacheKey := "collab:" + clientID
	if v, ok := s.taste.getCached(cacheKey); ok {
		if r, ok := v.(collaborativeResult); ok {
			return r
		}
	}
	empty := collaborativeResult{picks: []TasteTrack{}, trackScores: map[string]float64{}}
	if s.taste.db == nil {
		return empty
	}

	rows, err := s.taste.db.Query(`
		SELECT client_id, track_id, title, artist, artist_id, album, cover_url, duration_ms, event_type, created_at
		FROM taste_events
		ORDER BY created_at DESC
		LIMIT 1500`)
	if err != nil {
		return empty
	}
	defer rows.Close()

	events := make([]tasteEventRow, 0, 256)
	for rows.Next() {
		var ev tasteEventRow
		if err := rows.Scan(&ev.clientID, &ev.trackID, &ev.title, &ev.artist, &ev.artistID, &ev.album, &ev.coverURL, &ev.durationMs, &ev.eventType, &ev.createdAt); err != nil {
			continue
		}
		events = append(events, ev)
	}

	isCached := func(tid string) bool {
		if s.store == nil {
			return false
		}
		_, _, ok := s.store.GetTrack(tid)
		return ok
	}

	followsByClient := make(map[string][]string)
	if s.store != nil && s.store.db != nil {
		if fRows, err := s.store.db.Query(`SELECT client_id, artist_name FROM client_artist_follows`); err == nil {
			for fRows.Next() {
				var cid, name string
				if err := fRows.Scan(&cid, &name); err == nil && strings.TrimSpace(name) != "" {
					followsByClient[cid] = append(followsByClient[cid], name)
				}
			}
			fRows.Close()
		}
	}

	res := computeCollaborativePicks(events, clientID, time.Now().UnixMilli(), isCached, limit, followsByClient)
	s.taste.setCached(cacheKey, res, 5*time.Minute)
	return res
}

// nudgeCachedTracks applies a subtle position-based ranking bonus to tracks already
// cached on the VPS so they float upward for 0ms instant playback without burying
// fresh uncached discovery tracks. Returns a fresh slice (never mutates input).
func nudgeCachedTracks(tracks []TasteTrack, isCached func(string) bool, bonus float64) []TasteTrack {
	if len(tracks) <= 1 || isCached == nil || bonus <= 0 {
		out := make([]TasteTrack, len(tracks))
		copy(out, tracks)
		return out
	}
	type ranked struct {
		track TasteTrack
		idx   int
		score float64
	}
	n := float64(len(tracks))
	items := make([]ranked, len(tracks))
	for i, t := range tracks {
		score := 1.0 - float64(i)/n
		if isCached(t.ID) {
			score += bonus
		}
		items[i] = ranked{track: t, idx: i, score: score}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].score != items[j].score {
			return items[i].score > items[j].score
		}
		return items[i].idx < items[j].idx
	})
	out := make([]TasteTrack, len(items))
	for i, it := range items {
		out[i] = it.track
	}
	return out
}

func (s *Server) handleTasteForYou(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 40 {
			limit = n
		}
	}
	clientID := s.requestClientID(r)
	currentPart := requestDayPart(r)
	cacheKey := clientID + ":" + currentPart

	s.taste.mu.RLock()
	cached, ok := s.taste.forYou[cacheKey]
	s.taste.mu.RUnlock()
	if ok && time.Now().Before(cached.expiresAt) {
		if resp, ok := cached.data.(ForYouResponse); ok {
			writeJSON(w, http.StatusOK, resp)
			return
		}
	}

	rows, err := s.taste.db.Query(`
		SELECT track_id, artist, artist_id, event_type, created_at
		FROM taste_events
		WHERE client_id = ?
		ORDER BY created_at DESC
		LIMIT 500`, clientID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()

	type artistAgg struct {
		name  string
		id    string
		score float64
	}
	artistScores := make(map[string]*artistAgg)
	skipCounts := make(map[string]int)
	playedLast48h := make(map[string]bool)
	nowMs := float64(time.Now().UnixMilli())

	for rows.Next() {
		var tid, artist, artistID, ev string
		var createdAt int64
		if err := rows.Scan(&tid, &artist, &artistID, &ev, &createdAt); err != nil {
			continue
		}
		if ev == "skip" {
			skipCounts[tid]++
		}
		ageHours := (nowMs - float64(createdAt)) / (1000 * 60 * 60)
		if (ev == "play" || ev == "complete") && ageHours >= 0 && ageHours <= 48 {
			playedLast48h[tid] = true
		}
		ageDays := math.Max(0, ageHours/24.0)
		decay := math.Exp(-ageDays / 21.0)
		baseW := eventWeight(ev) * decay
		if baseW > 0 {
			baseW *= dayPartBias(createdAt, currentPart)
		}
		for idx, aName := range splitArtists(artist) {
			key := strings.ToLower(aName)
			agg, exists := artistScores[key]
			if !exists {
				agg = &artistAgg{name: aName}
				if idx == 0 {
					agg.id = artistID
				}
				artistScores[key] = agg
			}
			if idx == 0 && agg.id == "" && artistID != "" {
				agg.id = artistID
			}
			factor := 1.0
			if idx > 0 {
				factor = featuredArtistFactor
			}
			agg.score += baseW * factor
		}
	}

	// Fold in explicitly followed artists so brand-new users and favorites get an instant boost.
	if s.store != nil && s.store.db != nil {
		if fRows, err := s.store.db.Query(`
			SELECT artist_id, artist_name
			FROM client_artist_follows
			WHERE client_id = ?
			ORDER BY created_at DESC
			LIMIT 50`, clientID); err == nil {
			for fRows.Next() {
				var fID, fName string
				if err := fRows.Scan(&fID, &fName); err != nil {
					continue
				}
				primary := primaryArtistName(fName)
				if primary == "" {
					continue
				}
				key := strings.ToLower(primary)
				agg, exists := artistScores[key]
				if !exists {
					agg = &artistAgg{name: primary, id: fID}
					artistScores[key] = agg
				} else if agg.id == "" && fID != "" {
					agg.id = fID
				}
				agg.score += followedArtistBonus
			}
			fRows.Close()
		}
	}

	sorted := make([]*artistAgg, 0, len(artistScores))
	for _, agg := range artistScores {
		if agg.score > 0.2 {
			sorted = append(sorted, agg)
		}
	}
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].score > sorted[j].score
	})
	if len(sorted) > 4 {
		sorted = sorted[:4]
	}

	seedInfo := make([]SeedArtistInfo, 0, len(sorted))
	discovery := make([]TasteTrack, 0, limit)
	favorites := make([]TasteTrack, 0, limit)

	for _, agg := range sorted {
		dzID := s.taste.resolveArtistID(agg.id, agg.name)
		if dzID == "" {
			continue
		}
		seedInfo = append(seedInfo, SeedArtistInfo{
			ID:    "dz_" + dzID,
			Name:  agg.name,
			Score: math.Round(agg.score*100) / 100,
		})

		// Artist radio gives balanced mix of similar artists + vibe
		radio := s.taste.fetchDeezerTracks(
			"radio:"+dzID,
			"https://api.deezer.com/artist/"+dzID+"/radio?limit=12",
			6*time.Hour,
		)
		discovery = append(discovery, radio...)

		// Top tracks from the artist (favorites bucket)
		top := s.taste.fetchDeezerTracks(
			"top:"+dzID,
			"https://api.deezer.com/artist/"+dzID+"/top?limit=5",
			6*time.Hour,
		)
		favorites = append(favorites, top...)

		// One hop into related artists for fresh discovery
		relIDs := s.taste.fetchRelatedArtistIDs(dzID)
		for i, rid := range relIDs {
			if i >= 2 {
				break
			}
			relTop := s.taste.fetchDeezerTracks(
				"top:"+rid,
				"https://api.deezer.com/artist/"+rid+"/top?limit=4",
				6*time.Hour,
			)
			discovery = append(discovery, relTop...)
		}
	}

	// Mutual-friend collaborative picks (zero Deezer quota, prioritizes 0ms VPS-cached tracks).
	collab := s.loadCollaborativeResult(clientID, 12)
	friendPickIDs := make(map[string]bool, len(collab.picks))
	for _, t := range collab.picks {
		friendPickIDs[t.ID] = true
	}

	// Blend mutual-friend picks into discovery ahead of Deezer tracks, then ~70% discovery / ~30% favorites.
	if len(collab.picks) > 0 {
		merged := make([]TasteTrack, 0, len(collab.picks)+len(discovery))
		merged = append(merged, collab.picks...)
		merged = append(merged, discovery...)
		discovery = merged
	}
	interleaved := make([]TasteTrack, 0, len(discovery)+len(favorites))
	di, fi := 0, 0
	for di < len(discovery) || fi < len(favorites) {
		for k := 0; k < 2 && di < len(discovery); k++ {
			interleaved = append(interleaved, discovery[di])
			di++
		}
		if fi < len(favorites) {
			interleaved = append(interleaved, favorites[fi])
			fi++
		}
	}

	if s.store != nil {
		interleaved = nudgeCachedTracks(interleaved, func(tid string) bool {
			_, _, ok := s.store.GetTrack(tid)
			return ok
		}, 0.25)
	}

	result := diversifyTracks(interleaved, limit, diversityOptions{
		recentCooldown: playedLast48h,
		skipCounts:     skipCounts,
		maxPerArtist:   2,
	})
	friendPicksCount := 0
	for _, t := range result {
		if friendPickIDs[t.ID] {
			friendPicksCount++
		}
	}

	resp := ForYouResponse{
		SeedArtists: seedInfo,
		Tracks:      result,
		FriendPicks: friendPicksCount,
		Vibe:        currentPart,
		GeneratedAt: time.Now().UnixMilli(),
	}
	if len(result) > 0 {
		s.taste.mu.Lock()
		s.taste.forYou[cacheKey] = cacheItem{
			data:      resp,
			expiresAt: time.Now().Add(2 * time.Hour),
		}
		s.taste.mu.Unlock()
	}
	writeJSON(w, http.StatusOK, resp)
}

// weightedShuffleTracks orders a fresh copy of candidates using Efraimidis–Spirakis
// weighted random sampling without replacement (key = u^(1/w)).
// Returning a new slice ensures cached Deezer track slices are never mutated in place.
func weightedShuffleTracks(candidates []TasteTrack, weightFn func(idx int, t TasteTrack) float64, rng *rand.Rand) []TasteTrack {
	if len(candidates) <= 1 {
		out := make([]TasteTrack, len(candidates))
		copy(out, candidates)
		return out
	}
	if rng == nil {
		rng = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
	type scored struct {
		track TasteTrack
		key   float64
	}
	items := make([]scored, len(candidates))
	for i, t := range candidates {
		w := 1.0
		if weightFn != nil {
			w = weightFn(i, t)
		}
		if w < 0.05 || math.IsNaN(w) || math.IsInf(w, 0) {
			w = 0.05
		}
		u := rng.Float64()
		if u < 1e-9 {
			u = 1e-9
		}
		items[i] = scored{
			track: t,
			key:   math.Pow(u, 1.0/w),
		}
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].key > items[j].key
	})
	out := make([]TasteTrack, len(items))
	for i, it := range items {
		out[i] = it.track
	}
	return out
}

func (s *Server) handleRadio(w http.ResponseWriter, r *http.Request) {
	artistID := r.URL.Query().Get("artistId")
	artistName := r.URL.Query().Get("artistName")
	limit := 15
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 30 {
			limit = n
		}
	}
	excluded := make(map[string]bool)
	if raw := r.URL.Query().Get("exclude"); raw != "" {
		for _, id := range strings.Split(raw, ",") {
			if t := strings.TrimSpace(id); t != "" {
				excluded[t] = true
			}
		}
	}

	dzID := s.taste.resolveArtistID(artistID, artistName)
	if dzID == "" {
		writeJSON(w, http.StatusOK, map[string]any{"tracks": []TasteTrack{}})
		return
	}

	// Load recent plays (2h cooldown), skips, likes, playlist adds, completions,
	// and time-of-day vibe matches in a single query so Radio/Autoplay stays fresh.
	clientID := s.requestClientID(r)
	currentPart := requestDayPart(r)
	skipCounts := make(map[string]int)
	playedLast2h := make(map[string]bool)
	likeState := make(map[string]bool) // newest like/unlike wins
	playlistAdded := make(map[string]bool)
	completed := make(map[string]bool)
	sameVibeTracks := make(map[string]bool)
	sameVibeArtists := make(map[string]bool)
	if s.taste.db != nil {
		nowMs := time.Now().UnixMilli()
		cutoff2h := nowMs - int64(2*time.Hour/time.Millisecond)
		if rows, err := s.taste.db.Query(`
			SELECT track_id, artist, event_type, created_at
			FROM taste_events
			WHERE client_id = ? AND (event_type IN ('skip', 'like', 'unlike', 'playlist_add', 'complete') OR created_at >= ?)
			ORDER BY created_at DESC
			LIMIT 300`, clientID, cutoff2h); err == nil {
			for rows.Next() {
				var tid, artist, ev string
				var createdAt int64
				if err := rows.Scan(&tid, &artist, &ev, &createdAt); err != nil {
					continue
				}
				isSameVibe := dayPartForHour(time.UnixMilli(createdAt).Hour()) == currentPart
				switch ev {
				case "skip":
					skipCounts[tid]++
				case "like":
					if _, set := likeState[tid]; !set {
						likeState[tid] = true
					}
					if isSameVibe {
						sameVibeTracks[tid] = true
						if a := strings.ToLower(primaryArtistName(artist)); a != "" {
							sameVibeArtists[a] = true
						}
					}
				case "unlike":
					if _, set := likeState[tid]; !set {
						likeState[tid] = false
					}
				case "playlist_add":
					playlistAdded[tid] = true
					if isSameVibe {
						sameVibeTracks[tid] = true
					}
				case "complete":
					completed[tid] = true
					if isSameVibe {
						sameVibeTracks[tid] = true
						if a := strings.ToLower(primaryArtistName(artist)); a != "" {
							sameVibeArtists[a] = true
						}
					}
					if createdAt >= cutoff2h {
						playedLast2h[tid] = true
					}
				case "play":
					if isSameVibe {
						sameVibeTracks[tid] = true
						if a := strings.ToLower(primaryArtistName(artist)); a != "" {
							sameVibeArtists[a] = true
						}
					}
					if createdAt >= cutoff2h {
						playedLast2h[tid] = true
					}
				}
			}
			rows.Close()
		}
	}

	candidates := s.taste.fetchDeezerTracks(
		"radio:"+dzID,
		"https://api.deezer.com/artist/"+dzID+"/radio?limit=25",
		6*time.Hour,
	)
	if len(candidates) < limit {
		for i, rid := range s.taste.fetchRelatedArtistIDs(dzID) {
			if i >= 3 {
				break
			}
			candidates = append(candidates, s.taste.fetchDeezerTracks(
				"top:"+rid,
				"https://api.deezer.com/artist/"+rid+"/top?limit=5",
				6*time.Hour,
			)...)
		}
	}

	collab := s.loadCollaborativeResult(clientID, 12)
	total := float64(len(candidates))
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	shuffled := weightedShuffleTracks(candidates, func(idx int, t TasteTrack) float64 {
		w := 1.0
		if total > 0 {
			w += 0.25 * (1.0 - float64(idx)/total)
		}
		if likeState[t.ID] || playlistAdded[t.ID] {
			w += 0.9
		}
		if completed[t.ID] {
			w += 0.4
		}
		if fs := collab.trackScores[t.ID]; fs > 0 {
			w += 0.5 * fs // Subtle nudge from mutual friends on this station's vibe.
		}
		if sameVibeTracks[t.ID] || sameVibeArtists[strings.ToLower(primaryArtistName(t.Artist))] {
			w += 0.35 // Gentle time-of-day vibe nudge (morning / afternoon / evening / late_night).
		}
		if s.store != nil {
			if _, _, ok := s.store.GetTrack(t.ID); ok {
				w += 0.35
			}
		}
		return w
	}, rng)

	out := diversifyTracks(shuffled, limit, diversityOptions{
		excluded:       excluded,
		recentCooldown: playedLast2h,
		skipCounts:     skipCounts,
		maxPerArtist:   2,
	})
	writeJSON(w, http.StatusOK, map[string]any{"tracks": out})
}
