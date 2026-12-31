package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type UserProfileSummary struct {
	ID                   string       `json:"id"`
	DisplayName          string       `json:"displayName"`
	Bio                  string       `json:"bio"`
	AvatarURL            string       `json:"avatarUrl,omitempty"`
	Role                 string       `json:"role"`
	ShareStatus          bool         `json:"shareStatus"`
	FollowersVisibility  string       `json:"followersVisibility"`
	FollowingVisibility  string       `json:"followingVisibility"`
	ArtistsVisibility    string       `json:"artistsVisibility"`
	IsMe                 bool         `json:"isMe"`
	FollowersCount       int          `json:"followersCount"`
	FollowingCount       int          `json:"followingCount"`
	IsFollowing          bool         `json:"isFollowing"`
	FollowsMe            bool         `json:"followsMe"`
	IsMutual             bool         `json:"isMutual"`
	TracksUploaded       int          `json:"tracksUploaded"`
	HelpedPlays          int          `json:"helpedPlays"`
	PublicPlaylistsCount int          `json:"publicPlaylistsCount"`
	LiveNow              *PublicLiveTrack `json:"liveNow,omitempty"`
}

type MiniProfileRef struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	AvatarURL   string `json:"avatarUrl,omitempty"`
}

type UserProfileDetail struct {
	UserProfileSummary
	CanViewFollowers bool                `json:"canViewFollowers"`
	CanViewFollowing bool                `json:"canViewFollowing"`
	CanViewArtists   bool                `json:"canViewArtists"`
	Followers        []MiniProfileRef    `json:"followers,omitempty"`
	Following        []MiniProfileRef    `json:"following,omitempty"`
	FollowedArtists  []FollowedArtist    `json:"followedArtists,omitempty"`
	PublicPlaylists  []CommunityPlaylist `json:"publicPlaylists"`
	RecentUploads    []CommunityTrack    `json:"recentUploads"`
}

type storedProfileRow struct {
	displayName  string
	bio          string
	avatarExt    string
	shareStatus  bool
	followersVis string
	followingVis string
	artistsVis   string
	updatedAt    int64
}

func normalizeVisibility(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "friends", "mutual":
		return "friends"
	case "private":
		return "private"
	default:
		return "public"
	}
}

func canViewVisibility(vis string, isMe, isMutual bool) bool {
	if isMe {
		return true
	}
	switch normalizeVisibility(vis) {
	case "private":
		return false
	case "friends":
		return isMutual
	default:
		return true
	}
}

func (s *Server) avatarsDir() string {
	return filepath.Join(s.store.dataDir, "avatars")
}

func (s *Server) getStoredProfile(clientID string) storedProfileRow {
	row := storedProfileRow{
		shareStatus:  true,
		followersVis: "public",
		followingVis: "public",
		artistsVis:   "public",
	}
	var shareInt int
	err := s.store.db.QueryRow(`
		SELECT display_name, bio, avatar_ext, share_status, followers_vis, following_vis, artists_vis, updated_at
		FROM client_profiles WHERE client_id = ?`, clientID,
	).Scan(&row.displayName, &row.bio, &row.avatarExt, &shareInt, &row.followersVis, &row.followingVis, &row.artistsVis, &row.updatedAt)
	if err == nil {
		row.shareStatus = shareInt != 0
		row.followersVis = normalizeVisibility(row.followersVis)
		row.followingVis = normalizeVisibility(row.followingVis)
		row.artistsVis = normalizeVisibility(row.artistsVis)
	}
	return row
}

func (s *Server) defaultDisplayName(clientID string) string {
	if clientID == "admin" {
		u, _ := s.auth.Me()
		if u != "" {
			return u
		}
		return "Admin"
	}
	if c, ok := s.auth.GetClientByID(clientID); ok {
		return c.Name
	}
	return clientID
}

func (s *Server) resolveDisplayName(clientID string) string {
	p := s.getStoredProfile(clientID)
	if strings.TrimSpace(p.displayName) != "" {
		return p.displayName
	}
	return s.defaultDisplayName(clientID)
}

