package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

type AdminPlaylistSummary struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	OwnerID     string  `json:"ownerId"`
	OwnerName   string  `json:"ownerName"`
	IsOfficial  bool    `json:"isOfficial"`
	IsPublic    bool    `json:"isPublic"`
	SourceType  string  `json:"sourceType"`
	TrackCount  int     `json:"trackCount"`
	LikesCount  int     `json:"likesCount"`
	CoverURL    *string `json:"coverUrl"`
	ImportedAt  uint64  `json:"importedAt"`
}

func randomPlaylistID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "mazzi_" + hex.EncodeToString(b[:])
}

func (s *Server) handleBulkDeleteTracks(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs        []string `json:"ids"`
		SkipPinned bool     `json:"skipPinned"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if len(body.IDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ids list cannot be empty"})
		return
	}

	pinned := s.store.PinnedIDs()
	deleted := make([]string, 0, len(body.IDs))
	skippedPinned := make([]string, 0)
	notFound := make([]string, 0)
	var freedBytes int64

	seen := make(map[string]bool)
	for _, rawID := range body.IDs {
		id := sanitizeID(rawID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true

		if body.SkipPinned {
			if _, isPinned := pinned[id]; isPinned {
				skippedPinned = append(skippedPinned, id)
				continue
			}
		}

		if t, _, ok := s.store.GetTrack(id); ok {
			freedBytes += t.SizeBytes
		}
		ok, err := s.store.DeleteTrack(id)
		if err != nil {
			continue
		}
		if ok {
			deleted = append(deleted, id)
		} else {
			notFound = append(notFound, id)
		}
	}

	if len(deleted) > 0 {
		invalidateCommunityCache()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":       deleted,
		"deletedCount":  len(deleted),
		"skippedPinned": skippedPinned,
		"notFound":      notFound,
		"freedBytes":    freedBytes,
	})
}

func (s *Server) handleAdminListPlaylists(w http.ResponseWriter, r *http.Request) {
	clientNames := map[string]string{"admin": "Mazzi (Admin)"}
	if rows, err := s.store.db.Query(`SELECT id, name FROM clients`); err == nil {
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err == nil {
				clientNames[id] = name
			}
		}
		rows.Close()
	}

	likeCounts := make(map[string]int)
	if rows, err := s.store.db.Query(`SELECT owner_id, playlist_id, COUNT(*) FROM playlist_likes GROUP BY owner_id, playlist_id`); err == nil {
		for rows.Next() {
			var oid, pid string
			var cnt int
			if err := rows.Scan(&oid, &pid, &cnt); err == nil {
				likeCounts[oid+"::"+pid] = cnt
			}
		}
		rows.Close()
	}

	out := make([]AdminPlaylistSummary, 0)
	if rows, err := s.store.db.Query(`SELECT key, value_json FROM library_kv`); err == nil {
		for rows.Next() {
			var kvKey, rawJSON string
			if err := rows.Scan(&kvKey, &rawJSON); err != nil {
				continue
			}
			ownerID := "admin"
			if strings.HasPrefix(kvKey, "client:") {
				ownerID = strings.TrimPrefix(kvKey, "client:")
			}
			ownerName := clientNames[ownerID]
			if ownerName == "" {
				ownerName = ownerID
			}
			var lib LibraryState
			if err := json.Unmarshal([]byte(rawJSON), &lib); err != nil {
				continue
			}
			for _, pl := range lib.Playlists {
				isPub := true
				if pl.IsPublic != nil {
					isPub = *pl.IsPublic
				}
				cover := pl.CoverURL
				if (cover == nil || *cover == "") && len(pl.Tracks) > 0 && pl.Tracks[0].CoverURL != nil {
					cover = pl.Tracks[0].CoverURL
				}
				isOfficial := ownerID == "admin"
				out = append(out, AdminPlaylistSummary{
					ID:          pl.ID,
					Name:        pl.Name,
					Description: pl.Description,
					OwnerID:     ownerID,
					OwnerName:   ownerName,
					IsOfficial:  isOfficial,
					IsPublic:    isPub,
					SourceType:  pl.SourceType,
					TrackCount:  len(pl.Tracks),
					LikesCount:  likeCounts[ownerID+"::"+pl.ID],
					CoverURL:    cover,
					ImportedAt:  pl.ImportedAt,
				})
			}
		}
		rows.Close()
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].IsOfficial != out[j].IsOfficial {
			return out[i].IsOfficial
		}
		return out[i].ImportedAt > out[j].ImportedAt
	})

	writeJSON(w, http.StatusOK, map[string]any{"playlists": out})
}

func (s *Server) handleAdminCreatePlaylist(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		CoverURL    string   `json:"coverUrl"`
		IsPublic    *bool    `json:"isPublic"`
		TrackIDs    []string `json:"trackIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "playlist name is required"})
		return
	}

	// Build metadata lookup from taste_events (newest first) + library_kv as fallback
	// so newly created official playlists include real CoverURL and DurationMs.
	type trackMetaHint struct {
		coverURL   string
		durationMs uint64
	}
	metaHints := make(map[string]trackMetaHint)
	if rows, err := s.store.db.Query(
		`SELECT track_id, cover_url, duration_ms FROM taste_events WHERE cover_url != '' OR duration_ms > 0 ORDER BY created_at DESC`,
	); err == nil {
		for rows.Next() {
			var tid, cov string
			var dur uint64
			if err := rows.Scan(&tid, &cov, &dur); err != nil {
				continue
			}
			cur := metaHints[tid]
			if cur.coverURL == "" && strings.TrimSpace(cov) != "" {
				cur.coverURL = strings.TrimSpace(cov)
			}
			if cur.durationMs == 0 && dur > 0 {
				cur.durationMs = dur
			}
			metaHints[tid] = cur
		}
		rows.Close()
	}
	if rows, err := s.store.db.Query(`SELECT value_json FROM library_kv`); err == nil {
		for rows.Next() {
			var rawJSON string
			if err := rows.Scan(&rawJSON); err != nil {
				continue
			}
			var l LibraryState
			if json.Unmarshal([]byte(rawJSON), &l) != nil {
				continue
			}
			apply := func(t TrackMetadata) {
				cur := metaHints[t.ID]
				if cur.coverURL == "" && t.CoverURL != nil && strings.TrimSpace(*t.CoverURL) != "" {
					cur.coverURL = strings.TrimSpace(*t.CoverURL)
				}
				if cur.durationMs == 0 && t.DurationMs > 0 {
					cur.durationMs = t.DurationMs
				}
				metaHints[t.ID] = cur
			}
			for _, t := range l.SavedTracks {
				apply(t)
			}
			for _, p := range l.Playlists {
				for _, t := range p.Tracks {
					apply(t)
				}
			}
		}
		rows.Close()
	}

	tracks := make([]TrackMetadata, 0, len(body.TrackIDs))
	seen := make(map[string]bool)
	now := uint64(time.Now().UnixMilli())
	for _, rawID := range body.TrackIDs {
		id := sanitizeID(rawID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		stored, _, ok := s.store.GetTrack(id)
		if !ok {
			continue
		}
		hint := metaHints[stored.ID]
		var tc *string
		if hint.coverURL != "" {
			c := hint.coverURL
			tc = &c
		}
		tracks = append(tracks, TrackMetadata{
			ID:         stored.ID,
			Title:      stored.Title,
			Artist:     stored.Artist,
			Album:      stored.Album,
			CoverURL:   tc,
			DurationMs: hint.durationMs,
			AddedAt:    now,
		})
	}

	isPub := true
	if body.IsPublic != nil {
		isPub = *body.IsPublic
	}
	var coverPtr *string
	if c := strings.TrimSpace(body.CoverURL); c != "" {
		coverPtr = &c
	} else if len(tracks) > 0 && tracks[0].CoverURL != nil && *tracks[0].CoverURL != "" {
		c := *tracks[0].CoverURL
		coverPtr = &c
	}

	pl := PlaylistMetadata{
		ID:          randomPlaylistID(),
		Name:        name,
		Description: strings.TrimSpace(body.Description),
		Owner:       "Mazzi",
		CoverURL:    coverPtr,
		SourceType:  "official",
		IsPublic:    &isPub,
		Tracks:      tracks,
		ImportedAt:  now,
	}

	if err := s.store.UpdateLibraryForClient("", func(lib *LibraryState) error {
		lib.Playlists = append([]PlaylistMetadata{pl}, lib.Playlists...)
		return nil
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("failed to save playlist: %v", err)})
		return
	}

	invalidateCommunityCache()
	writeJSON(w, http.StatusCreated, pl)
}

