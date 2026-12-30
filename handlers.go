package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const serverVersion = "0.10.6"

type authCtxKey struct{}

type Server struct {
	store      *Store
	downloader *DownloadManager
	auth       *AuthManager
	updater    *UpdateManager
	metrics    *MetricsCollector
	taste      *TasteEngine
	live       *LiveTracker
	logs       *LogBuffer
	maxCacheGB int64
	maxAgeDays int
}

func authFromContext(r *http.Request) AuthOutcome {
	if v, ok := r.Context().Value(authCtxKey{}).(AuthOutcome); ok {
		return v
	}
	return AuthOutcome{Device: extractDeviceInfo(r)}
}

type countingResponseWriter struct {
	http.ResponseWriter
	onWrite func(int64)
}

func (cw *countingResponseWriter) Write(p []byte) (int, error) {
	n, err := cw.ResponseWriter.Write(p)
	if n > 0 && cw.onWrite != nil {
		cw.onWrite(int64(n))
	}
	return n, err
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-API-Key, Range, X-Device-Id, X-Device-Name, X-Device-OS, X-App-Version")
		w.Header().Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) checkAuth(r *http.Request) bool {
	return s.auth.ValidateRequest(r)
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := s.auth.AuthorizeRequest(r)
		if !res.OK {
			status := res.Status
			if status == 0 {
				status = http.StatusUnauthorized
			}
			msg := res.Reason
			if msg == "" {
				msg = "unauthorized: please sign in"
			}
			writeError(w, status, msg)
			return
		}
		ctx := context.WithValue(r.Context(), authCtxKey{}, res)
		next(w, r.WithContext(ctx))
	}
}

// requireStreamAuth accepts short-lived ?st= signed stream tickets, standard auth headers/cookies,
// and (temporarily, for older desktop clients) legacy ?token= strictly on /api/stream/{id}.
func (s *Server) requireStreamAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		trackID := r.PathValue("id")
		var res AuthOutcome
		if ticketRes, handled := s.auth.AuthorizeStreamTicket(r, trackID); handled {
			res = ticketRes
		} else {
			res = s.auth.AuthorizeStreamLegacyQueryToken(r)
		}
		if !res.OK {
			status := res.Status
			if status == 0 {
				status = http.StatusUnauthorized
			}
			msg := res.Reason
			if msg == "" {
				msg = "unauthorized: please sign in"
			}
			writeError(w, status, msg)
			return
		}
		ctx := context.WithValue(r.Context(), authCtxKey{}, res)
		next(w, r.WithContext(ctx))
	}
}

// requireAdmin allows only an authenticated admin session cookie or the Master Admin API Key.
// Scoped per-device client tokens (mz_...) are rejected with 403 Forbidden.
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := s.auth.AuthorizeRequest(r)
		if !res.OK {
			status := res.Status
			if status == 0 {
				status = http.StatusUnauthorized
			}
			writeError(w, status, res.Reason)
			return
		}
		if res.ClientID != "" {
			writeError(w, http.StatusForbidden, "forbidden: admin access required")
			return
		}
		ctx := context.WithValue(r.Context(), authCtxKey{}, res)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	ip := clientIPFromRequest(r)
	if allowed, retrySec := loginLimiter.Check(ip); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(retrySec))
		writeError(w, http.StatusTooManyRequests, fmt.Sprintf("too many failed login attempts; retry in %ds", retrySec))
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	token, username, err := s.auth.Login(req.Username, req.Password)
	if err != nil {
		loginLimiter.RecordFailure(ip)
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	loginLimiter.Reset(ip)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"token":    token,
		"username": username,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.Logout(extractToken(r))
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	username, apiKey := s.auth.Me()
	writeJSON(w, http.StatusOK, map[string]any{
		"username": username,
		"apiKey":   apiKey,
	})
}

