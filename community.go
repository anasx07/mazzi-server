package main

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
)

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
		defer rows.Close()
		for rows.Next() {
			var tid string
			var cnt int
			if err := rows.Scan(&tid, &cnt); err == nil {
				playCounts[tid] = cnt
			}
		}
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

	// Community Public Playlists (from all clients' libraries; nil isPublic defaults to true)
	publicPlaylists := make([]CommunityPlaylist, 0)
	if rows, err := s.store.db.Query(`SELECT key, value_json FROM library_kv`); err == nil {
		defer rows.Close()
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
					Tracks:      pl.Tracks,
					ImportedAt:  pl.ImportedAt,
				})
			}
		}
	}
	sort.Slice(publicPlaylists, func(i, j int) bool {
		if publicPlaylists[i].TrackCount != publicPlaylists[j].TrackCount {
			return publicPlaylists[i].TrackCount > publicPlaylists[j].TrackCount
		}
		return publicPlaylists[i].ImportedAt > publicPlaylists[j].ImportedAt
	})
	if len(publicPlaylists) > 15 {
		publicPlaylists = publicPlaylists[:15]
	}

	writeJSON(w, http.StatusOK, CommunityFeedResponse{
		MostPlayed:      mostPlayed,
		RecentlyAdded:   recentlyAdded,
		PublicPlaylists: publicPlaylists,
	})
}
