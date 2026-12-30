package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	safeIDRe   = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)
	parensRe   = regexp.MustCompile(`[\(\[\{][^\)\]\}]*[\)\]\}]`)
	nonAlnumRe = regexp.MustCompile(`[^a-z0-9]+`)
)

func sanitizeID(raw string) string {
	s := safeIDRe.ReplaceAllString(strings.TrimSpace(raw), "_")
	s = strings.Trim(s, "_-")
	if s == "" {
		return fmt.Sprintf("track_%d", time.Now().UnixNano())
	}
	if len(s) > 96 {
		s = s[:96]
	}
	return s
}

func sanitizeFilename(raw string) string {
	replacer := strings.NewReplacer(
		"<", " ", ">", " ", ":", " ", "\"", " ",
		"/", " ", "\\", " ", "|", " ", "?", " ", "*", " ",
	)
	out := replacer.Replace(strings.TrimSpace(raw))
	out = strings.Join(strings.Fields(out), " ")
	out = strings.Trim(out, ". ")
	if out == "" {
		return "track"
	}
	if len(out) > 120 {
		out = out[:120]
	}
	return out
}

func normalizeISRC(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "-", "")
	if len(s) < 10 {
		return ""
	}
	return s
}

func normalizePart(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = parensRe.ReplaceAllString(s, " ")
	for _, sep := range []string{" feat. ", " feat ", " ft. ", " ft ", " & ", " x ", " , ", ","} {
		if idx := strings.Index(s, sep); idx > 0 {
			s = s[:idx]
		}
	}
	s = nonAlnumRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

// canonicalTrackKey builds a provider-independent matching key from artist + title.
func canonicalTrackKey(artist, title string) string {
	a := normalizePart(artist)
	t := normalizePart(title)
	if a == "" && t == "" {
		return ""
	}
	return a + "::" + t
}

// Store handles SQLite persistence (with in-memory index mirror) and local audio file storage.
type Store struct {
	mu        sync.RWMutex
	db        *MazziDB
	dataDir   string
	tracksDir string
	library   LibraryState
	index     map[string]StoredTrack
}

func NewStore(dataDir string, db *MazziDB) (*Store, error) {
	tracksDir := filepath.Join(dataDir, "tracks")
	if err := os.MkdirAll(tracksDir, 0o755); err != nil {
		return nil, fmt.Errorf("create tracks dir: %w", err)
	}

	s := &Store{
		db:        db,
		dataDir:   dataDir,
		tracksDir: tracksDir,
		library: LibraryState{
			Playlists:   []PlaylistMetadata{},
			SavedTracks: []TrackMetadata{},
		},
		index: make(map[string]StoredTrack),
	}

	if err := s.migrateLegacyJSON(); err != nil {
		return nil, err
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// migrateLegacyJSON imports existing library.json and tracks_index.json once if SQLite is empty.
func (s *Store) migrateLegacyJSON() error {
	var libCount int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM library_kv WHERE key = 'default'`).Scan(&libCount)
	if libCount == 0 {
		libPath := filepath.Join(s.dataDir, "library.json")
		if raw, err := os.ReadFile(libPath); err == nil {
			var lib LibraryState
			if err := json.Unmarshal(raw, &lib); err == nil {
				if lib.Playlists == nil {
					lib.Playlists = []PlaylistMetadata{}
				}
				if lib.SavedTracks == nil {
					lib.SavedTracks = []TrackMetadata{}
				}
				norm, _ := json.Marshal(lib)
				if _, err := s.db.Exec(
					`INSERT OR IGNORE INTO library_kv (key, value_json, updated_at) VALUES ('default', ?, ?)`,
					string(norm), time.Now().UnixMilli(),
				); err == nil {
					log.Printf("sqlite migration: imported library.json (%d playlists, %d liked tracks)", len(lib.Playlists), len(lib.SavedTracks))
				}
			}
		}
	}

	var trackCount int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM tracks`).Scan(&trackCount)
	if trackCount == 0 {
		idxPath := filepath.Join(s.dataDir, "tracks_index.json")
		if raw, err := os.ReadFile(idxPath); err == nil {
			var idx map[string]StoredTrack
			if err := json.Unmarshal(raw, &idx); err == nil && len(idx) > 0 {
				tx, err := s.db.Begin()
				if err != nil {
					return err
				}
				migrated := 0
				for _, t := range idx {
					t.ID = sanitizeID(t.ID)
					t.ISRC = normalizeISRC(t.ISRC)
					if t.CanonicalKey == "" {
						t.CanonicalKey = canonicalTrackKey(t.Artist, t.Title)
					}
					t.StreamURL = "/api/stream/" + t.ID
					_, err := tx.Exec(`
						INSERT OR REPLACE INTO tracks
						(id, isrc, canonical_key, title, artist, album, duration_ms, cover_url, file_name, ext, size_bytes, uploaded_at, last_played_at, stream_url)
						VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
						t.ID, t.ISRC, t.CanonicalKey, t.Title, t.Artist, t.Album,
						t.DurationMs, t.CoverURL, t.FileName, t.Ext, t.SizeBytes,
						t.UploadedAt, t.LastPlayedAt, t.StreamURL,
					)
					if err != nil {
						_ = tx.Rollback()
						return err
					}
					for _, a := range t.Aliases {
						safeAlias := sanitizeID(a)
						if safeAlias != "" && safeAlias != t.ID {
							_, _ = tx.Exec(`INSERT OR IGNORE INTO track_aliases (alias_id, track_id) VALUES (?, ?)`, safeAlias, t.ID)
						}
					}
					migrated++
				}
				if err := tx.Commit(); err != nil {
					return err
				}
				log.Printf("sqlite migration: imported tracks_index.json (%d tracks)", migrated)
			}
		}
	}
	return nil
}

func (s *Store) load() error {
	var libJSON string
	err := s.db.QueryRow(`SELECT value_json FROM library_kv WHERE key = 'default'`).Scan(&libJSON)
	if err == nil && libJSON != "" {
		var lib LibraryState
		if err := json.Unmarshal([]byte(libJSON), &lib); err == nil {
			if lib.Playlists == nil {
				lib.Playlists = []PlaylistMetadata{}
			}
			if lib.SavedTracks == nil {
				lib.SavedTracks = []TrackMetadata{}
			}
			s.library = lib
		}
	}

	rows, err := s.db.Query(`
		SELECT id, isrc, canonical_key, title, artist, album, duration_ms, cover_url, file_name, ext, audio_quality, bitrate_kbps, size_bytes, uploaded_at, uploaded_by, last_played_at, stream_url
		FROM tracks`)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var t StoredTrack
		if err := rows.Scan(
			&t.ID, &t.ISRC, &t.CanonicalKey, &t.Title, &t.Artist, &t.Album,
			&t.DurationMs, &t.CoverURL, &t.FileName, &t.Ext, &t.AudioQuality, &t.BitrateKbps, &t.SizeBytes,
			&t.UploadedAt, &t.UploadedBy, &t.LastPlayedAt, &t.StreamURL,
		); err != nil {
			return err
		}
		s.index[t.ID] = t
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	aliasRows, err := s.db.Query(`SELECT alias_id, track_id FROM track_aliases`)
	if err == nil {
		for aliasRows.Next() {
			var aliasID, trackID string
			if err := aliasRows.Scan(&aliasID, &trackID); err == nil {
				if t, ok := s.index[trackID]; ok {
					t.Aliases = append(t.Aliases, aliasID)
					s.index[trackID] = t
				}
			}
		}
		aliasRows.Close()
	}

	// Clean up stale index entries whose files were removed manually.
	for id, t := range s.index {
		full := filepath.Join(s.tracksDir, t.FileName)
		info, err := os.Stat(full)
		if err != nil {
			delete(s.index, id)
			_, _ = s.db.Exec(`DELETE FROM tracks WHERE id = ?`, id)
			continue
		}
		if t.SizeBytes != info.Size() {
			t.SizeBytes = info.Size()
			s.index[id] = t
			_, _ = s.db.Exec(`UPDATE tracks SET size_bytes = ? WHERE id = ?`, t.SizeBytes, id)
		}
	}
	return nil
}

func libraryKeyForClient(clientID string) string {
	trimmed := strings.TrimSpace(clientID)
	if trimmed == "" || trimmed == "admin" {
		return "default"
	}
	return "client:" + sanitizeID(trimmed)
}

func (s *Store) GetLibrary() LibraryState {
	return s.GetLibraryForClient("")
}

func (s *Store) GetLibraryForClient(clientID string) LibraryState {
	key := libraryKeyForClient(clientID)
	if key == "default" {
		s.mu.RLock()
		defer s.mu.RUnlock()
		return s.library
	}

	var raw string
	if err := s.db.QueryRow(`SELECT value_json FROM library_kv WHERE key = ?`, key).Scan(&raw); err != nil {
		return LibraryState{Playlists: []PlaylistMetadata{}, SavedTracks: []TrackMetadata{}}
	}
	var lib LibraryState
	if err := json.Unmarshal([]byte(raw), &lib); err != nil {
		return LibraryState{Playlists: []PlaylistMetadata{}, SavedTracks: []TrackMetadata{}}
	}
	if lib.Playlists == nil {
		lib.Playlists = []PlaylistMetadata{}
	}
	if lib.SavedTracks == nil {
		lib.SavedTracks = []TrackMetadata{}
	}
	return lib
}

func (s *Store) SaveLibrary(lib LibraryState) error {
	return s.SaveLibraryForClient("", lib)
}

func (s *Store) SaveLibraryForClient(clientID string, lib LibraryState) error {
	key := libraryKeyForClient(clientID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if lib.Playlists == nil {
		lib.Playlists = []PlaylistMetadata{}
	}
	if lib.SavedTracks == nil {
		lib.SavedTracks = []TrackMetadata{}
	}
	raw, err := json.Marshal(lib)
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(`
		INSERT INTO library_kv (key, value_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at`,
		key, string(raw), time.Now().UnixMilli(),
	); err != nil {
		return err
	}
	if key == "default" {
		s.library = lib
	}
	return nil
}

// UpdateLibraryForClient performs an atomic, mutex-serialized read-modify-write on a
// client's library (or the admin 'default' library when clientID == "").
// In-memory s.library is only replaced after the SQLite write succeeds.
func (s *Store) UpdateLibraryForClient(clientID string, fn func(lib *LibraryState) error) error {
	key := libraryKeyForClient(clientID)
	s.mu.Lock()
	defer s.mu.Unlock()

	var lib LibraryState
	if key == "default" {
		// Deep-copy s.library so fn mutations cannot race or leak on error.
		if snap, err := json.Marshal(s.library); err == nil {
			_ = json.Unmarshal(snap, &lib)
		}
	} else {
		var raw string
		if err := s.db.QueryRow(`SELECT value_json FROM library_kv WHERE key = ?`, key).Scan(&raw); err == nil {
			_ = json.Unmarshal([]byte(raw), &lib)
		}
	}
	if lib.Playlists == nil {
		lib.Playlists = []PlaylistMetadata{}
	}
	if lib.SavedTracks == nil {
		lib.SavedTracks = []TrackMetadata{}
	}

	if err := fn(&lib); err != nil {
		return err
	}
	if lib.Playlists == nil {
		lib.Playlists = []PlaylistMetadata{}
	}
	if lib.SavedTracks == nil {
		lib.SavedTracks = []TrackMetadata{}
	}

	raw, err := json.Marshal(lib)
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(`
		INSERT INTO library_kv (key, value_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at`,
		key, string(raw), time.Now().UnixMilli(),
	); err != nil {
		return err
	}
	if key == "default" {
		s.library = lib
	}
	return nil
}

func (s *Store) ListTracks() []StoredTrack {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]StoredTrack, 0, len(s.index))
	for _, t := range s.index {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UploadedAt > out[j].UploadedAt
	})
	return out
}

func (s *Store) GetTrack(id string) (StoredTrack, string, bool) {
	safeID := sanitizeID(id)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if t, ok := s.index[safeID]; ok {
		return t, filepath.Join(s.tracksDir, t.FileName), true
	}
	for _, t := range s.index {
		for _, a := range t.Aliases {
			if a == safeID {
				return t, filepath.Join(s.tracksDir, t.FileName), true
			}
		}
	}
	return StoredTrack{}, "", false
}

// FindCanonical looks up an existing stored track by ID, alias, ISRC, or normalized artist::title.
func (s *Store) FindCanonical(id, isrc, artist, title string) (StoredTrack, bool) {
	safeID := ""
	if strings.TrimSpace(id) != "" {
		safeID = sanitizeID(id)
	}
	normISRC := normalizeISRC(isrc)
	canonKey := canonicalTrackKey(artist, title)

	s.mu.RLock()
	defer s.mu.RUnlock()

	if safeID != "" {
		if t, ok := s.index[safeID]; ok {
			return t, true
		}
		for _, t := range s.index {
			for _, a := range t.Aliases {
				if a == safeID {
					return t, true
				}
			}
		}
	}
	if normISRC != "" {
		for _, t := range s.index {
			if normalizeISRC(t.ISRC) == normISRC {
				return t, true
			}
		}
	}
	if canonKey != "" {
		for _, t := range s.index {
			k := t.CanonicalKey
			if k == "" {
				k = canonicalTrackKey(t.Artist, t.Title)
			}
			if k == canonKey {
				return t, true
			}
		}
	}
	return StoredTrack{}, false
}

// AddAlias registers an alternate provider ID pointing to an existing track.
func (s *Store) AddAlias(existingID, aliasID, isrc string) (StoredTrack, error) {
	safeExisting := sanitizeID(existingID)
	safeAlias := sanitizeID(aliasID)
	normISRC := normalizeISRC(isrc)

	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.index[safeExisting]
	if !ok {
		return StoredTrack{}, fmt.Errorf("track %s not found", safeExisting)
	}
	if t.ISRC == "" && normISRC != "" {
		t.ISRC = normISRC
		_, _ = s.db.Exec(`UPDATE tracks SET isrc = ? WHERE id = ?`, t.ISRC, safeExisting)
	}
	if t.CanonicalKey == "" {
		t.CanonicalKey = canonicalTrackKey(t.Artist, t.Title)
		_, _ = s.db.Exec(`UPDATE tracks SET canonical_key = ? WHERE id = ?`, t.CanonicalKey, safeExisting)
	}
	if safeAlias != "" && safeAlias != safeExisting {
		exists := false
		for _, a := range t.Aliases {
			if a == safeAlias {
				exists = true
				break
			}
		}
		if !exists {
			if _, err := s.db.Exec(`INSERT OR IGNORE INTO track_aliases (alias_id, track_id) VALUES (?, ?)`, safeAlias, safeExisting); err != nil {
				return t, err
			}
			t.Aliases = append(t.Aliases, safeAlias)
		}
	}
	s.index[safeExisting] = t
	return t, nil
}

func (s *Store) PutTrack(t StoredTrack) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t.ID = sanitizeID(t.ID)
	t.ISRC = normalizeISRC(t.ISRC)
	if t.CanonicalKey == "" {
		t.CanonicalKey = canonicalTrackKey(t.Artist, t.Title)
	}
	t.StreamURL = "/api/stream/" + t.ID
	if t.LastPlayedAt == 0 {
		t.LastPlayedAt = time.Now().UnixMilli()
	}

	if t.UploadedBy == "" {
		t.UploadedBy = "admin"
	}

	_, err := s.db.Exec(`
		INSERT INTO tracks
		(id, isrc, canonical_key, title, artist, album, duration_ms, cover_url, file_name, ext, audio_quality, bitrate_kbps, size_bytes, uploaded_at, uploaded_by, last_played_at, stream_url)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			isrc = excluded.isrc,
			canonical_key = excluded.canonical_key,
			title = excluded.title,
			artist = excluded.artist,
			album = excluded.album,
			duration_ms = excluded.duration_ms,
			cover_url = excluded.cover_url,
			file_name = excluded.file_name,
			ext = excluded.ext,
			audio_quality = excluded.audio_quality,
			bitrate_kbps = excluded.bitrate_kbps,
			size_bytes = excluded.size_bytes,
			uploaded_at = excluded.uploaded_at,
			uploaded_by = excluded.uploaded_by,
			last_played_at = excluded.last_played_at,
			stream_url = excluded.stream_url`,
		t.ID, t.ISRC, t.CanonicalKey, t.Title, t.Artist, t.Album,
		t.DurationMs, t.CoverURL, t.FileName, t.Ext, t.AudioQuality, t.BitrateKbps, t.SizeBytes,
		t.UploadedAt, t.UploadedBy, t.LastPlayedAt, t.StreamURL,
	)
	if err != nil {
		return err
	}
	s.index[t.ID] = t
	return nil
}

// TouchTrack updates lastPlayedAt and increments play_count when a track is streamed (debounced 60s).
func (s *Store) TouchTrack(id string) {
	safeID := sanitizeID(id)
	now := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()

	targetID := safeID
	t, ok := s.index[targetID]
	if !ok {
		for k, candidate := range s.index {
			for _, a := range candidate.Aliases {
				if a == safeID {
					targetID = k
					t = candidate
					ok = true
					break
				}
			}
			if ok {
				break
			}
		}
	}
	if !ok {
		return
	}
	if now-t.LastPlayedAt < 60_000 {
		return
	}
	t.LastPlayedAt = now
	s.index[targetID] = t
	_, _ = s.db.Exec(`UPDATE tracks SET last_played_at = ?, play_count = play_count + 1 WHERE id = ?`, now, targetID)
}

// CleanupTempFiles removes leftover .tmp files from interrupted uploads on startup.
func (s *Store) CleanupTempFiles() (int, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.tracksDir)
	if err != nil {
		return 0, 0
	}
	removed := 0
	var freed int64
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".tmp") {
			continue
		}
		full := filepath.Join(s.tracksDir, e.Name())
		var sz int64
		if info, err := e.Info(); err == nil {
			sz = info.Size()
		}
		if err := os.Remove(full); err == nil {
			removed++
			freed += sz
		}
	}
	return removed, freed
}

func isTrackPinned(id string, t StoredTrack, pinned map[string]struct{}) bool {
	if _, ok := pinned[id]; ok {
		return true
	}
	if _, ok := pinned[sanitizeID(t.ID)]; ok {
		return true
	}
	for _, alias := range t.Aliases {
		if a := sanitizeID(alias); a != "" {
			if _, ok := pinned[a]; ok {
				return true
			}
		}
	}
	return false
}

// CleanupCache evicts unpinned tracks exceeding maxAgeDays (TTL) and/or maxCacheGB (LRU),
// and also removes unindexed orphan files in tracksDir (skipping recent .tmp uploads).
func (s *Store) CleanupCache(maxCacheGB int64, maxAgeDays int) CleanupResult {
	// Gather pinned IDs across admin, all Friends & Family libraries, and collab playlists
	// before taking the exclusive write lock.
	pinned := s.PinnedIDs()

	s.mu.Lock()
	defer s.mu.Unlock()

	var totalBytes int64
	for _, t := range s.index {
		totalBytes += t.SizeBytes
	}

	now := time.Now().UnixMilli()
	maxAgeMs := int64(maxAgeDays) * 24 * 60 * 60 * 1000
	maxBytes := maxCacheGB * 1024 * 1024 * 1024

	type candidate struct {
		id     string
		track  StoredTrack
		lastAt int64
	}
	candidates := make([]candidate, 0, len(s.index))
	for id, t := range s.index {
		if isTrackPinned(id, t, pinned) {
			continue
		}
		lastAt := t.LastPlayedAt
		if lastAt == 0 {
			lastAt = t.UploadedAt
		}
		candidates = append(candidates, candidate{id: id, track: t, lastAt: lastAt})
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].lastAt < candidates[j].lastAt
	})

	res := CleanupResult{PinnedCount: len(pinned)}
	for _, c := range candidates {
		overAge := maxAgeDays > 0 && (now-c.lastAt) > maxAgeMs
		overQuota := maxCacheGB > 0 && totalBytes > maxBytes
		if !overAge && !overQuota {
			break
		}

		full := filepath.Join(s.tracksDir, c.track.FileName)
		if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
			continue
		}
		delete(s.index, c.id)
		_, _ = s.db.Exec(`DELETE FROM tracks WHERE id = ?`, c.id)
		totalBytes -= c.track.SizeBytes
		res.RemovedCount++
		res.FreedBytes += c.track.SizeBytes
	}

	// Remove unindexed orphan files in tracksDir (skip active .tmp files newer than 10 min)
	knownFiles := make(map[string]struct{}, len(s.index))
	for _, t := range s.index {
		if t.FileName != "" {
			knownFiles[t.FileName] = struct{}{}
		}
	}
	if entries, err := os.ReadDir(s.tracksDir); err == nil {
		cutoff := time.Now().Add(-10 * time.Minute)
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if _, ok := knownFiles[name]; ok {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			if strings.HasSuffix(strings.ToLower(name), ".tmp") && info.ModTime().After(cutoff) {
				continue
			}
			if err := os.Remove(filepath.Join(s.tracksDir, name)); err == nil {
				res.RemovedCount++
				res.FreedBytes += info.Size()
			}
		}
	}

	if totalBytes < 0 {
		totalBytes = 0
	}
	res.RemainingBytes = totalBytes
	return res
}

func (s *Store) DeleteTrack(id string) (bool, error) {
	safeID := sanitizeID(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.index[safeID]
	if !ok {
		return false, nil
	}
	full := filepath.Join(s.tracksDir, t.FileName)
	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
		return false, err
	}
	delete(s.index, safeID)
	if _, err := s.db.Exec(`DELETE FROM tracks WHERE id = ?`, safeID); err != nil {
		return true, err
	}
	return true, nil
}

func (s *Store) TracksDir() string {
	return s.tracksDir
}

func (s *Store) PinnedIDs() map[string]struct{} {
	pinned := make(map[string]struct{})
	addID := func(raw string) {
		if id := sanitizeID(raw); id != "" {
			pinned[id] = struct{}{}
		}
	}
	addLib := func(lib LibraryState) {
		for _, t := range lib.SavedTracks {
			addID(t.ID)
		}
		for _, pl := range lib.Playlists {
			for _, t := range pl.Tracks {
				addID(t.ID)
			}
		}
	}

	s.mu.RLock()
	addLib(s.library)
	s.mu.RUnlock()

	// Protect every client's liked songs & playlists from LRU/TTL eviction.
	rows, err := s.db.Query(`SELECT value_json FROM library_kv WHERE key != 'default'`)
	if err == nil {
		for rows.Next() {
			var raw string
			if err := rows.Scan(&raw); err != nil {
				continue
			}
			var lib LibraryState
			if err := json.Unmarshal([]byte(raw), &lib); err == nil {
				addLib(lib)
			}
		}
		rows.Close()
	}

	// Protect all collaborative playlist tracks.
	cRows, err := s.db.Query(`SELECT track_id FROM collab_tracks`)
	if err == nil {
		for cRows.Next() {
			var tid string
			if err := cRows.Scan(&tid); err == nil {
				addID(tid)
			}
		}
		cRows.Close()
	}

	return pinned
}

func (s *Store) Stats() (trackCount int, playlistCount int, storageBytes int64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	trackCount = len(s.index)
	playlistCount = len(s.library.Playlists)
	for _, t := range s.index {
		storageBytes += t.SizeBytes
	}
	return
}

func (s *Store) GetSettings() ServerSettings {
	var raw string
	_ = s.db.QueryRow(`SELECT value FROM settings_kv WHERE key = 'audio_quality'`).Scan(&raw)
	var dlRaw string
	_ = s.db.QueryRow(`SELECT value FROM settings_kv WHERE key = 'server_downloads_enabled'`).Scan(&dlRaw)
	preset := ResolveAudioPreset(raw)
	return ServerSettings{
		AudioQuality:           preset.ID,
		Format:                 preset.Format,
		BitrateKbps:            preset.BitrateKbps,
		ServerDownloadsEnabled: dlRaw == "1" || strings.EqualFold(dlRaw, "true"),
	}
}

func (s *Store) SaveSettings(quality string, serverDownloadsEnabled *bool) (ServerSettings, error) {
	current := s.GetSettings()
	q := quality
	if strings.TrimSpace(q) == "" {
		q = current.AudioQuality
	}
	preset := ResolveAudioPreset(q)
	now := time.Now().UnixMilli()
	_, err := s.db.Exec(`
		INSERT INTO settings_kv (key, value, updated_at)
		VALUES ('audio_quality', ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		preset.ID, now,
	)
	if err != nil {
		return ServerSettings{}, err
	}
	dlEnabled := current.ServerDownloadsEnabled
	if serverDownloadsEnabled != nil {
		dlEnabled = *serverDownloadsEnabled
		val := "0"
		if dlEnabled {
			val = "1"
		}
		_, err = s.db.Exec(`
			INSERT INTO settings_kv (key, value, updated_at)
			VALUES ('server_downloads_enabled', ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			val, now,
		)
		if err != nil {
			return ServerSettings{}, err
		}
	}
	return ServerSettings{
		AudioQuality:           preset.ID,
		Format:                 preset.Format,
		BitrateKbps:            preset.BitrateKbps,
		ServerDownloadsEnabled: dlEnabled,
	}, nil
}