func (s *Server) countFollows(clientID string) (followers, following int) {
	_ = s.store.db.QueryRow(`SELECT COUNT(*) FROM client_follows WHERE following_id = ?`, clientID).Scan(&followers)
	_ = s.store.db.QueryRow(`SELECT COUNT(*) FROM client_follows WHERE follower_id = ?`, clientID).Scan(&following)
	return
}

func (s *Server) isFollowing(followerID, followingID string) bool {
	if followerID == followingID {
		return false
	}
	var n int
	_ = s.store.db.QueryRow(`SELECT COUNT(*) FROM client_follows WHERE follower_id = ? AND following_id = ?`, followerID, followingID).Scan(&n)
	return n > 0
}

func (s *Server) buildUserSummary(targetID, viewerID string) (UserProfileSummary, bool) {
	role := "friend"
	var tracksUp int
	if targetID == "admin" {
		role = "vip"
		_ = s.store.db.QueryRow(`SELECT COUNT(*) FROM tracks WHERE uploaded_by = 'admin'`).Scan(&tracksUp)
	} else {
		c, ok := s.auth.GetClientByID(targetID)
		if !ok {
			return UserProfileSummary{}, false
		}
		role = c.Role
		tracksUp = c.TracksUploaded
	}

	p := s.getStoredProfile(targetID)
	displayName := strings.TrimSpace(p.displayName)
	if displayName == "" {
		displayName = s.defaultDisplayName(targetID)
	}
	avatarURL := ""
	if p.avatarExt != "" {
		avatarURL = "/api/avatars/" + sanitizeID(targetID) + "?v=" + strconv.FormatInt(p.updatedAt, 10)
	}

	followers, following := s.countFollows(targetID)
	iFollow := s.isFollowing(viewerID, targetID)
	followsMe := s.isFollowing(targetID, viewerID)
	mutual := iFollow && followsMe

	// Count public playlists
	kvKey := libraryKeyForClient(targetID)
	pubCount := 0
	var rawJSON string
	if err := s.store.db.QueryRow(`SELECT value_json FROM library_kv WHERE key = ?`, kvKey).Scan(&rawJSON); err == nil {
		var lib LibraryState
		if json.Unmarshal([]byte(rawJSON), &lib) == nil {
			for _, pl := range lib.Playlists {
				if len(pl.Tracks) > 0 && (pl.IsPublic == nil || *pl.IsPublic) {
					pubCount++
				}
			}
		}
	}

	var liveNow *PublicLiveTrack
	if p.shareStatus && (targetID == viewerID || mutual) && s.live != nil {
		sessions, _ := s.live.ForClient(targetID)
		if len(sessions) > 0 {
			latest := sessions[0]
			for _, sess := range sessions[1:] {
				if sess.UpdatedAt > latest.UpdatedAt {
					latest = sess
				}
			}
			pub := latest.toPublic()
			liveNow = &pub
		}
	}

	return UserProfileSummary{
		ID:                   targetID,
		DisplayName:          displayName,
		Bio:                  p.bio,
		AvatarURL:            avatarURL,
		Role:                 role,
		ShareStatus:          p.shareStatus,
		FollowersVisibility:  p.followersVis,
		FollowingVisibility:  p.followingVis,
		ArtistsVisibility:    p.artistsVis,
		IsMe:                 targetID == viewerID,
		FollowersCount:       followers,
		FollowingCount:       following,
		IsFollowing:          iFollow,
		FollowsMe:            followsMe,
		IsMutual:             mutual,
		TracksUploaded:       tracksUp,
		HelpedPlays:          s.auth.GetClientHelpedCount(targetID),
		PublicPlaylistsCount: pubCount,
		LiveNow:              liveNow,
	}, true
}

