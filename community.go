package main

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

const communityFeedCacheTTL = 30 * time.Second

var communityCache = struct {
	mu              sync.RWMutex
	fetchedAt       time.Time
	mostPlayed      []CommunityTrack
	recentlyAdded   []CommunityTrack
	publicPlaylists []CommunityPlaylist
	likesByClient   map[string]map[string]bool
}{}

func sanitizePublicTracks(tracks []TrackMetadata) []TrackMetadata {
	if len(tracks) == 0 {
		return []TrackMetadata{}
	}
	out := make([]TrackMetadata, len(tracks))
	for i, t := range tracks {
		t.LocalAudioPath = nil
		t.LocalCoverPath = nil
		out[i] = t
	}
	return out
}

func invalidateCommunityCache() {
	communityCache.mu.Lock()
	communityCache.fetchedAt = time.Time{}
	communityCache.mu.Unlock()
}

type CommunityTrack struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	Artist         string `json:"artist"`
	Album          string `json:"album"`
	DurationMs     uint64 `json:"durationMs"`
	CoverURL       string `json:"coverUrl,omitempty"`
	StreamURL      string `json:"streamUrl"`
	AudioQuality   string `json:"audioQuality,omitempty"`
	BitrateKbps    int    `json:"bitrateKbps,omitempty"`
	PlayCount      int    `json:"playCount"`
	UploadedByName string `json:"uploadedByName,omitempty"`
	UploadedAt     int64  `json:"uploadedAt,omitempty"`
}

type CommunityPlaylist struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	OwnerName   string          `json:"ownerName"`
	OwnerID     string          `json:"ownerId"`
	IsMine      bool            `json:"isMine"`
	CoverURL    *string         `json:"coverUrl"`
	SourceType  string          `json:"sourceType"`
	TrackCount  int             `json:"trackCount"`
	LikesCount  int             `json:"likesCount"`
	IsLiked     bool            `json:"isLiked"`
	Tracks      []TrackMetadata `json:"tracks"`
	ImportedAt  uint64          `json:"importedAt"`
}

type CommunityFeedResponse struct {
	MostPlayed      []CommunityTrack    `json:"mostPlayed"`
	RecentlyAdded   []CommunityTrack    `json:"recentlyAdded"`
	PublicPlaylists []CommunityPlaylist `json:"publicPlaylists"`
}

