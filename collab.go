package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type CollabMemberInfo struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	AvatarURL   string `json:"avatarUrl,omitempty"`
	IsOwner     bool   `json:"isOwner"`
}

type CollabTrackEntry struct {
	Track         TrackMetadata `json:"track"`
	AddedBy       string        `json:"addedBy"`
	AddedByName   string        `json:"addedByName"`
	AddedByAvatar string        `json:"addedByAvatar,omitempty"`
	AddedAt       int64         `json:"addedAt"`
}

type CollabPlaylistDTO struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	OwnerID     string             `json:"ownerId"`
	OwnerName   string             `json:"ownerName"`
	IsPublic    bool               `json:"isPublic"`
	CanEdit     bool               `json:"canEdit"`
	IsOwner     bool               `json:"isOwner"`
	TrackCount  int                `json:"trackCount"`
	CoverURL    *string            `json:"coverUrl,omitempty"`
	Members     []CollabMemberInfo `json:"members"`
	Tracks      []CollabTrackEntry `json:"tracks,omitempty"`
	CreatedAt   int64              `json:"createdAt"`
	UpdatedAt   int64              `json:"updatedAt"`
}

func (s *Server) collabAvatarURL(clientID string) string {
	p := s.getStoredProfile(clientID)
	if p.avatarExt == "" {
		return ""
	}
	return "/api/avatars/" + sanitizeID(clientID) + "?v=" + strconv.FormatInt(p.updatedAt, 10)
}

func (s *Server) isCollabMember(playlistID, clientID string) bool {
	var n int
	_ = s.store.db.QueryRow(`SELECT COUNT(*) FROM collab_members WHERE playlist_id = ? AND client_id = ?`, playlistID, clientID).Scan(&n)
	return n > 0
}

func (s *Server) loadCollabDTO(id, viewerID string, includeTracks bool) (CollabPlaylistDTO, bool) {
	var dto CollabPlaylistDTO
	var pubInt int
	err := s.store.db.QueryRow(`
		SELECT id, name, description, owner_id, is_public, created_at, updated_at
		FROM collab_playlists WHERE id = ?`, id,
	).Scan(&dto.ID, &dto.Name, &dto.Description, &dto.OwnerID, &pubInt, &dto.CreatedAt, &dto.UpdatedAt)
	if err != nil {
		return dto, false
	}
	dto.IsPublic = pubInt != 0
	dto.OwnerName = s.resolveDisplayName(dto.OwnerID)
	dto.IsOwner = dto.OwnerID == viewerID
	dto.CanEdit = dto.IsOwner || s.isCollabMember(id, viewerID)

	// Members (owner first)
	dto.Members = []CollabMemberInfo{{
		ID:          dto.OwnerID,
		DisplayName: dto.OwnerName,
		AvatarURL:   s.collabAvatarURL(dto.OwnerID),
		IsOwner:     true,
	}}
	var memberIDs []string
	if rows, err := s.store.db.Query(`SELECT client_id FROM collab_members WHERE playlist_id = ? ORDER BY added_at ASC`, id); err == nil {
		for rows.Next() {
			var cid string
			if err := rows.Scan(&cid); err == nil && cid != dto.OwnerID {
				memberIDs = append(memberIDs, cid)
			}
		}
		rows.Close()
	}
	for _, cid := range memberIDs {
		dto.Members = append(dto.Members, CollabMemberInfo{
			ID:          cid,
			DisplayName: s.resolveDisplayName(cid),
			AvatarURL:   s.collabAvatarURL(cid),
			IsOwner:     false,
		})
	}

	_ = s.store.db.QueryRow(`SELECT COUNT(*) FROM collab_tracks WHERE playlist_id = ?`, id).Scan(&dto.TrackCount)

	var firstJSON string
	if err := s.store.db.QueryRow(`SELECT track_json FROM collab_tracks WHERE playlist_id = ? ORDER BY added_at ASC LIMIT 1`, id).Scan(&firstJSON); err == nil {
		var t TrackMetadata
		if json.Unmarshal([]byte(firstJSON), &t) == nil && t.CoverURL != nil && *t.CoverURL != "" {
			dto.CoverURL = t.CoverURL
		}
	}

	if includeTracks {
		type rawCollabRow struct {
			raw     string
			addedBy string
			addedAt int64
		}
		var rawRows []rawCollabRow
		if rows, err := s.store.db.Query(`
			SELECT track_json, added_by, added_at
			FROM collab_tracks WHERE playlist_id = ? ORDER BY added_at ASC`, id,
		); err == nil {
			for rows.Next() {
				var rr rawCollabRow
				if err := rows.Scan(&rr.raw, &rr.addedBy, &rr.addedAt); err == nil {
					rawRows = append(rawRows, rr)
				}
			}
			rows.Close()
		}
		dto.Tracks = make([]CollabTrackEntry, 0, len(rawRows))
		for _, rr := range rawRows {
			var tm TrackMetadata
			if json.Unmarshal([]byte(rr.raw), &tm) != nil {
				continue
			}
			dto.Tracks = append(dto.Tracks, CollabTrackEntry{
				Track:         tm,
				AddedBy:       rr.addedBy,
				AddedByName:   s.resolveDisplayName(rr.addedBy),
				AddedByAvatar: s.collabAvatarURL(rr.addedBy),
				AddedAt:       rr.addedAt,
			})
		}
	}

	return dto, true
}

