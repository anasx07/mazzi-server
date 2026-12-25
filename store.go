package main

import (
	"encoding/json"
	"fmt"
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

// Store handles JSON persistence and local audio file storage.
type Store struct {
	mu          sync.RWMutex
	dataDir     string
	tracksDir   string
	libraryFile string
	indexFile   string
	library     LibraryState
	index       map[string]StoredTrack
}

func NewStore(dataDir string) (*Store, error) {
	tracksDir := filepath.Join(dataDir, "tracks")
	if err := os.MkdirAll(tracksDir, 0o755); err != nil {
		return nil, fmt.Errorf("create tracks dir: %w", err)
	}

	s := &Store{
		dataDir:     dataDir,
		tracksDir:   tracksDir,
		libraryFile: filepath.Join(dataDir, "library.json"),
		indexFile:   filepath.Join(dataDir, "tracks_index.json"),
		library: LibraryState{
			Playlists:   []PlaylistMetadata{},
			SavedTracks: []TrackMetadata{},
		},
		index: make(map[string]StoredTrack),
	}

	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	if raw, err := os.ReadFile(s.libraryFile); err == nil {
		var lib LibraryState
		if err := json.Unmarshal(raw, &lib); err == nil {
			if lib.Playlists == nil {
				lib.Playlists = []PlaylistMetadata{}
			}
			if lib.SavedTracks == nil {
				lib.SavedTracks = []TrackMetadata{}
			}
			s.library = lib
		}
	}

	if raw, err := os.ReadFile(s.indexFile); err == nil {
		var idx map[string]StoredTrack
		if err := json.Unmarshal(raw, &idx); err == nil && idx != nil {
			s.index = idx
		}
	}

	// Clean up stale index entries whose files were removed manually.
	changed := false
	for id, t := range s.index {
		full := filepath.Join(s.tracksDir, t.FileName)
		info, err := os.Stat(full)
		if err != nil {
			delete(s.index, id)
			changed = true
			continue
		}
		if t.SizeBytes != info.Size() {
			t.SizeBytes = info.Size()
			s.index[id] = t
			changed = true
		}
	}
	if changed {
		_ = s.saveIndexLocked()
	}
	return nil
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) saveLibraryLocked() error {
	raw, err := json.MarshalIndent(s.library, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.libraryFile, raw)
}

func (s *Store) saveIndexLocked() error {
	raw, err := json.MarshalIndent(s.index, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.indexFile, raw)
}

func (s *Store) GetLibrary() LibraryState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.library
}

func (s *Store) SaveLibrary(lib LibraryState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if lib.Playlists == nil {
		lib.Playlists = []PlaylistMetadata{}
	}
	if lib.SavedTracks == nil {
		lib.SavedTracks = []TrackMetadata{}
	}
	s.library = lib
	return s.saveLibraryLocked()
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
	// Resolve alternate provider IDs registered as aliases.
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

// AddAlias registers an alternate provider ID (e.g. itunes/spotify ID) pointing to an existing track.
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
	changed := false
	if t.ISRC == "" && normISRC != "" {
		t.ISRC = normISRC
		changed = true
	}
	if t.CanonicalKey == "" {
		t.CanonicalKey = canonicalTrackKey(t.Artist, t.Title)
		changed = true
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
			t.Aliases = append(t.Aliases, safeAlias)
			changed = true
		}
	}
	if changed {
		s.index[safeExisting] = t
		if err := s.saveIndexLocked(); err != nil {
			return t, err
		}
	}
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
	s.index[t.ID] = t
	return s.saveIndexLocked()
}

// TouchTrack updates lastPlayedAt when a track is streamed (debounced to 60s
// so HTTP Range seek requests don't cause excessive disk writes).
func (s *Store) TouchTrack(id string) {
	safeID := sanitizeID(id)
	now := time.Now().UnixMilli()
	s.mu.Lock()
	t, ok := s.index[safeID]
	if !ok {
		s.mu.Unlock()
		return
	}
	if now-t.LastPlayedAt < 60_000 {
		s.mu.Unlock()
		return
	}
	t.LastPlayedAt = now
	s.index[safeID] = t
	_ = s.saveIndexLocked()
	s.mu.Unlock()
}

// CleanupCache evicts unpinned tracks that exceed maxAgeDays (TTL) and/or
// maxCacheGB (LRU by lastPlayedAt). Tracks present in library.savedTracks
// or any playlist are always protected.
func (s *Store) CleanupCache(maxCacheGB int64, maxAgeDays int) CleanupResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	pinned := make(map[string]struct{})
	for _, t := range s.library.SavedTracks {
		pinned[sanitizeID(t.ID)] = struct{}{}
	}
	for _, pl := range s.library.Playlists {
		for _, t := range pl.Tracks {
			pinned[sanitizeID(t.ID)] = struct{}{}
		}
	}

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
		if _, isPinned := pinned[id]; isPinned {
			continue
		}
		lastAt := t.LastPlayedAt
		if lastAt == 0 {
			lastAt = t.UploadedAt
		}
		candidates = append(candidates, candidate{id: id, track: t, lastAt: lastAt})
	}

	// Oldest played first (LRU).
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].lastAt < candidates[j].lastAt
	})

	res := CleanupResult{PinnedCount: len(pinned)}
	dirty := false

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
		totalBytes -= c.track.SizeBytes
		res.RemovedCount++
		res.FreedBytes += c.track.SizeBytes
		dirty = true
	}

	if dirty {
		_ = s.saveIndexLocked()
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
	if err := s.saveIndexLocked(); err != nil {
		return true, err
	}
	return true, nil
}

func (s *Store) TracksDir() string {
	return s.tracksDir
}

func (s *Store) PinnedIDs() map[string]struct{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	pinned := make(map[string]struct{})
	for _, t := range s.library.SavedTracks {
		pinned[sanitizeID(t.ID)] = struct{}{}
	}
	for _, pl := range s.library.Playlists {
		for _, t := range pl.Tracks {
			pinned[sanitizeID(t.ID)] = struct{}{}
		}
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
