package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type FollowedArtist struct {
	ArtistID   string `json:"artistId"`
	Name       string `json:"name"`
	PictureURL string `json:"pictureUrl,omitempty"`
	FollowedAt int64  `json:"followedAt"`
}

type deezerAlbumBrief struct {
	ID          string
	Title       string
	RecordType  string
	ReleaseDate string
}

func (s *Server) fetchLatestArtistRelease(deezerArtistID string) (deezerAlbumBrief, bool) {
	dzID := cleanDeezerID(deezerArtistID)
	if dzID == "" {
		return deezerAlbumBrief{}, false
	}
	u := fmt.Sprintf("https://api.deezer.com/artist/%s/albums?limit=10", dzID)
	j, err := s.taste.getJSON(u)
	if err != nil {
		return deezerAlbumBrief{}, false
	}
	arr, _ := j["data"].([]any)
	var latest deezerAlbumBrief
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
		relDate, _ := m["release_date"].(string)
		recType, _ := m["record_type"].(string)
		if strings.TrimSpace(title) == "" || strings.TrimSpace(relDate) == "" {
			continue
		}
		if latest.ReleaseDate == "" || relDate > latest.ReleaseDate {
			latest = deezerAlbumBrief{
				ID:          strconv.FormatInt(int64(idNum), 10),
				Title:       strings.TrimSpace(title),
				RecordType:  strings.ToLower(strings.TrimSpace(recType)),
				ReleaseDate: strings.TrimSpace(relDate),
			}
		}
	}
	return latest, latest.ID != ""
}

func (s *Server) seedArtistReleaseState(artistID string) {
	var exists int
	_ = s.store.db.QueryRow(`SELECT COUNT(*) FROM artist_release_state WHERE artist_id = ?`, artistID).Scan(&exists)
	if exists > 0 {
		return
	}
	rel, ok := s.fetchLatestArtistRelease(artistID)
	now := time.Now().UnixMilli()
	if !ok {
		_, _ = s.store.db.Exec(`
			INSERT OR IGNORE INTO artist_release_state (artist_id, last_release_id, last_release_title, last_release_date, checked_at)
			VALUES (?, '', '', '', ?)`, artistID, now,
		)
		return
	}
	_, _ = s.store.db.Exec(`
		INSERT OR IGNORE INTO artist_release_state (artist_id, last_release_id, last_release_title, last_release_date, checked_at)
		VALUES (?, ?, ?, ?, ?)`,
		artistID, rel.ID, rel.Title, rel.ReleaseDate, now,
	)
}