func (s *Server) handleListCollabPlaylists(w http.ResponseWriter, r *http.Request) {
	viewer := s.requestClientID(r)
	rows, err := s.store.db.Query(`
		SELECT id FROM collab_playlists
		ORDER BY updated_at DESC`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	out := make([]CollabPlaylistDTO, 0)
	for _, id := range ids {
		dto, ok := s.loadCollabDTO(id, viewer, false)
		if !ok {
			continue
		}
		if !dto.IsPublic && !dto.CanEdit {
			continue
		}
		out = append(out, dto)
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlists": out})
}

func (s *Server) handleCreateCollabPlaylist(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	me := s.requestClientID(r)
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		IsPublic    bool   `json:"isPublic"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	name := clampStr(req.Name, 64)
	if name == "" {
		writeError(w, http.StatusBadRequest, "playlist name is required")
		return
	}
	now := time.Now().UnixMilli()
	id := "cp_" + randomHex(6)
	if _, err := s.store.db.Exec(`
		INSERT INTO collab_playlists (id, name, description, owner_id, is_public, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, name, clampStr(req.Description, 200), me, boolToInt(req.IsPublic), now, now,
	); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	dto, _ := s.loadCollabDTO(id, me, true)
	writeJSON(w, http.StatusCreated, dto)
}

func (s *Server) handleGetCollabPlaylist(w http.ResponseWriter, r *http.Request) {
	viewer := s.requestClientID(r)
	id := strings.TrimSpace(r.PathValue("id"))
	dto, ok := s.loadCollabDTO(id, viewer, true)
	if !ok {
		writeError(w, http.StatusNotFound, "collab playlist not found")
		return
	}
	if !dto.IsPublic && !dto.CanEdit {
		writeError(w, http.StatusForbidden, "this collaborative playlist is private")
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleUpdateCollabPlaylist(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	me := s.requestClientID(r)
	id := strings.TrimSpace(r.PathValue("id"))
	cur, ok := s.loadCollabDTO(id, me, false)
	if !ok {
		writeError(w, http.StatusNotFound, "collab playlist not found")
		return
	}
	if !cur.IsOwner {
		writeError(w, http.StatusForbidden, "only the playlist owner can update settings")
		return
	}
	var req struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		IsPublic    *bool   `json:"isPublic"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	nextName := cur.Name
	if req.Name != nil && clampStr(*req.Name, 64) != "" {
		nextName = clampStr(*req.Name, 64)
	}
	nextDesc := cur.Description
	if req.Description != nil {
		nextDesc = clampStr(*req.Description, 200)
	}
	nextPub := cur.IsPublic
	if req.IsPublic != nil {
		nextPub = *req.IsPublic
	}
	now := time.Now().UnixMilli()
	_, _ = s.store.db.Exec(`
		UPDATE collab_playlists SET name = ?, description = ?, is_public = ?, updated_at = ? WHERE id = ?`,
		nextName, nextDesc, boolToInt(nextPub), now, id,
	)
	dto, _ := s.loadCollabDTO(id, me, true)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleDeleteCollabPlaylist(w http.ResponseWriter, r *http.Request) {
	me := s.requestClientID(r)
	id := strings.TrimSpace(r.PathValue("id"))
	cur, ok := s.loadCollabDTO(id, me, false)
	if !ok {
		writeError(w, http.StatusNotFound, "collab playlist not found")
		return
	}
	if !cur.IsOwner {
		writeError(w, http.StatusForbidden, "only the playlist owner can delete this playlist")
		return
	}
	_, _ = s.store.db.Exec(`DELETE FROM collab_playlists WHERE id = ?`, id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleAddCollabMember(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	me := s.requestClientID(r)
	id := strings.TrimSpace(r.PathValue("id"))
	cur, ok := s.loadCollabDTO(id, me, false)
	if !ok {
		writeError(w, http.StatusNotFound, "collab playlist not found")
		return
	}
	if !cur.IsOwner {
		writeError(w, http.StatusForbidden, "only the owner can invite collaborators")
		return
	}
	var req struct {
		UserID string `json:"userId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	target := strings.TrimSpace(req.UserID)
	if target == "" || target == me {
		writeError(w, http.StatusBadRequest, "invalid userId")
		return
	}
	// Enforce Mutual Follow requirement!
	if !s.isFollowing(me, target) || !s.isFollowing(target, me) {
		writeError(w, http.StatusForbidden, "mutual follow required to collaborate on a playlist")
		return
	}
	now := time.Now().UnixMilli()
	already := s.isCollabMember(id, target)
	_, _ = s.store.db.Exec(`
		INSERT OR IGNORE INTO collab_members (playlist_id, client_id, added_at)
		VALUES (?, ?, ?)`, id, target, now,
	)
	if !already {
		actorName := s.resolveDisplayName(me)
		s.createNotification(target, me, "collab_invite", id, actorName+` invited you to collaborate on "`+cur.Name+`"`)
	}
	_, _ = s.store.db.Exec(`UPDATE collab_playlists SET updated_at = ? WHERE id = ?`, now, id)
	dto, _ := s.loadCollabDTO(id, me, true)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleRemoveCollabMember(w http.ResponseWriter, r *http.Request) {
	me := s.requestClientID(r)
	id := strings.TrimSpace(r.PathValue("id"))
	uid := strings.TrimSpace(r.PathValue("uid"))
	cur, ok := s.loadCollabDTO(id, me, false)
	if !ok {
		writeError(w, http.StatusNotFound, "collab playlist not found")
		return
	}
	if !cur.IsOwner && uid != me {
		writeError(w, http.StatusForbidden, "only the owner can remove other collaborators")
		return
	}
	_, _ = s.store.db.Exec(`DELETE FROM collab_members WHERE playlist_id = ? AND client_id = ?`, id, uid)
	dto, _ := s.loadCollabDTO(id, me, true)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleAddCollabTrack(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	me := s.requestClientID(r)
	id := strings.TrimSpace(r.PathValue("id"))
	cur, ok := s.loadCollabDTO(id, me, false)
	if !ok {
		writeError(w, http.StatusNotFound, "collab playlist not found")
		return
	}
	if !cur.CanEdit {
		writeError(w, http.StatusForbidden, "only collaborators can add tracks")
		return
	}
	var tm TrackMetadata
	if err := json.NewDecoder(r.Body).Decode(&tm); err != nil || strings.TrimSpace(tm.ID) == "" {
		writeError(w, http.StatusBadRequest, "valid TrackMetadata JSON required")
		return
	}
	// Strip machine-local paths before storing in shared playlist
	tm.LocalAudioPath = nil
	tm.LocalCoverPath = nil
	raw, _ := json.Marshal(tm)
	now := time.Now().UnixMilli()

	// Avoid duplicate track IDs inside the same collab playlist
	var dup int
	_ = s.store.db.QueryRow(`SELECT COUNT(*) FROM collab_tracks WHERE playlist_id = ? AND track_id = ?`, id, tm.ID).Scan(&dup)
	if dup == 0 {
		_, _ = s.store.db.Exec(`
			INSERT INTO collab_tracks (playlist_id, track_id, track_json, added_by, added_at)
			VALUES (?, ?, ?, ?, ?)`, id, tm.ID, string(raw), me, now,
		)
		_, _ = s.store.db.Exec(`UPDATE collab_playlists SET updated_at = ? WHERE id = ?`, now, id)
	}
	dto, _ := s.loadCollabDTO(id, me, true)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleRemoveCollabTrack(w http.ResponseWriter, r *http.Request) {
	me := s.requestClientID(r)
	id := strings.TrimSpace(r.PathValue("id"))
	tid := strings.TrimSpace(r.PathValue("trackId"))
	cur, ok := s.loadCollabDTO(id, me, false)
	if !ok {
		writeError(w, http.StatusNotFound, "collab playlist not found")
		return
	}
	if !cur.CanEdit {
		writeError(w, http.StatusForbidden, "only collaborators can remove tracks")
		return
	}
	_, _ = s.store.db.Exec(`DELETE FROM collab_tracks WHERE playlist_id = ? AND track_id = ?`, id, tid)
	_, _ = s.store.db.Exec(`UPDATE collab_playlists SET updated_at = ? WHERE id = ?`, time.Now().UnixMilli(), id)
	dto, _ := s.loadCollabDTO(id, me, true)
	writeJSON(w, http.StatusOK, dto)
}