func (s *Server) handleCommunityFeed(w http.ResponseWriter, r *http.Request) {
	myClientID := s.requestClientID(r)

	// Fast path: serve from 30s in-memory cache with per-client isMine/isLiked personalization (<0.2ms, zero SQLite queries).
	communityCache.mu.RLock()
	if !communityCache.fetchedAt.IsZero() && time.Since(communityCache.fetchedAt) < communityFeedCacheTTL {
		mp := communityCache.mostPlayed
		ra := communityCache.recentlyAdded
		myLikeSet := communityCache.likesByClient[myClientID]
		pls := make([]CommunityPlaylist, len(communityCache.publicPlaylists))
		for i, pl := range communityCache.publicPlaylists {
			pl.IsMine = pl.OwnerID == myClientID
			pl.IsLiked = myLikeSet[pl.OwnerID+"::"+pl.ID]
			pls[i] = pl
		}
		communityCache.mu.RUnlock()
		writeJSON(w, http.StatusOK, CommunityFeedResponse{
			MostPlayed:      mp,
			RecentlyAdded:   ra,
			PublicPlaylists: pls,
		})
		return
	}
	communityCache.mu.RUnlock()

	// Build client ID -> display name map
	adminUser, _ := s.auth.Me()
	if adminUser == "" {
		adminUser = "Admin"
	}
	clientNames := map[string]string{"admin": adminUser}
	for _, c := range s.auth.ListClients() {
		clientNames[c.ID] = c.Name
	}

	// Count plays per track across all users from taste_events
	playCounts := make(map[string]int)
	if rows, err := s.taste.db.Query(`
		SELECT track_id, COUNT(*) FROM taste_events
		WHERE event_type = 'play'
		GROUP BY track_id`); err == nil {
		for rows.Next() {
			var tid string
			var cnt int
			if err := rows.Scan(&tid, &cnt); err == nil {
				playCounts[tid] = cnt
			}
		}
		rows.Close()
	}

	stored := s.store.ListTracks()
	toCommunityTrack := func(t StoredTrack) CommunityTrack {
		pc := playCounts[t.ID]
		for _, alias := range t.Aliases {
			pc += playCounts[alias]
		}
		uploaderName := clientNames[t.UploadedBy]
		if uploaderName == "" {
			uploaderName = adminUser
		}
		return CommunityTrack{
			ID:             t.ID,
			Title:          t.Title,
			Artist:         t.Artist,
			Album:          t.Album,
			DurationMs:     t.DurationMs,
			CoverURL:       t.CoverURL,
			StreamURL:      t.StreamURL,
			AudioQuality:   t.AudioQuality,
			BitrateKbps:    t.BitrateKbps,
			PlayCount:      pc,
			UploadedByName: uploaderName,
			UploadedAt:     t.UploadedAt,
		}
	}

	// Most Played on Mazzi (Top 15 stored tracks — instant playback!)
	mostPlayed := make([]CommunityTrack, 0, len(stored))
	for _, t := range stored {
		mostPlayed = append(mostPlayed, toCommunityTrack(t))
	}
	sort.Slice(mostPlayed, func(i, j int) bool {
		if mostPlayed[i].PlayCount != mostPlayed[j].PlayCount {
			return mostPlayed[i].PlayCount > mostPlayed[j].PlayCount
		}
		return mostPlayed[i].UploadedAt > mostPlayed[j].UploadedAt
	})
	if len(mostPlayed) > 15 {
		mostPlayed = mostPlayed[:15]
	}

	// Fresh on Mazzi (Top 10 newest uploaded tracks)
	recentlyAdded := make([]CommunityTrack, 0, len(stored))
	for _, t := range stored {
		recentlyAdded = append(recentlyAdded, toCommunityTrack(t))
	}
	sort.Slice(recentlyAdded, func(i, j int) bool {
		return recentlyAdded[i].UploadedAt > recentlyAdded[j].UploadedAt
	})
	if len(recentlyAdded) > 10 {
		recentlyAdded = recentlyAdded[:10]
	}

	// Load playlist like counts & per-client liked sets
	likeCounts := make(map[string]int)
	likesByClient := make(map[string]map[string]bool)
	if rows, err := s.store.db.Query(`SELECT client_id, owner_id, playlist_id FROM playlist_likes`); err == nil {
		for rows.Next() {
			var cid, oid, pid string
			if err := rows.Scan(&cid, &oid, &pid); err == nil {
				key := oid + "::" + pid
				likeCounts[key]++
				if likesByClient[cid] == nil {
					likesByClient[cid] = make(map[string]bool)
				}
				likesByClient[cid][key] = true
			}
		}
		rows.Close()
	}
	myLikes := likesByClient[myClientID]

	// Community Public Playlists (from all clients' libraries; nil isPublic defaults to true)
	publicPlaylists := make([]CommunityPlaylist, 0)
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
				if len(pl.Tracks) == 0 {
					continue
				}
				// Default Public unless explicitly set to false
				if pl.IsPublic != nil && !*pl.IsPublic {
					continue
				}
				cover := pl.CoverURL
				if (cover == nil || *cover == "") && pl.Tracks[0].CoverURL != nil {
					cover = pl.Tracks[0].CoverURL
				}
				likeKey := ownerID + "::" + pl.ID
				publicPlaylists = append(publicPlaylists, CommunityPlaylist{
					ID:          pl.ID,
					Name:        pl.Name,
					Description: pl.Description,
					OwnerName:   ownerName,
					OwnerID:     ownerID,
					IsMine:      ownerID == myClientID,
					CoverURL:    cover,
					SourceType:  pl.SourceType,
					TrackCount:  len(pl.Tracks),
					LikesCount:  likeCounts[likeKey],
					IsLiked:     myLikes[likeKey],
					Tracks:      sanitizePublicTracks(pl.Tracks),
					ImportedAt:  pl.ImportedAt,
				})
			}
		}
		rows.Close()
	}
	sort.Slice(publicPlaylists, func(i, j int) bool {
		if publicPlaylists[i].LikesCount != publicPlaylists[j].LikesCount {
			return publicPlaylists[i].LikesCount > publicPlaylists[j].LikesCount
		}
		if publicPlaylists[i].TrackCount != publicPlaylists[j].TrackCount {
			return publicPlaylists[i].TrackCount > publicPlaylists[j].TrackCount
		}
		return publicPlaylists[i].ImportedAt > publicPlaylists[j].ImportedAt
	})
	if len(publicPlaylists) > 50 {
		publicPlaylists = publicPlaylists[:50]
	}

	communityCache.mu.Lock()
	communityCache.fetchedAt = time.Now()
	communityCache.mostPlayed = mostPlayed
	communityCache.recentlyAdded = recentlyAdded
	communityCache.publicPlaylists = publicPlaylists
	communityCache.likesByClient = likesByClient
	communityCache.mu.Unlock()

	writeJSON(w, http.StatusOK, CommunityFeedResponse{
		MostPlayed:      mostPlayed,
		RecentlyAdded:   recentlyAdded,
		PublicPlaylists: publicPlaylists,
	})
}

func (s *Server) handleTogglePlaylistLike(w http.ResponseWriter, r *http.Request) {
	myClientID := s.requestClientID(r)
	ownerID := strings.TrimSpace(r.PathValue("ownerId"))
	playlistID := strings.TrimSpace(r.PathValue("playlistId"))
	if ownerID == "" || playlistID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ownerId and playlistId are required"})
		return
	}

	var exists int
	err := s.store.db.QueryRow(
		`SELECT 1 FROM playlist_likes WHERE client_id = ? AND owner_id = ? AND playlist_id = ?`,
		myClientID, ownerID, playlistID,
	).Scan(&exists)

	liked := false
	if err == nil {
		_, _ = s.store.db.Exec(
			`DELETE FROM playlist_likes WHERE client_id = ? AND owner_id = ? AND playlist_id = ?`,
			myClientID, ownerID, playlistID,
		)
	} else {
		_, _ = s.store.db.Exec(
			`INSERT OR IGNORE INTO playlist_likes (client_id, owner_id, playlist_id, created_at) VALUES (?, ?, ?, ?)`,
			myClientID, ownerID, playlistID, time.Now().UnixMilli(),
		)
		liked = true
	}

	var likesCount int
	_ = s.store.db.QueryRow(
		`SELECT COUNT(*) FROM playlist_likes WHERE owner_id = ? AND playlist_id = ?`,
		ownerID, playlistID,
	).Scan(&likesCount)

	invalidateCommunityCache()

	writeJSON(w, http.StatusOK, map[string]any{
		"ownerId":    ownerID,
		"playlistId": playlistID,
		"liked":      liked,
		"likesCount": likesCount,
	})
}