func (s *Server) checkAllFollowedArtistsForReleases() {
	rows, err := s.store.db.Query(`SELECT DISTINCT artist_id, artist_name FROM client_artist_follows`)
	if err != nil {
		return
	}
	type target struct {
		id   string
		name string
	}
	var targets []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.id, &t.name); err == nil {
			targets = append(targets, t)
		}
	}
	rows.Close()

	if len(targets) == 0 {
		return
	}

	cutoffDate := time.Now().UTC().AddDate(0, 0, -21).Format("2006-01-02")
	for _, t := range targets {
		rel, ok := s.fetchLatestArtistRelease(t.id)
		now := time.Now().UnixMilli()
		if ok {
			var prevID, prevTitle, prevDate string
			err := s.store.db.QueryRow(`
				SELECT last_release_id, last_release_title, last_release_date
				FROM artist_release_state WHERE artist_id = ?`, t.id,
			).Scan(&prevID, &prevTitle, &prevDate)

			isNew := err == nil &&
				prevID != "" &&
				rel.ID != prevID &&
				rel.ReleaseDate >= prevDate &&
				rel.ReleaseDate >= cutoffDate &&
				normalizePart(rel.Title) != normalizePart(prevTitle)

			_, _ = s.store.db.Exec(`
				INSERT INTO artist_release_state (artist_id, last_release_id, last_release_title, last_release_date, checked_at)
				VALUES (?, ?, ?, ?, ?)
				ON CONFLICT(artist_id) DO UPDATE SET
					last_release_id = excluded.last_release_id,
					last_release_title = excluded.last_release_title,
					last_release_date = excluded.last_release_date,
					checked_at = excluded.checked_at`,
				t.id, rel.ID, rel.Title, rel.ReleaseDate, now,
			)

			if isNew {
				kind := rel.RecordType
				if kind == "" {
					kind = "release"
				}
				msg := fmt.Sprintf(`%s dropped a new %s: "%s"`, t.name, kind, rel.Title)
				fRows, fErr := s.store.db.Query(`SELECT client_id FROM client_artist_follows WHERE artist_id = ?`, t.id)
				if fErr == nil {
					var followers []string
					for fRows.Next() {
						var cid string
						if err := fRows.Scan(&cid); err == nil {
							followers = append(followers, cid)
						}
					}
					fRows.Close()
					for _, cid := range followers {
						// actor_id = artist name so notification displays cleanly
						_, _ = s.store.db.Exec(`
							INSERT INTO notifications (recipient_id, actor_id, notif_type, ref_id, message, is_read, created_at)
							VALUES (?, ?, 'new_release', ?, ?, 0, ?)`,
							cid, t.name, t.id, msg, now,
						)
					}
					log.Printf("release radar: %s -> notified %d followers", msg, len(followers))
				}
			}
		}
		time.Sleep(1200 * time.Millisecond)
	}
}

// StartArtistReleaseRadar checks unique followed artists every 6 hours for new Deezer releases.
func (s *Server) StartArtistReleaseRadar() {
	go func() {
		time.Sleep(2 * time.Minute)
		for {
			s.checkAllFollowedArtistsForReleases()
			time.Sleep(6 * time.Hour)
		}
	}()
}

func (s *Server) handleListFollowedArtists(w http.ResponseWriter, r *http.Request) {
	me := s.requestClientID(r)
	rows, err := s.store.db.Query(`
		SELECT artist_id, artist_name, picture_url, created_at
		FROM client_artist_follows
		WHERE client_id = ?
		ORDER BY created_at DESC`, me,
	)
	out := make([]FollowedArtist, 0)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var a FollowedArtist
			if err := rows.Scan(&a.ArtistID, &a.Name, &a.PictureURL, &a.FollowedAt); err == nil {
				out = append(out, a)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"artists": out})
}

func (s *Server) handleFollowArtist(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	me := s.requestClientID(r)
	artistID := strings.TrimSpace(r.PathValue("id"))
	if artistID == "" {
		writeError(w, http.StatusBadRequest, "artist id is required")
		return
	}
	var req struct {
		Name       string `json:"name"`
		PictureURL string `json:"pictureUrl"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	name := clampStr(req.Name, 80)
	if name == "" {
		name = artistID
	}
	now := time.Now().UnixMilli()
	_, _ = s.store.db.Exec(`
		INSERT INTO client_artist_follows (client_id, artist_id, artist_name, picture_url, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(client_id, artist_id) DO UPDATE SET
			artist_name = excluded.artist_name,
			picture_url = excluded.picture_url`,
		me, artistID, name, clampStr(req.PictureURL, 300), now,
	)
	// Seed latest release in background so first follow never spams old releases
	go s.seedArtistReleaseState(artistID)
	if s.taste != nil {
		s.taste.invalidateForYou(me)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "artistId": artistID, "following": true})
}

func (s *Server) handleUnfollowArtist(w http.ResponseWriter, r *http.Request) {
	me := s.requestClientID(r)
	artistID := strings.TrimSpace(r.PathValue("id"))
	_, _ = s.store.db.Exec(`DELETE FROM client_artist_follows WHERE client_id = ? AND artist_id = ?`, me, artistID)
	if s.taste != nil {
		s.taste.invalidateForYou(me)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "artistId": artistID, "following": false})
}