func (s *Server) handleUpdateCredentials(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewUsername     string `json:"newUsername"`
		NewPassword     string `json:"newPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	username, err := s.auth.UpdateCredentials(req.CurrentPassword, req.NewUsername, req.NewPassword)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"username": username,
	})
}

func (s *Server) handleRotateAPIKey(w http.ResponseWriter, r *http.Request) {
	key, err := s.auth.RotateAPIKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"apiKey": key,
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	settings := s.store.GetSettings()
	var tools ToolStatus
	if settings.ServerDownloadsEnabled {
		tools = DetectToolsCached(r.URL.Query().Get("refresh") == "1")
	}
	tracks, playlists, bytes := s.store.Stats()
	writeJSON(w, http.StatusOK, HealthResponse{
		Status:                 "ok",
		Version:                serverVersion,
		AuthEnabled:            true,
		TrackCount:             tracks,
		PlaylistCount:          playlists,
		StorageBytes:           bytes,
		YtDlpAvailable:         tools.YtDlpAvailable,
		YtDlpCommand:           tools.YtDlpLabel,
		YtDlpVersion:           tools.YtDlpVersion,
		FFmpegAvailable:        tools.FFmpegAvailable,
		FFmpegVersion:          tools.FFmpegVersion,
		QueuedJobs:             s.downloader.QueuedCount(),
		MaxCacheGB:             s.maxCacheGB,
		MaxAgeDays:             s.maxAgeDays,
		AudioQuality:           settings.AudioQuality,
		ServerDownloadsEnabled: settings.ServerDownloadsEnabled,
	})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.GetSettings())
}

func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	var req struct {
		AudioQuality           string `json:"audioQuality"`
		ServerDownloadsEnabled *bool  `json:"serverDownloadsEnabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	saved, err := s.store.SaveSettings(req.AudioQuality, req.ServerDownloadsEnabled)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.ServerDownloadsEnabled != nil {
		InvalidateToolsCache()
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleGetLibrary(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.GetLibraryForClient(s.requestClientID(r)))
}

func (s *Server) handleSaveLibrary(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20) // 16 MB max JSON
	var lib LibraryState
	if err := json.NewDecoder(r.Body).Decode(&lib); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload: "+err.Error())
		return
	}
	if err := s.store.SaveLibraryForClient(s.requestClientID(r), lib); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save library: "+err.Error())
		return
	}
	invalidateCommunityCache()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "playlists": len(lib.Playlists), "savedTracks": len(lib.SavedTracks)})
}