func (s *Server) handleAdminUpdatePlaylist(w http.ResponseWriter, r *http.Request) {
	ownerID := strings.TrimSpace(r.PathValue("ownerId"))
	playlistID := strings.TrimSpace(r.PathValue("playlistId"))
	if ownerID == "" || playlistID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ownerId and playlistId are required"})
		return
	}

	var body struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		IsPublic    *bool   `json:"isPublic"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}

	clientKey := ownerID
	if ownerID == "admin" || ownerID == "default" {
		clientKey = ""
	}
	errNotFound := fmt.Errorf("playlist not found")
	err := s.store.UpdateLibraryForClient(clientKey, func(lib *LibraryState) error {
		for i := range lib.Playlists {
			if lib.Playlists[i].ID == playlistID {
				if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
					lib.Playlists[i].Name = strings.TrimSpace(*body.Name)
				}
				if body.Description != nil {
					lib.Playlists[i].Description = strings.TrimSpace(*body.Description)
				}
				if body.IsPublic != nil {
					v := *body.IsPublic
					lib.Playlists[i].IsPublic = &v
				}
				return nil
			}
		}
		return errNotFound
	})
	if err == errNotFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "playlist not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	invalidateCommunityCache()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminDeletePlaylist(w http.ResponseWriter, r *http.Request) {
	ownerID := strings.TrimSpace(r.PathValue("ownerId"))
	playlistID := strings.TrimSpace(r.PathValue("playlistId"))
	if ownerID == "" || playlistID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ownerId and playlistId are required"})
		return
	}

	clientKey := ownerID
	normalizedOwner := ownerID
	if ownerID == "admin" || ownerID == "default" {
		clientKey = ""
		normalizedOwner = "admin"
	}
	errNotFound := fmt.Errorf("playlist not found")
	err := s.store.UpdateLibraryForClient(clientKey, func(lib *LibraryState) error {
		next := make([]PlaylistMetadata, 0, len(lib.Playlists))
		removed := false
		for _, pl := range lib.Playlists {
			if pl.ID == playlistID {
				removed = true
				continue
			}
			next = append(next, pl)
		}
		if !removed {
			return errNotFound
		}
		lib.Playlists = next
		return nil
	})
	if err == errNotFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "playlist not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_, _ = s.store.db.Exec(`DELETE FROM playlist_likes WHERE owner_id = ? AND playlist_id = ?`, normalizedOwner, playlistID)
	invalidateCommunityCache()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": playlistID, "ownerId": normalizedOwner})
}
