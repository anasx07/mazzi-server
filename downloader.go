package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ToolStatus struct {
	YtDlpAvailable  bool
	YtDlpProgram    string
	YtDlpPrefixArgs []string
	YtDlpLabel      string
	YtDlpVersion    string
	FFmpegAvailable bool
	FFmpegVersion   string
}

func probeCommand(program string, args ...string) (string, bool) {
	cmd := exec.Command(program, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", false
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return "installed", true
	}
	line := strings.TrimSpace(strings.Split(text, "\n")[0])
	return line, true
}

const toolsCacheTTL = 10 * time.Minute

var (
	toolsCacheMu  sync.RWMutex
	toolsCacheVal ToolStatus
	toolsCacheAt  time.Time
)

func InvalidateToolsCache() {
	toolsCacheMu.Lock()
	toolsCacheAt = time.Time{}
	toolsCacheMu.Unlock()
}

// DetectToolsCached returns cached yt-dlp/FFmpeg availability for up to 10 minutes
// to prevent /api/health polling from spawning subprocesses every 4 seconds.
func DetectToolsCached(force bool) ToolStatus {
	if !force {
		toolsCacheMu.RLock()
		if !toolsCacheAt.IsZero() && time.Since(toolsCacheAt) < toolsCacheTTL {
			val := toolsCacheVal
			toolsCacheMu.RUnlock()
			return val
		}
		toolsCacheMu.RUnlock()
	}
	val := DetectTools()
	toolsCacheMu.Lock()
	toolsCacheVal = val
	toolsCacheAt = time.Now()
	toolsCacheMu.Unlock()
	return val
}

func DetectTools() ToolStatus {
	st := ToolStatus{}

	type candidate struct {
		prog   string
		prefix []string
		label  string
	}
	candidates := []candidate{
		{"yt-dlp", nil, "yt-dlp"},
		{"py", []string{"-m", "yt_dlp"}, "py -m yt_dlp"},
		{"python3", []string{"-m", "yt_dlp"}, "python3 -m yt_dlp"},
		{"python", []string{"-m", "yt_dlp"}, "python -m yt_dlp"},
	}

	for _, c := range candidates {
		args := append(append([]string{}, c.prefix...), "--version")
		if ver, ok := probeCommand(c.prog, args...); ok {
			st.YtDlpAvailable = true
			st.YtDlpProgram = c.prog
			st.YtDlpPrefixArgs = c.prefix
			st.YtDlpLabel = c.label
			st.YtDlpVersion = ver
			break
		}
	}

	if ver, ok := probeCommand("ffmpeg", "-version"); ok {
		st.FFmpegAvailable = true
		parts := strings.Fields(ver)
		if len(parts) >= 3 {
			st.FFmpegVersion = parts[2]
		} else {
			st.FFmpegVersion = ver
		}
	}

	return st
}

// DownloadManager manages a bounded background yt-dlp worker queue.
type DownloadManager struct {
	mu    sync.RWMutex
	store *Store
	queue chan DownloadJob
	jobs  map[string]DownloadJob
}

func NewDownloadManager(store *Store, workers int) *DownloadManager {
	if workers < 1 {
		workers = 1
	}
	m := &DownloadManager{
		store: store,
		queue: make(chan DownloadJob, 128),
		jobs:  make(map[string]DownloadJob),
	}
	for i := 0; i < workers; i++ {
		go m.worker()
	}
	return m
}

func (m *DownloadManager) Enqueue(job DownloadJob) DownloadJob {
	job.TrackID = sanitizeID(job.TrackID)
	job.UpdatedAt = time.Now().UnixMilli()

	// Deduplicate: return immediately if canonical audio is already stored.
	if existing, ok := m.store.FindCanonical(job.TrackID, "", job.Artist, job.Title); ok {
		if job.TrackID != "" && job.TrackID != existing.ID {
			if updated, err := m.store.AddAlias(existing.ID, job.TrackID, ""); err == nil {
				existing = updated
			}
		}
		job.Status = "done"
		job.Percent = 100
		job.Message = "Already stored on server"
		job.FileName = existing.FileName
		job.StreamURL = existing.StreamURL
		m.setJob(job)
		return job
	}

	m.mu.RLock()
	prev, exists := m.jobs[job.TrackID]
	m.mu.RUnlock()
	if exists && (prev.Status == "queued" || prev.Status == "searching" || prev.Status == "downloading" || prev.Status == "processing") {
		return prev
	}

	job.Status = "queued"
	job.Percent = 0
	job.Message = "Queued for download"
	m.setJob(job)

	select {
	case m.queue <- job:
	default:
		job.Status = "error"
		job.Message = "Download queue is full"
		m.setJob(job)
	}
	return job
}