func (s *Server) handleListTracks(w http.ResponseWriter, r *http.Request) {
	tracks := s.store.ListTracks()
	pinned := s.store.PinnedIDs()
	type trackItem struct {
		StoredTrack
		Pinned bool `json:"pinned"`
	}
	out := make([]trackItem, 0, len(tracks))
	for _, t := range tracks {
		_, isPinned := pinned[sanitizeID(t.ID)]
		out = append(out, trackItem{StoredTrack: t, Pinned: isPinned})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tracks": out})
}

func (s *Server) handleUploadTrack(w http.ResponseWriter, r *http.Request) {
	authRes := authFromContext(r)
	uploaderID := "admin"
	if authRes.ClientID != "" {
		uploaderID = authRes.ClientID
		if cl, ok := s.auth.GetClientByID(authRes.ClientID); ok && !cl.AllowUpload {
			writeError(w, http.StatusForbidden, "uploads disabled for your account")
			return
		}
	}

	// Enforce a hard 100 MB cap per uploaded audio track to protect VPS disk.
	const maxUploadBytes int64 = 100 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		if strings.Contains(err.Error(), "http: request body too large") {
			writeError(w, http.StatusRequestEntityTooLarge, "upload exceeds 100 MB limit")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid multipart form: "+err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing 'file' field")
		return
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	switch ext {
	case ".mp3", ".m4a", ".aac", ".flac", ".wav", ".ogg", ".opus":
	default:
		writeError(w, http.StatusBadRequest, "unsupported audio format: "+ext)
		return
	}

	rawTitle := strings.TrimSpace(r.FormValue("title"))
	if rawTitle == "" {
		rawTitle = strings.TrimSuffix(filepath.Base(header.Filename), filepath.Ext(header.Filename))
	}
	rawArtist := strings.TrimSpace(r.FormValue("artist"))
	if rawArtist == "" {
		rawArtist = "Unknown Artist"
	}
	rawAlbum := strings.TrimSpace(r.FormValue("album"))
	rawCover := strings.TrimSpace(r.FormValue("coverUrl"))
	rawISRC := strings.TrimSpace(r.FormValue("isrc"))
	rawID := strings.TrimSpace(r.FormValue("trackId"))
	if rawID == "" {
		rawID = fmt.Sprintf("up_%d", time.Now().UnixMilli())
	}
	safeID := sanitizeID(rawID)

	overwrite := strings.EqualFold(strings.TrimSpace(r.FormValue("overwrite")), "true") || strings.TrimSpace(r.FormValue("overwrite")) == "1"

	// Canonical deduplication: reuse existing file unless caller explicitly requests overwrite (fix wrong audio).
	var existingForOverwrite StoredTrack
	var hasExistingForOverwrite bool
	if existing, found := s.store.FindCanonical(safeID, rawISRC, rawArtist, rawTitle); found {
		if !overwrite {
			updated, err := s.store.AddAlias(existing.ID, safeID, rawISRC)
			if err != nil {
				updated = existing
			}
			w.Header().Set("X-Mazzi-Deduplicated", "true")
			writeJSON(w, http.StatusOK, updated)
			return
		}
		if authRes.ClientID != "" && existing.UploadedBy != authRes.ClientID {
			writeError(w, http.StatusForbidden, "only the admin or original uploader can replace this track")
			return
		}
		existingForOverwrite = existing
		hasExistingForOverwrite = true
		// Keep canonical ID stable so playlists and friends point to the fixed track.
		safeID = existing.ID
	}

	var durationMs uint64
	if d := strings.TrimSpace(r.FormValue("durationMs")); d != "" {
		if parsed, err := strconv.ParseUint(d, 10, 64); err == nil {
			durationMs = parsed
		}
	}

	fileName := fmt.Sprintf("%s [%s]%s", sanitizeFilename(rawArtist+" - "+rawTitle), safeID, ext)
	destPath := filepath.Join(s.store.TracksDir(), fileName)
	tmpPath := filepath.Join(s.store.TracksDir(), "."+fileName+".tmp")

	dst, err := os.Create(tmpPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create temp file: "+err.Error())
		return
	}
	written, err := io.Copy(dst, file)
	syncErr := dst.Sync()
	closeErr := dst.Close()
	if err != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, "failed to write audio file")
		return
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, "failed to finalize audio file")
		return
	}
	if hasExistingForOverwrite && existingForOverwrite.FileName != "" && existingForOverwrite.FileName != fileName {
		_ = os.Remove(filepath.Join(s.store.TracksDir(), existingForOverwrite.FileName))
	}

	rawQuality := strings.ToLower(strings.TrimSpace(r.FormValue("audioQuality")))
	var bitrateKbps int
	if b := strings.TrimSpace(r.FormValue("bitrateKbps")); b != "" {
		if parsed, err := strconv.Atoi(b); err == nil && parsed > 0 {
			bitrateKbps = parsed
		}
	}
	if rawQuality == "" {
		switch ext {
		case ".flac", ".wav":
			rawQuality = "max"
		case ".mp3":
			rawQuality = "max"
			if bitrateKbps == 0 {
				bitrateKbps = 320
			}
		case ".m4a", ".aac", ".opus", ".ogg":
			rawQuality = "high"
			if bitrateKbps == 0 {
				bitrateKbps = 160
			}
		}
	} else {
		preset := ResolveAudioPreset(rawQuality)
		rawQuality = preset.ID
		if bitrateKbps == 0 {
			bitrateKbps = preset.BitrateKbps
		}
	}

	track := StoredTrack{
		ID:           safeID,
		ISRC:         normalizeISRC(rawISRC),
		CanonicalKey: canonicalTrackKey(rawArtist, rawTitle),
		Title:        rawTitle,
		Artist:       rawArtist,
		Album:        rawAlbum,
		DurationMs:   durationMs,
		CoverURL:     rawCover,
		FileName:     fileName,
		Ext:          ext,
		AudioQuality: rawQuality,
		BitrateKbps:  bitrateKbps,
		SizeBytes:    written,
		UploadedAt:   time.Now().UnixMilli(),
		UploadedBy:   uploaderID,
		StreamURL:    "/api/stream/" + safeID,
	}
	if hasExistingForOverwrite {
		track.Aliases = existingForOverwrite.Aliases
		track.LastPlayedAt = existingForOverwrite.LastPlayedAt
		if track.UploadedBy == "" {
			track.UploadedBy = existingForOverwrite.UploadedBy
		}
		if track.ISRC == "" {
			track.ISRC = existingForOverwrite.ISRC
		}
	}
	if err := s.store.PutTrack(track); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save track index: "+err.Error())
		return
	}
	if authRes.ClientID != "" {
		s.auth.AddClientUpload(authRes.ClientID, written)
	}
	invalidateCommunityCache()

	writeJSON(w, http.StatusCreated, track)
}