func (s *Server) handleGetMyProfile(w http.ResponseWriter, r *http.Request) {
	me := s.requestClientID(r)
	sum, ok := s.buildUserSummary(me, me)
	if !ok {
		writeError(w, http.StatusNotFound, "profile not found")
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleUpdateMyProfile(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	me := s.requestClientID(r)
	var req struct {
		DisplayName         *string `json:"displayName"`
		Bio                 *string `json:"bio"`
		ShareStatus         *bool   `json:"shareStatus"`
		FollowersVisibility *string `json:"followersVisibility"`
		FollowingVisibility *string `json:"followingVisibility"`
		ArtistsVisibility   *string `json:"artistsVisibility"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	cur := s.getStoredProfile(me)
	nextName := cur.displayName
	if req.DisplayName != nil {
		nextName = clampStr(*req.DisplayName, 40)
	}
	nextBio := cur.bio
	if req.Bio != nil {
		nextBio = clampStr(*req.Bio, 180)
	}
	nextShare := cur.shareStatus
	if req.ShareStatus != nil {
		nextShare = *req.ShareStatus
	}
	nextFollVis := cur.followersVis
	if req.FollowersVisibility != nil {
		nextFollVis = normalizeVisibility(*req.FollowersVisibility)
	}
	nextFingVis := cur.followingVis
	if req.FollowingVisibility != nil {
		nextFingVis = normalizeVisibility(*req.FollowingVisibility)
	}
	nextArtVis := cur.artistsVis
	if req.ArtistsVisibility != nil {
		nextArtVis = normalizeVisibility(*req.ArtistsVisibility)
	}
	now := time.Now().UnixMilli()
	if _, err := s.store.db.Exec(`
		INSERT INTO client_profiles (client_id, display_name, bio, avatar_ext, share_status, followers_vis, following_vis, artists_vis, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(client_id) DO UPDATE SET
			display_name = excluded.display_name,
			bio = excluded.bio,
			share_status = excluded.share_status,
			followers_vis = excluded.followers_vis,
			following_vis = excluded.following_vis,
			artists_vis = excluded.artists_vis,
			updated_at = excluded.updated_at`,
		me, nextName, nextBio, cur.avatarExt, boolToInt(nextShare), nextFollVis, nextFingVis, nextArtVis, now,
	); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sum, _ := s.buildUserSummary(me, me)
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleUploadAvatar(w http.ResponseWriter, r *http.Request) {
	me := s.requestClientID(r)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "invalid multipart form")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing 'file' field")
		return
	}
	defer file.Close()

	if header.Size > 2<<20 {
		writeError(w, http.StatusBadRequest, "avatar must be under 2 MB")
		return
	}
	ext := strings.ToLower(filepath.Ext(header.Filename))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp":
	default:
		writeError(w, http.StatusBadRequest, "unsupported image format (use JPG, PNG, or WebP)")
		return
	}

	dir := s.avatarsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create avatars dir")
		return
	}
	safeID := sanitizeID(me)
	dest := filepath.Join(dir, safeID+ext)
	tmp := filepath.Join(dir, "."+safeID+ext+".tmp")

	out, err := os.Create(tmp)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save avatar")
		return
	}
	if _, err := io.Copy(out, io.LimitReader(file, (2<<20)+1)); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		writeError(w, http.StatusInternalServerError, "failed to write avatar")
		return
	}
	_ = out.Close()
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		writeError(w, http.StatusInternalServerError, "failed to finalize avatar")
		return
	}

	// Remove older extension if changed
	cur := s.getStoredProfile(me)
	if cur.avatarExt != "" && cur.avatarExt != ext {
		_ = os.Remove(filepath.Join(dir, safeID+cur.avatarExt))
	}

	now := time.Now().UnixMilli()
	_, _ = s.store.db.Exec(`
		INSERT INTO client_profiles (client_id, display_name, bio, avatar_ext, share_status, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(client_id) DO UPDATE SET
			avatar_ext = excluded.avatar_ext,
			updated_at = excluded.updated_at`,
		me, cur.displayName, cur.bio, ext, boolToInt(cur.shareStatus), now,
	)

	sum, _ := s.buildUserSummary(me, me)
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleGetAvatar(w http.ResponseWriter, r *http.Request) {
	id := sanitizeID(r.PathValue("id"))
	p := s.getStoredProfile(id)
	if p.avatarExt == "" {
		writeError(w, http.StatusNotFound, "avatar not found")
		return
	}
	full := filepath.Join(s.avatarsDir(), id+p.avatarExt)
	if _, err := os.Stat(full); err != nil {
		writeError(w, http.StatusNotFound, "avatar file missing")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	http.ServeFile(w, r, full)
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	viewer := s.requestClientID(r)
	users := make([]UserProfileSummary, 0)
	if adminSum, ok := s.buildUserSummary("admin", viewer); ok {
		users = append(users, adminSum)
	}
	for _, c := range s.auth.ListClients() {
		if !c.Enabled && c.ID != viewer {
			continue
		}
		if sum, ok := s.buildUserSummary(c.ID, viewer); ok {
			users = append(users, sum)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleGetUserProfile(w http.ResponseWriter, r *http.Request) {
	viewer := s.requestClientID(r)
	targetID := strings.TrimSpace(r.PathValue("id"))
	sum, ok := s.buildUserSummary(targetID, viewer)
	if !ok {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}

	// Gather user's public playlists
	pubPlaylists := make([]CommunityPlaylist, 0)
	kvKey := libraryKeyForClient(targetID)
	var rawJSON string
	if err := s.store.db.QueryRow(`SELECT value_json FROM library_kv WHERE key = ?`, kvKey).Scan(&rawJSON); err == nil {
		var lib LibraryState
		if json.Unmarshal([]byte(rawJSON), &lib) == nil {
			for _, pl := range lib.Playlists {
				if len(pl.Tracks) == 0 {
					continue
				}
				if targetID != viewer && pl.IsPublic != nil && !*pl.IsPublic {
					continue
				}
				cover := pl.CoverURL
				if (cover == nil || *cover == "") && pl.Tracks[0].CoverURL != nil {
					cover = pl.Tracks[0].CoverURL
				}
				pubPlaylists = append(pubPlaylists, CommunityPlaylist{
					ID:          pl.ID,
					Name:        pl.Name,
					Description: pl.Description,
					OwnerName:   sum.DisplayName,
					OwnerID:     targetID,
					IsMine:      targetID == viewer,
					CoverURL:    cover,
					SourceType:  pl.SourceType,
					TrackCount:  len(pl.Tracks),
					Tracks:      sanitizePublicTracks(pl.Tracks),
					ImportedAt:  pl.ImportedAt,
				})
			}
		}
	}

	// Gather user's recent uploaded tracks (up to 12)
	recent := make([]CommunityTrack, 0)
	for _, t := range s.store.ListTracks() {
		if t.UploadedBy != targetID {
			continue
		}
		recent = append(recent, CommunityTrack{
			ID:             t.ID,
			Title:          t.Title,
			Artist:         t.Artist,
			Album:          t.Album,
			DurationMs:     t.DurationMs,
			CoverURL:       t.CoverURL,
			StreamURL:      t.StreamURL,
			AudioQuality:   t.AudioQuality,
			BitrateKbps:    t.BitrateKbps,
			UploadedByName: sum.DisplayName,
			UploadedAt:     t.UploadedAt,
		})
		if len(recent) >= 12 {
			break
		}
	}

	canViewFollowers := canViewVisibility(sum.FollowersVisibility, sum.IsMe, sum.IsMutual)
	canViewFollowing := canViewVisibility(sum.FollowingVisibility, sum.IsMe, sum.IsMutual)
	canViewArtists := canViewVisibility(sum.ArtistsVisibility, sum.IsMe, sum.IsMutual)

	var followersList []MiniProfileRef
	if canViewFollowers {
		followersList = make([]MiniProfileRef, 0)
		var followerIDs []string
		if rows, err := s.store.db.Query(`SELECT follower_id FROM client_follows WHERE following_id = ? ORDER BY created_at DESC`, targetID); err == nil {
			for rows.Next() {
				var uid string
				if err := rows.Scan(&uid); err == nil {
					followerIDs = append(followerIDs, uid)
				}
			}
			rows.Close()
		}
		for _, uid := range followerIDs {
			followersList = append(followersList, MiniProfileRef{
				ID:          uid,
				DisplayName: s.resolveDisplayName(uid),
				AvatarURL:   s.collabAvatarURL(uid),
			})
		}
	}

	var followingList []MiniProfileRef
	if canViewFollowing {
		followingList = make([]MiniProfileRef, 0)
		var followingIDs []string
		if rows, err := s.store.db.Query(`SELECT following_id FROM client_follows WHERE follower_id = ? ORDER BY created_at DESC`, targetID); err == nil {
			for rows.Next() {
				var uid string
				if err := rows.Scan(&uid); err == nil {
					followingIDs = append(followingIDs, uid)
				}
			}
			rows.Close()
		}
		for _, uid := range followingIDs {
			followingList = append(followingList, MiniProfileRef{
				ID:          uid,
				DisplayName: s.resolveDisplayName(uid),
				AvatarURL:   s.collabAvatarURL(uid),
			})
		}
	}

	var artistsList []FollowedArtist
	if canViewArtists {
		artistsList = make([]FollowedArtist, 0)
		if rows, err := s.store.db.Query(`
			SELECT artist_id, artist_name, picture_url, created_at
			FROM client_artist_follows
			WHERE client_id = ?
			ORDER BY created_at DESC`, targetID); err == nil {
			for rows.Next() {
				var a FollowedArtist
				if err := rows.Scan(&a.ArtistID, &a.Name, &a.PictureURL, &a.FollowedAt); err == nil {
					artistsList = append(artistsList, a)
				}
			}
			rows.Close()
		}
	}

	writeJSON(w, http.StatusOK, UserProfileDetail{
		UserProfileSummary: sum,
		CanViewFollowers:   canViewFollowers,
		CanViewFollowing:   canViewFollowing,
		CanViewArtists:     canViewArtists,
		Followers:          followersList,
		Following:          followingList,
		FollowedArtists:    artistsList,
		PublicPlaylists:    pubPlaylists,
		RecentUploads:      recent,
	})
}

func (s *Server) handleFollowUser(w http.ResponseWriter, r *http.Request) {
	viewer := s.requestClientID(r)
	targetID := strings.TrimSpace(r.PathValue("id"))
	if targetID == "" || targetID == viewer {
		writeError(w, http.StatusBadRequest, "cannot follow yourself")
		return
	}
	if _, ok := s.buildUserSummary(targetID, viewer); !ok {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	now := time.Now().UnixMilli()
	alreadyFollowing := s.isFollowing(viewer, targetID)
	_, _ = s.store.db.Exec(`
		INSERT OR IGNORE INTO client_follows (follower_id, following_id, created_at)
		VALUES (?, ?, ?)`, viewer, targetID, now,
	)
	if !alreadyFollowing {
		actorName := s.resolveDisplayName(viewer)
		if s.isFollowing(targetID, viewer) {
			s.createNotification(targetID, viewer, "follow_back", viewer, actorName+" followed you back — you're now Mutual Friends!")
		} else {
			s.createNotification(targetID, viewer, "follow", viewer, actorName+" started following you")
		}
	}
	sum, _ := s.buildUserSummary(targetID, viewer)
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleUnfollowUser(w http.ResponseWriter, r *http.Request) {
	viewer := s.requestClientID(r)
	targetID := strings.TrimSpace(r.PathValue("id"))
	_, _ = s.store.db.Exec(`DELETE FROM client_follows WHERE follower_id = ? AND following_id = ?`, viewer, targetID)
	sum, ok := s.buildUserSummary(targetID, viewer)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	writeJSON(w, http.StatusOK, sum)
}