func (m *DownloadManager) ListJobs() []DownloadJob {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]DownloadJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, j)
	}
	return out
}

func (m *DownloadManager) QueuedCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, j := range m.jobs {
		if j.Status == "queued" || j.Status == "searching" || j.Status == "downloading" || j.Status == "processing" {
			n++
		}
	}
	return n
}

func (m *DownloadManager) setJob(job DownloadJob) {
	job.UpdatedAt = time.Now().UnixMilli()
	m.mu.Lock()
	m.jobs[job.TrackID] = job
	m.mu.Unlock()
}

func (m *DownloadManager) worker() {
	for job := range m.queue {
		m.runJob(job)
	}
}

func parseYtPercent(line string) (float64, bool) {
	idx := strings.Index(line, "[download]")
	if idx == -1 {
		return 0, false
	}
	rest := line[idx+len("[download]"):]
	pctIdx := strings.IndexByte(rest, '%')
	if pctIdx == -1 {
		return 0, false
	}
	raw := strings.TrimSpace(rest[:pctIdx])
	val, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, false
	}
	if val < 0 {
		val = 0
	}
	if val > 100 {
		val = 100
	}
	return val, true
}

func (m *DownloadManager) runJob(job DownloadJob) {
	tools := DetectTools()
	if !tools.YtDlpAvailable {
		job.Status = "error"
		job.Message = "yt-dlp not found on server"
		m.setJob(job)
		return
	}
	if !tools.FFmpegAvailable {
		job.Status = "error"
		job.Message = "ffmpeg not found on server"
		m.setJob(job)
		return
	}

	baseLabel := strings.TrimSpace(job.Artist + " - " + job.Title)
	if strings.Trim(baseLabel, "- ") == "" {
		baseLabel = job.Query
	}
	settings := m.store.GetSettings()
	preset := ResolveAudioPreset(settings.AudioQuality)
	ext := "." + preset.Format
	stem := fmt.Sprintf("%s [%s]", sanitizeFilename(baseLabel), job.TrackID)
	finalName := stem + ext
	finalPath := filepath.Join(m.store.TracksDir(), finalName)
	outTemplate := filepath.Join(m.store.TracksDir(), stem+".%(ext)s")

	job.Status = "searching"
	job.Percent = 0
	job.Message = "Finding best audio match..."
	m.setJob(job)

	searchTarget := strings.TrimSpace(job.Query)
	if searchTarget == "" {
		if bestURL, ok := resolveBestYouTubeURL(tools, job.Artist, job.Title, 0); ok {
			searchTarget = bestURL
		} else {
			searchTarget = fmt.Sprintf("ytsearch1:%s - %s", strings.TrimSpace(job.Artist), strings.TrimSpace(job.Title))
		}
	} else if !strings.HasPrefix(searchTarget, "http://") && !strings.HasPrefix(searchTarget, "https://") && !strings.HasPrefix(searchTarget, "ytsearch") {
		if bestURL, ok := resolveBestYouTubeURL(tools, "", searchTarget, 0); ok {
			searchTarget = bestURL
		} else {
			searchTarget = "ytsearch1:" + searchTarget
		}
	}

	audioQualityArg := fmt.Sprintf("%dK", preset.BitrateKbps)
	if preset.Format == "mp3" && preset.BitrateKbps >= 320 {
		audioQualityArg = "0"
	}

	runOnce := func(extractorArgs string) (error, string) {
		args := append([]string{}, tools.YtDlpPrefixArgs...)
		args = append(args, searchTarget)
		if extractorArgs != "" {
			args = append(args, "--extractor-args", extractorArgs)
		}
		if preset.Format == "m4a" {
			// Prefer native M4A/AAC stream (avoids slow re-encode) and move moov atom to front for instant streaming
			args = append(args,
				"-f", "bestaudio[ext=m4a]/bestaudio",
				"--postprocessor-args", "ffmpeg:-movflags +faststart",
			)
		}
		args = append(args,
			"--encoding", "utf-8",
			"--no-playlist",
			"--extract-audio",
			"--audio-format", preset.Format,
			"--audio-quality", audioQualityArg,
			"--embed-metadata",
			"--embed-thumbnail",
			"--convert-thumbnails", "jpg",
			"--newline",
			"--progress",
			"--no-warnings",
			"-o", outTemplate,
		)

		cmd := exec.Command(tools.YtDlpProgram, args...)
		cmd.Env = append(os.Environ(), "PYTHONUTF8=1", "PYTHONIOENCODING=utf-8")
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return fmt.Errorf("stdout pipe error: %v", err), ""
		}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			return fmt.Errorf("stderr pipe error: %v", err), ""
		}

		if err := cmd.Start(); err != nil {
			return fmt.Errorf("failed to start yt-dlp: %v", err), ""
		}

		var stderrLine string
		var wg sync.WaitGroup
		wg.Add(2)

		go func() {
			defer wg.Done()
			sc := bufio.NewScanner(stdout)
			for sc.Scan() {
				line := sc.Text()
				if pct, ok := parseYtPercent(line); ok {
					job.Status = "downloading"
					job.Percent = pct
					job.Message = fmt.Sprintf("Downloading %.0f%%", pct)
					m.setJob(job)
				} else if strings.Contains(line, "[ExtractAudio]") || strings.Contains(line, "[Metadata]") || strings.Contains(line, "[EmbedThumbnail]") {
					job.Status = "processing"
					job.Percent = 99
					job.Message = fmt.Sprintf("Converting to %s...", preset.Label)
					m.setJob(job)
				}
			}
		}()

		go func() {
			defer wg.Done()
			sc := bufio.NewScanner(stderr)
			for sc.Scan() {
				t := strings.TrimSpace(sc.Text())
				if t != "" {
					stderrLine = t
				}
			}
		}()

		err = cmd.Wait()
		wg.Wait()
		return err, stderrLine
	}

	waitErr, lastErr := runOnce("")
	if waitErr != nil && strings.Contains(strings.ToLower(lastErr), "page needs to be reloaded") {
		job.Status = "searching"
		job.Percent = 0
		job.Message = "Retrying with alternate YouTube client..."
		m.setJob(job)
		waitErr, lastErr = runOnce("youtube:player_client=tv,web_embedded,android")
	}

	// Dummy wg already waited inside runOnce; keep remaining error handling intact.
	var wg sync.WaitGroup
	wg.Wait()

	if waitErr != nil {
		job.Status = "error"
		if lastErr != "" {
			job.Message = lastErr
		} else {
			job.Message = waitErr.Error()
		}
		m.setJob(job)
		return
	}

	info, err := os.Stat(finalPath)
	if err != nil {
		job.Status = "error"
		job.Message = fmt.Sprintf("Output %s file not found after download", strings.ToUpper(preset.Format))
		m.setJob(job)
		return
	}

	title := strings.TrimSpace(job.Title)
	if title == "" {
		title = strings.TrimSpace(job.Query)
	}
	artist := strings.TrimSpace(job.Artist)
	if artist == "" {
		artist = "Unknown Artist"
	}

	stored := StoredTrack{
		ID:           job.TrackID,
		Title:        title,
		Artist:       artist,
		Album:        strings.TrimSpace(job.Album),
		CoverURL:     strings.TrimSpace(job.CoverURL),
		FileName:     finalName,
		Ext:          ext,
		AudioQuality: preset.ID,
		BitrateKbps:  preset.BitrateKbps,
		SizeBytes:    info.Size(),
		UploadedAt:   time.Now().UnixMilli(),
		StreamURL:    "/api/stream/" + job.TrackID,
	}
	if err := m.store.PutTrack(stored); err != nil {
		job.Status = "error"
		job.Message = fmt.Sprintf("Failed to index track: %v", err)
		m.setJob(job)
		return
	}

	job.Status = "done"
	job.Percent = 100
	job.Message = fmt.Sprintf("Saved %s", preset.Label)
	job.FileName = finalName
	job.StreamURL = stored.StreamURL
	m.setJob(job)
}