func (s *Server) handleStreamTrack(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	track, fullPath, ok := s.store.GetTrack(id)
	if !ok {
		writeError(w, http.StatusNotFound, "track not found")
		return
	}

	f, err := os.Open(fullPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "audio file missing on disk")
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to stat audio file")
		return
	}

	// Ensure clean Content-Type so iPhone Safari streams & seeks properly.
	contentType := mime.TypeByExtension(track.Ext)
	if contentType == "" {
		switch track.Ext {
		case ".mp3":
			contentType = "audio/mpeg"
		case ".m4a", ".aac":
			contentType = "audio/mp4"
		case ".flac":
			contentType = "audio/flac"
		case ".ogg", ".opus":
			contentType = "audio/ogg"
		case ".wav":
			contentType = "audio/wav"
		default:
			contentType = "application/octet-stream"
		}
	}
	authRes := authFromContext(r)
	clientID := authRes.ClientID
	if clientID != "" {
		if cl, ok := s.auth.GetClientByID(clientID); ok && cl.MonthlyLimitBytes > 0 {
			usedMonth := s.auth.GetClientMonthlyBytes(clientID)
			if usedMonth >= cl.MonthlyLimitBytes {
				writeError(w, http.StatusTooManyRequests, "monthly bandwidth quota reached")
				return
			}
		}
	}

	s.store.TouchTrack(id)
	s.metrics.StreamStart()
	defer s.metrics.StreamEnd()
	if s.live != nil {
		s.live.Record(clientID, authRes.Device, track.ID, track.Title, track.Artist)
	}
	var clientBytes int64

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	cw := &countingResponseWriter{
		ResponseWriter: w,
		onWrite: func(n int64) {
			s.metrics.AddStreamedBytes(n)
			clientBytes += n
		},
	}
	// http.ServeContent natively handles HTTP Range (206 Partial Content) & Accept-Ranges.
	http.ServeContent(cw, r, track.FileName, info.ModTime(), f)
	if clientID != "" && clientBytes > 0 {
		s.auth.AddClientTraffic(clientID, authRes.Device.ID, clientBytes, authRes.Device.IP)
	}
}

func (s *Server) handleDeleteTrack(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	deleted, err := s.store.DeleteTrack(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "track not found")
		return
	}
	invalidateCommunityCache()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": sanitizeID(id)})
}

func (s *Server) handleEnqueueDownload(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	if !s.store.GetSettings().ServerDownloadsEnabled {
		writeError(w, http.StatusForbidden, "Server-side downloads (yt-dlp/FFmpeg) are disabled. Enable them in Panel Settings if hosting on your home PC, or use Mazzi Desktop.")
		return
	}
	var req struct {
		TrackID  string `json:"trackId"`
		Title    string `json:"title"`
		Artist   string `json:"artist"`
		Album    string `json:"album"`
		CoverURL string `json:"coverUrl"`
		Query    string `json:"query"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Query) == "" && strings.TrimSpace(req.Title) == "" {
		writeError(w, http.StatusBadRequest, "provide 'query' or 'title'")
		return
	}
	if strings.TrimSpace(req.TrackID) == "" {
		req.TrackID = fmt.Sprintf("dl_%d", time.Now().UnixMilli())
	}

	job := s.downloader.Enqueue(DownloadJob{
		TrackID:  req.TrackID,
		Title:    req.Title,
		Artist:   req.Artist,
		Album:    req.Album,
		CoverURL: req.CoverURL,
		Query:    req.Query,
	})
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleListDownloads(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"jobs": s.downloader.ListJobs()})
}

func (s *Server) handleCacheCleanup(w http.ResponseWriter, r *http.Request) {
	res := s.store.CleanupCache(s.maxCacheGB, s.maxAgeDays)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1"
	writeJSON(w, http.StatusOK, s.updater.Check(force))
}

func (s *Server) handleApplyUpdate(w http.ResponseWriter, r *http.Request) {
	ver, err := s.updater.Apply()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"updatedTo":  ver,
		"restarting": true,
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.metrics.Snapshot())
}

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	payload := map[string]any{
		"version":    serverVersion,
		"exportedAt": time.Now().UTC().Format(time.RFC3339),
		"library":    s.store.GetLibrary(),
		"tracks":     s.store.ListTracks(),
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="mazzi-backup.json"`)
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(payload)
}

