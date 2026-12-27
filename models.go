package main

import "strings"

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
	IsPublic       *bool           `json:"isPublic,omitempty"`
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
	AudioQuality string   `json:"audioQuality,omitempty"` // "low" | "medium" | "high" | "max"
	BitrateKbps  int      `json:"bitrateKbps,omitempty"`
	SizeBytes    int64    `json:"sizeBytes"`
	UploadedAt   int64    `json:"uploadedAt"`
	UploadedBy   string   `json:"uploadedBy,omitempty"`
	LastPlayedAt int64    `json:"lastPlayedAt,omitempty"`
	StreamURL    string   `json:"streamUrl"`
}

// ServerSettings holds configurable server-wide options stored in SQLite.
type ServerSettings struct {
	AudioQuality           string `json:"audioQuality"`           // "low" | "medium" | "high" | "max"
	Format                 string `json:"format"`                 // "m4a" | "mp3"
	BitrateKbps            int    `json:"bitrateKbps"`            // 96 | 128 | 160 | 320
	ServerDownloadsEnabled bool   `json:"serverDownloadsEnabled"` // disabled by default for VPS/datacenter hosts
}

// AudioPreset describes a supported audio transcoding quality profile.
type AudioPreset struct {
	ID          string
	Format      string
	BitrateKbps int
	Label       string
}

func ResolveAudioPreset(raw string) AudioPreset {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "low":
		return AudioPreset{ID: "low", Format: "m4a", BitrateKbps: 96, Label: "M4A (AAC 96 kbps)"}
	case "medium", "med":
		return AudioPreset{ID: "medium", Format: "m4a", BitrateKbps: 128, Label: "M4A (AAC 128 kbps)"}
	case "max":
		return AudioPreset{ID: "max", Format: "mp3", BitrateKbps: 320, Label: "MP3 (320 kbps)"}
	case "high", "":
		return AudioPreset{ID: "high", Format: "m4a", BitrateKbps: 160, Label: "M4A (AAC 160 kbps)"}
	default:
		return AudioPreset{ID: "high", Format: "m4a", BitrateKbps: 160, Label: "M4A (AAC 160 kbps)"}
	}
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
	AudioQuality           string `json:"audioQuality"`
	ServerDownloadsEnabled bool   `json:"serverDownloadsEnabled"`
}
