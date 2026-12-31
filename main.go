package main

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

//go:embed web/*
var embeddedWeb embed.FS

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	logBuf := NewLogBuffer(os.Stderr)
	log.SetOutput(logBuf)

	port := getEnv("PORT", "8787")
	dataDir := getEnv("MAZZI_DATA_DIR", "./data")
	apiKey := os.Getenv("MAZZI_API_KEY")
	adminUser := os.Getenv("MAZZI_ADMIN_USER")
	adminPass := os.Getenv("MAZZI_ADMIN_PASS")
	githubRepo := os.Getenv("MAZZI_GITHUB_REPO")
	workers := 1
	if raw := os.Getenv("MAZZI_DOWNLOAD_WORKERS"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 4 {
			workers = n
		}
	}
	var maxCacheGB int64 = 35
	if raw := os.Getenv("MAZZI_MAX_CACHE_GB"); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n >= 0 {
			maxCacheGB = n
		}
	}
	maxAgeDays := 0
	if raw := os.Getenv("MAZZI_MAX_AGE_DAYS"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			maxAgeDays = n
		}
	}

	db, err := OpenDatabase(dataDir)
	if err != nil {
		log.Fatalf("failed to initialize sqlite database: %v", err)
	}
	defer db.Close()

	auth, err := NewAuthManager(dataDir, db, adminUser, adminPass, apiKey)
	if err != nil {
		log.Fatalf("failed to initialize auth: %v", err)
	}
	store, err := NewStore(dataDir, db)
	if err != nil {
		log.Fatalf("failed to initialize store: %v", err)
	}
	if n, freed := store.CleanupTempFiles(); n > 0 {
		log.Printf("startup cleanup: removed %d stale .tmp upload files (%d bytes)", n, freed)
	}
	downloader := NewDownloadManager(store, workers)
	updater := NewUpdateManager(githubRepo)
	metrics := NewMetricsCollector(dataDir)
	taste := NewTasteEngine(db)
	live := NewLiveTracker()
	srv := &Server{
		store:      store,
		downloader: downloader,
		auth:       auth,
		updater:    updater,
		metrics:    metrics,
		taste:      taste,
		live:       live,
		logs:       logBuf,
		maxCacheGB: maxCacheGB,
		maxAgeDays: maxAgeDays,
	}

	// Background warm-up & 6h refresh for unified Morocco Top 15 chart.
	srv.StartMoroccoChartWarmer()
	// Background warm-up & 6h refresh for New Releases in Morocco (seed artists + charts + playlists).
	srv.StartMoroccoReleasesWarmer()
	// Background 6h release radar for followed artists.
	srv.StartArtistReleaseRadar()

	// Background LRU / TTL cache janitor (protects Liked Songs & Playlists).
	if maxCacheGB > 0 || maxAgeDays > 0 {
		go func() {
			time.Sleep(30 * time.Second)
			for {
				res := store.CleanupCache(maxCacheGB, maxAgeDays)
				if res.RemovedCount > 0 {
					log.Printf("cache cleanup: removed %d unpinned tracks, freed %d bytes (%d remaining)", res.RemovedCount, res.FreedBytes, res.RemainingBytes)
				}
				time.Sleep(6 * time.Hour)
			}
		}()
	}

	mux := http.NewServeMux()

	// Public health & auth endpoints.
	mux.HandleFunc("GET /api/health", srv.handleHealth)
	mux.HandleFunc("POST /api/auth/login", srv.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", srv.handleLogout)

	// Admin-only auth management endpoints (Master API Key or Admin session cookie).
	mux.HandleFunc("GET /api/auth/me", srv.requireAdmin(srv.handleMe))
	mux.HandleFunc("PUT /api/auth/credentials", srv.requireAdmin(srv.handleUpdateCredentials))
	mux.HandleFunc("POST /api/auth/rotate-api-key", srv.requireAdmin(srv.handleRotateAPIKey))

	// Client + Admin media & sync endpoints (scoped mz_... tokens allowed).
	mux.HandleFunc("GET /api/library", srv.requireAuth(srv.handleGetLibrary))
	mux.HandleFunc("PUT /api/library", srv.requireAuth(srv.handleSaveLibrary))
	mux.HandleFunc("GET /api/settings", srv.requireAuth(srv.handleGetSettings))
	mux.HandleFunc("PUT /api/settings", srv.requireAdmin(srv.handleSaveSettings))
	mux.HandleFunc("GET /api/tracks", srv.requireAuth(srv.handleListTracks))
	mux.HandleFunc("GET /api/tracks/resolve", srv.requireAuth(srv.handleResolveTrack))
	mux.HandleFunc("POST /api/tracks/upload", srv.requireAuth(srv.handleUploadTrack))
	mux.HandleFunc("POST /api/stream-ticket/{id}", srv.requireAuth(srv.handleCreateStreamTicket))
	mux.HandleFunc("GET /api/stream/{id}", srv.requireStreamAuth(srv.handleStreamTrack))
	mux.HandleFunc("POST /api/taste/event", srv.requireAuth(srv.handleTasteEvent))
	mux.HandleFunc("GET /api/taste/recent", srv.requireAuth(srv.handleTasteRecent))
	mux.HandleFunc("GET /api/taste/for-you", srv.requireAuth(srv.handleTasteForYou))
	mux.HandleFunc("GET /api/radio", srv.requireAuth(srv.handleRadio))
	mux.HandleFunc("GET /api/charts/morocco", srv.requireAuth(srv.handleMoroccoChart))
	mux.HandleFunc("GET /api/charts/morocco/releases", srv.requireAuth(srv.handleMoroccoReleases))
	mux.HandleFunc("GET /api/me/stats", srv.requireAuth(srv.handleMyStats))
	mux.HandleFunc("GET /api/me/notifications", srv.requireAuth(srv.handleGetNotifications))
	mux.HandleFunc("POST /api/me/notifications/read", srv.requireAuth(srv.handleMarkNotificationsRead))
	mux.HandleFunc("GET /api/me/artists", srv.requireAuth(srv.handleListFollowedArtists))
	mux.HandleFunc("POST /api/artists/{id}/follow", srv.requireAuth(srv.handleFollowArtist))
	mux.HandleFunc("DELETE /api/artists/{id}/follow", srv.requireAuth(srv.handleUnfollowArtist))
	mux.HandleFunc("GET /api/me/profile", srv.requireAuth(srv.handleGetMyProfile))
	mux.HandleFunc("PUT /api/me/profile", srv.requireAuth(srv.handleUpdateMyProfile))
	mux.HandleFunc("POST /api/me/presence", srv.requireAuth(srv.handleUpdatePresence))
	mux.HandleFunc("POST /api/me/avatar", srv.requireAuth(srv.handleUploadAvatar))
	mux.HandleFunc("GET /api/avatars/{id}", srv.handleGetAvatar)
	mux.HandleFunc("GET /api/users", srv.requireAuth(srv.handleListUsers))
	mux.HandleFunc("GET /api/users/{id}", srv.requireAuth(srv.handleGetUserProfile))
	mux.HandleFunc("POST /api/users/{id}/follow", srv.requireAuth(srv.handleFollowUser))
	mux.HandleFunc("DELETE /api/users/{id}/follow", srv.requireAuth(srv.handleUnfollowUser))
	mux.HandleFunc("GET /api/collab", srv.requireAuth(srv.handleListCollabPlaylists))
	mux.HandleFunc("POST /api/collab", srv.requireAuth(srv.handleCreateCollabPlaylist))
	mux.HandleFunc("GET /api/collab/{id}", srv.requireAuth(srv.handleGetCollabPlaylist))
	mux.HandleFunc("PATCH /api/collab/{id}", srv.requireAuth(srv.handleUpdateCollabPlaylist))
	mux.HandleFunc("DELETE /api/collab/{id}", srv.requireAuth(srv.handleDeleteCollabPlaylist))
	mux.HandleFunc("POST /api/collab/{id}/members", srv.requireAuth(srv.handleAddCollabMember))
	mux.HandleFunc("DELETE /api/collab/{id}/members/{uid}", srv.requireAuth(srv.handleRemoveCollabMember))
	mux.HandleFunc("POST /api/collab/{id}/tracks", srv.requireAuth(srv.handleAddCollabTrack))
	mux.HandleFunc("DELETE /api/collab/{id}/tracks/{trackId}", srv.requireAuth(srv.handleRemoveCollabTrack))
	mux.HandleFunc("GET /api/community/feed", srv.requireAuth(srv.handleCommunityFeed))
	mux.HandleFunc("POST /api/playlists/{ownerId}/{playlistId}/like", srv.requireAuth(srv.handleTogglePlaylistLike))

	// Admin-only management, downloads, logs, metrics, backup & updater endpoints.
	mux.HandleFunc("DELETE /api/tracks/{id}", srv.requireAdmin(srv.handleDeleteTrack))
	mux.HandleFunc("POST /api/tracks/bulk-delete", srv.requireAdmin(srv.handleBulkDeleteTracks))
	mux.HandleFunc("GET /api/admin/playlists", srv.requireAdmin(srv.handleAdminListPlaylists))
	mux.HandleFunc("POST /api/admin/playlists", srv.requireAdmin(srv.handleAdminCreatePlaylist))
	mux.HandleFunc("PATCH /api/admin/playlists/{ownerId}/{playlistId}", srv.requireAdmin(srv.handleAdminUpdatePlaylist))
	mux.HandleFunc("DELETE /api/admin/playlists/{ownerId}/{playlistId}", srv.requireAdmin(srv.handleAdminDeletePlaylist))
	mux.HandleFunc("POST /api/download", srv.requireAdmin(srv.handleEnqueueDownload))
	mux.HandleFunc("GET /api/downloads", srv.requireAdmin(srv.handleListDownloads))
	mux.HandleFunc("POST /api/cache/cleanup", srv.requireAdmin(srv.handleCacheCleanup))
	mux.HandleFunc("GET /api/update/check", srv.requireAdmin(srv.handleCheckUpdate))
	mux.HandleFunc("POST /api/update/apply", srv.requireAdmin(srv.handleApplyUpdate))
	mux.HandleFunc("GET /api/metrics", srv.requireAdmin(srv.handleMetrics))
	mux.HandleFunc("GET /api/backup", srv.requireAdmin(srv.handleBackup))
	mux.HandleFunc("GET /api/backup/db", srv.requireAdmin(srv.handleBackupDB))
	mux.HandleFunc("POST /api/backup/restore", srv.requireAdmin(srv.handleRestoreBackup))
	mux.HandleFunc("GET /api/clients", srv.requireAdmin(srv.handleListClients))
	mux.HandleFunc("GET /api/clients/live", srv.requireAdmin(srv.handleLiveRadar))
	mux.HandleFunc("POST /api/clients", srv.requireAdmin(srv.handleCreateClient))
	mux.HandleFunc("PATCH /api/clients/{id}", srv.requireAdmin(srv.handleUpdateClient))
	mux.HandleFunc("POST /api/clients/{id}/rotate", srv.requireAdmin(srv.handleRotateClient))
	mux.HandleFunc("GET /api/clients/{id}/details", srv.requireAdmin(srv.handleClientDetails))
	mux.HandleFunc("POST /api/clients/{id}/devices/{did}/block", srv.requireAdmin(srv.handleBlockClientDevice))
	mux.HandleFunc("DELETE /api/clients/{id}/devices/{did}", srv.requireAdmin(srv.handleDeleteClientDevice))
	mux.HandleFunc("DELETE /api/clients/{id}", srv.requireAdmin(srv.handleDeleteClient))
	mux.HandleFunc("GET /api/logs", srv.requireAdmin(srv.handleGetLogs))
	mux.HandleFunc("DELETE /api/logs", srv.requireAdmin(srv.handleClearLogs))
	mux.HandleFunc("GET /api/admin/morocco/artists", srv.requireAdmin(srv.handleAdminGetMoroccoArtists))
	mux.HandleFunc("POST /api/admin/morocco/artists", srv.requireAdmin(srv.handleAdminAddMoroccoArtist))
	mux.HandleFunc("DELETE /api/admin/morocco/artists/{id}", srv.requireAdmin(srv.handleAdminDeleteMoroccoArtist))
	mux.HandleFunc("POST /api/admin/morocco/releases/refresh", srv.requireAdmin(srv.handleAdminRefreshMoroccoReleases))
	mux.HandleFunc("GET /api/admin/deezer/artists", srv.requireAdmin(srv.handleAdminSearchDeezerArtists))

	// Embedded Web UI served from the same binary & port.
	webFS, err := fs.Sub(embeddedWeb, "web")
	if err != nil {
		log.Fatalf("failed to mount embedded web UI: %v", err)
	}
	mux.Handle("/", http.FileServer(http.FS(webFS)))

	addr := ":" + port
	tools := DetectTools()
	log.Printf("Mazzi Server v%s listening on http://localhost%s", serverVersion, addr)
	log.Printf("Data directory: %s | Auth enabled: true | Workers: %d | MaxCacheGB: %d | MaxAgeDays: %d", dataDir, workers, maxCacheGB, maxAgeDays)
	log.Printf("yt-dlp: %v (%s) | ffmpeg: %v (%s)", tools.YtDlpAvailable, tools.YtDlpVersion, tools.FFmpegAvailable, tools.FFmpegVersion)

	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.withCORS(mux),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	shutdownCh := make(chan string, 1)
	updater.SetRestartHandler(func() {
		select {
		case shutdownCh <- "self-update":
		default:
		}
	})

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	serverErrCh := make(chan error, 1)
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrCh <- err
		}
	}()

	select {
	case sig := <-sigCh:
		log.Printf("received signal %s, shutting down gracefully...", sig)
	case reason := <-shutdownCh:
		log.Printf("shutdown requested (%s), shutting down gracefully...", reason)
	case err := <-serverErrCh:
		log.Fatalf("server stopped: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(ctx); err != nil {
		log.Printf("graceful HTTP shutdown error: %v", err)
	}

	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		log.Printf("SQLite WAL checkpoint warning: %v", err)
	} else {
		log.Printf("SQLite WAL checkpoint complete")
	}
	log.Printf("Mazzi Server exited cleanly")
}