func (s *Server) handleBackupDB(w http.ResponseWriter, r *http.Request) {
	tmpFile, err := os.CreateTemp("", "mazzi-backup-*.db")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to allocate temp backup file")
		return
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	_ = os.Remove(tmpPath) // VACUUM INTO requires target file not to exist yet
	defer os.Remove(tmpPath)

	escaped := strings.ReplaceAll(filepath.ToSlash(tmpPath), "'", "''")
	if _, err := s.store.db.Exec(fmt.Sprintf("VACUUM INTO '%s'", escaped)); err != nil {
		writeError(w, http.StatusInternalServerError, "sqlite backup failed: "+err.Error())
		return
	}

	f, err := os.Open(tmpPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to open backup snapshot")
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to stat backup snapshot")
		return
	}

	fileName := fmt.Sprintf("mazzi-backup-%s.db", time.Now().UTC().Format("2006-01-02"))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fileName))
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	var body struct {
		Library *LibraryState `json:"library"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid backup JSON: "+err.Error())
		return
	}
	if body.Library == nil || (body.Library.Playlists == nil && body.Library.SavedTracks == nil) {
		writeError(w, http.StatusBadRequest, "invalid backup file: missing library playlists or savedTracks")
		return
	}
	if err := s.store.SaveLibrary(*body.Library); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	invalidateCommunityCache()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"playlists":   len(body.Library.Playlists),
		"savedTracks": len(body.Library.SavedTracks),
	})
}

type EnrichedClient struct {
	ClientToken
	DevicesCount     int           `json:"devicesCount"`
	ActiveDevices    int           `json:"activeDevices"`
	MonthlyBytesUsed uint64        `json:"monthlyBytesUsed"`
	HelpedPlays      int           `json:"helpedPlays"`
	PlaysTotal       int           `json:"playsTotal"`
	DistinctIPs24h   int           `json:"distinctIps24h"`
	ConcurrentIPs    int           `json:"concurrentIps"`
	RiskLevel        string        `json:"riskLevel"` // "ok" | "warn" | "high"
	RiskReasons      []string      `json:"riskReasons,omitempty"`
	BalanceBadge     string        `json:"balanceBadge"` // "contributor" | "balanced" | "consumer" | "new"
	LiveNow          []LiveSession `json:"liveNow,omitempty"`
}

func (s *Server) buildEnrichedClient(c ClientToken) EnrichedClient {
	devices := s.auth.ListClientDevices(c.ID)
	activeDev := 0
	for _, d := range devices {
		if !d.Blocked {
			activeDev++
		}
	}
	monthly := s.auth.GetClientMonthlyBytes(c.ID)
	helped := s.auth.GetClientHelpedCount(c.ID)
	plays := s.auth.GetClientPlaysTotal(c.ID)
	ips24 := s.auth.GetClientDistinctIPs24h(c.ID)

	var live []LiveSession
	concurrent := 0
	if s.live != nil {
		live, concurrent = s.live.ForClient(c.ID)
	}

	risk := "ok"
	var reasons []string
	if concurrent >= 2 {
		risk = "high"
		reasons = append(reasons, fmt.Sprintf("%d different IPs streaming simultaneously", concurrent))
	}
	if c.MaxDevices > 0 && activeDev >= c.MaxDevices {
		if risk == "ok" {
			risk = "warn"
		}
		reasons = append(reasons, fmt.Sprintf("Device quota full (%d/%d)", activeDev, c.MaxDevices))
	}
	if ips24 >= 6 {
		if risk == "ok" {
			risk = "warn"
		}
		reasons = append(reasons, fmt.Sprintf("%d distinct IPs in 24h", ips24))
	}
	if c.MonthlyLimitBytes > 0 && float64(monthly)/float64(c.MonthlyLimitBytes) >= 0.9 {
		if risk == "ok" {
			risk = "warn"
		}
		pct := int((float64(monthly) / float64(c.MonthlyLimitBytes)) * 100)
		reasons = append(reasons, fmt.Sprintf("%d%% of monthly quota used", pct))
	}
	if c.ExpiresAt > 0 && time.Now().UnixMilli() > c.ExpiresAt {
		risk = "warn"
		reasons = append(reasons, "Token expired")
	}

	badge := "new"
	if c.TracksUploaded >= 5 || helped >= 10 {
		badge = "contributor"
	} else if c.BytesUsed > 0 {
		if c.BytesUploaded > 0 && c.BytesUploaded*5 >= c.BytesUsed {
			badge = "balanced"
		} else {
			badge = "consumer"
		}
	}

	return EnrichedClient{
		ClientToken:      c,
		DevicesCount:     len(devices),
		ActiveDevices:    activeDev,
		MonthlyBytesUsed: monthly,
		HelpedPlays:      helped,
		PlaysTotal:       plays,
		DistinctIPs24h:   ips24,
		ConcurrentIPs:    concurrent,
		RiskLevel:        risk,
		RiskReasons:      reasons,
		BalanceBadge:     badge,
		LiveNow:          live,
	}
}

func (s *Server) handleListClients(w http.ResponseWriter, r *http.Request) {
	raw := s.auth.ListClients()
	enriched := make([]EnrichedClient, 0, len(raw))
	for _, c := range raw {
		enriched = append(enriched, s.buildEnrichedClient(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{"clients": enriched})
}

func (s *Server) handleCreateClient(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	var req CreateClientOptions
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	c, err := s.auth.CreateClientWithOpts(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, s.buildEnrichedClient(c))
}

func (s *Server) handleUpdateClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	defer r.Body.Close()
	var req UpdateClientOptions
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	c, err := s.auth.UpdateClientWithOpts(id, req)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildEnrichedClient(c))
}

func (s *Server) handleRotateClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	c, err := s.auth.RotateClientToken(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildEnrichedClient(c))
}

func (s *Server) handleClientDetails(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	c, ok := s.auth.GetClientByID(id)
	if !ok {
		writeError(w, http.StatusNotFound, "client not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"client":     s.buildEnrichedClient(c),
		"devices":    s.auth.ListClientDevices(id),
		"dailyStats": s.auth.GetClientDailyStats(id, 14),
	})
}

func (s *Server) handleBlockClientDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	did := r.PathValue("did")
	defer r.Body.Close()
	var req struct {
		Blocked bool `json:"blocked"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := s.auth.SetDeviceBlocked(id, did, req.Blocked); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deviceId": did, "blocked": req.Blocked})
}

func (s *Server) handleDeleteClientDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	did := r.PathValue("did")
	deleted, err := s.auth.DeleteClientDevice(id, did)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "device not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deviceId": did})
}

func (s *Server) handleLiveRadar(w http.ResponseWriter, r *http.Request) {
	sessions := []LiveSession{}
	if s.live != nil {
		sessions = s.live.ListAll()
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
}

func (s *Server) handleDeleteClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	deleted, err := s.auth.DeleteClient(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "client not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleGetLogs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"lines": s.logs.Lines()})
}

func (s *Server) handleClearLogs(w http.ResponseWriter, r *http.Request) {
	s.logs.Clear()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleResolveTrack(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("id")
	isrc := q.Get("isrc")
	artist := q.Get("artist")
	title := q.Get("title")
	if t, found := s.store.FindCanonical(id, isrc, artist, title); found {
		if id != "" && sanitizeID(id) != t.ID {
			if updated, err := s.store.AddAlias(t.ID, id, isrc); err == nil {
				t = updated
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"found": true, "track": t})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"found": false})
}
