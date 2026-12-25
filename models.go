package main

// TrackMetadata mirrors Mazzi Desktop's TrackMetadata JSON schema (camelCase).
type TrackMetadata struct {
	ID             string  `json:"id"`
	Title          string  `json:"title"`
	Artist         string  `json:"artist"`
	Album          string  `json:"album"`
	DurationMs     uint64  `json:"durationMs"`
	CoverURL       *string `json:"coverUrl"`
	LocalCoverPath *string `json:"localCoverPath"`
	LocalAudioPath *string `json:"localAudioPath"`
	ReleaseDate    *string `json:"releaseDate"`
	SpotifyURL     *string `json:"spotifyUrl"`
	IsLiked        bool    `json:"isLiked"`
	AddedAt        uint64  `json:"addedAt"`
}

// PlaylistMetadata mirrors Mazzi Desktop's PlaylistMetadata JSON schema.
type PlaylistMetadata struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	Owner          string          `json:"owner"`
	CoverURL       *string         `json:"coverUrl"`
	LocalCoverPath *string         `json:"localCoverPath"`
	SpotifyURL     *string         `json:"spotifyUrl"`
	SourceType     string          `json:"sourceType"`
	Tracks         []TrackMetadata `json:"tracks"`
	ImportedAt     uint64          `json:"importedAt"`
}

// LibraryState mirrors Mazzi Desktop's LibraryState JSON schema.
type LibraryState struct {
	Playlists   []PlaylistMetadata `json:"playlists"`
	SavedTracks []TrackMetadata    `json:"savedTracks"`
}

// StoredTrack represents an audio file saved on the server.
type StoredTrack struct {
	ID           string   `json:"id"`
	ISRC         string   `json:"isrc,omitempty"`
	CanonicalKey string   `json:"canonicalKey,omitempty"`
	Aliases      []string `json:"aliases,omitempty"`
	Title        string   `json:"title"`
	Artist       string   `json:"artist"`
	Album        string   `json:"album"`
	DurationMs   uint64   `json:"durationMs"`
	CoverURL     string   `json:"coverUrl,omitempty"`
	FileName     string   `json:"fileName"`
	Ext          string   `json:"ext"`
	SizeBytes    int64    `json:"sizeBytes"`
	UploadedAt   int64    `json:"uploadedAt"`
	LastPlayedAt int64    `json:"lastPlayedAt,omitempty"`
	StreamURL    string   `json:"streamUrl"`
}

// CleanupResult reports what an LRU/TTL cache cleanup removed.
type CleanupResult struct {
	RemovedCount   int   `json:"removedCount"`
	FreedBytes     int64 `json:"freedBytes"`
	RemainingBytes int64 `json:"remainingBytes"`
	PinnedCount    int   `json:"pinnedCount"`
}

// DownloadJob tracks a server-side yt-dlp download request.
type DownloadJob struct {
	TrackID   string  `json:"trackId"`
	Title     string  `json:"title"`
	Artist    string  `json:"artist"`
	Album     string  `json:"album"`
	CoverURL  string  `json:"coverUrl,omitempty"`
	Query     string  `json:"query,omitempty"`
	Status    string  `json:"status"` // "queued" | "searching" | "downloading" | "processing" | "done" | "error"
	Percent   float64 `json:"percent"`
	Message   string  `json:"message"`
	FileName  string  `json:"fileName,omitempty"`
	StreamURL string  `json:"streamUrl,omitempty"`
	UpdatedAt int64   `json:"updatedAt"`
}

// HealthResponse is returned by GET /api/health.
type HealthResponse struct {
	Status          string `json:"status"`
	Version         string `json:"version"`
	AuthEnabled     bool   `json:"authEnabled"`
	TrackCount      int    `json:"trackCount"`
	PlaylistCount   int    `json:"playlistCount"`
	StorageBytes    int64  `json:"storageBytes"`
	YtDlpAvailable  bool   `json:"ytDlpAvailable"`
	YtDlpCommand    string `json:"ytDlpCommand,omitempty"`
	YtDlpVersion    string `json:"ytDlpVersion,omitempty"`
	FFmpegAvailable bool   `json:"ffmpegAvailable"`
	FFmpegVersion   string `json:"ffmpegVersion,omitempty"`
	QueuedJobs      int    `json:"queuedJobs"`
	MaxCacheGB      int64  `json:"maxCacheGb"`
	MaxAgeDays      int    `json:"maxAgeDays"`
}
