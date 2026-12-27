package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const updateCacheTTL = 4 * time.Hour

type ghAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type ghRelease struct {
	TagName string    `json:"tag_name"`
	HTMLURL string    `json:"html_url"`
	Body    string    `json:"body"`
	Assets  []ghAsset `json:"assets"`
}

type UpdateStatus struct {
	Configured        bool   `json:"configured"`
	Repo              string `json:"repo,omitempty"`
	CurrentVersion    string `json:"currentVersion"`
	LatestVersion     string `json:"latestVersion,omitempty"`
	UpdateAvailable   bool   `json:"updateAvailable"`
	ReleaseURL        string `json:"releaseUrl,omitempty"`
	ReleaseNotes      string `json:"releaseNotes,omitempty"`
	AssetName         string `json:"assetName,omitempty"`
	AssetSize         int64  `json:"assetSize,omitempty"`
	ChecksumAvailable bool   `json:"checksumAvailable"`
	CheckedAt         int64  `json:"checkedAt"`
	Error             string `json:"error,omitempty"`
}

type UpdateManager struct {
	mu           sync.RWMutex
	repo         string
	http         *http.Client
	cachedStatus *UpdateStatus
	cachedAt     time.Time
	cachedAsset  *ghAsset
	cachedSumURL string
	onRestart    func()
}

func (m *UpdateManager) SetRestartHandler(fn func()) {
	m.mu.Lock()
	m.onRestart = fn
	m.mu.Unlock()
}

func NewUpdateManager(repo string) *UpdateManager {
	cleaned := strings.TrimSpace(repo)
	cleaned = strings.TrimPrefix(cleaned, "https://github.com/")
	cleaned = strings.TrimPrefix(cleaned, "http://github.com/")
	cleaned = strings.Trim(cleaned, "/")
	return &UpdateManager{
		repo: cleaned,
		http: &http.Client{Timeout: 60 * time.Second},
	}
}

func expectedAssetName() string {
	name := fmt.Sprintf("mazzi-server-%s-%s", runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

func parseSemver(v string) [3]int {
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V"))
	if idx := strings.IndexByte(v, '-'); idx != -1 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		if n, err := strconv.Atoi(parts[i]); err == nil {
			out[i] = n
		}
	}
	return out
}

func isNewerVersion(latest, current string) bool {
	l := parseSemver(latest)
	c := parseSemver(current)
	for i := 0; i < 3; i++ {
		if l[i] > c[i] {
			return true
		}
		if l[i] < c[i] {
			return false
		}
	}
	return false
}

func (m *UpdateManager) Check(force bool) UpdateStatus {
	if m.repo == "" {
		return UpdateStatus{
			Configured:     false,
			CurrentVersion: serverVersion,
			CheckedAt:      time.Now().UnixMilli(),
		}
	}

	m.mu.RLock()
	if !force && m.cachedStatus != nil && time.Since(m.cachedAt) < updateCacheTTL {
		st := *m.cachedStatus
		m.mu.RUnlock()
		return st
	}
	m.mu.RUnlock()

	st := UpdateStatus{
		Configured:     true,
		Repo:           m.repo,
		CurrentVersion: serverVersion,
		CheckedAt:      time.Now().UnixMilli(),
	}

	req, err := http.NewRequest("GET", fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", m.repo), nil)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "mazzi-server/"+serverVersion)

	resp, err := m.http.Do(req)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		st.Error = fmt.Sprintf("GitHub API returned HTTP %d", resp.StatusCode)
		return st
	}

	var rel ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		st.Error = err.Error()
		return st
	}

	latest := strings.TrimPrefix(strings.TrimPrefix(rel.TagName, "v"), "V")
	st.LatestVersion = latest
	st.ReleaseURL = rel.HTMLURL
	st.ReleaseNotes = rel.Body
	st.UpdateAvailable = isNewerVersion(rel.TagName, serverVersion)

	want := expectedAssetName()
	var matched *ghAsset
	var sumURL string
	for i := range rel.Assets {
		a := &rel.Assets[i]
		if a.Name == want {
			matched = a
		} else if a.Name == "checksums.txt" {
			sumURL = a.BrowserDownloadURL
		}
	}
	if matched != nil {
		st.AssetName = matched.Name
		st.AssetSize = matched.Size
	}
	st.ChecksumAvailable = sumURL != ""

	m.mu.Lock()
	m.cachedStatus = &st
	m.cachedAt = time.Now()
	m.cachedAsset = matched
	m.cachedSumURL = sumURL
	m.mu.Unlock()

	return st
}

func (m *UpdateManager) lookupExpectedSHA256(sumURL, assetName string) (string, error) {
	req, err := http.NewRequest("GET", sumURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "mazzi-server/"+serverVersion)
	resp, err := m.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("checksum download HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			name := strings.TrimPrefix(fields[1], "*")
			if name == assetName {
				return strings.ToLower(fields[0]), nil
			}
		}
	}
	return "", fmt.Errorf("checksum entry not found for %s", assetName)
}

func (m *UpdateManager) Apply() (string, error) {
	st := m.Check(true)
	if !st.Configured {
		return "", errors.New("MAZZI_GITHUB_REPO is not configured")
	}
	if st.Error != "" {
		return "", errors.New(st.Error)
	}
	if !st.UpdateAvailable {
		return "", errors.New("already running the latest version")
	}

	m.mu.RLock()
	asset := m.cachedAsset
	sumURL := m.cachedSumURL
	m.mu.RUnlock()

	if asset == nil {
		return "", fmt.Errorf("release %s does not include asset %s", st.LatestVersion, expectedAssetName())
	}

	exePath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("resolve executable path: %w", err)
	}
	exePath, err = filepath.EvalSymlinks(exePath)
	if err != nil {
		return "", fmt.Errorf("resolve symlinks: %w", err)
	}

	tmpPath := exePath + ".update.tmp"
	bakPath := exePath + ".bak"

	req, err := http.NewRequest("GET", asset.BrowserDownloadURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "mazzi-server/"+serverVersion)
	resp, err := m.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("download update: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download update HTTP %d", resp.StatusCode)
	}

	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", fmt.Errorf("create temp binary: %w", err)
	}

	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, hasher), resp.Body); err != nil {
		f.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("write update binary: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}

	if sumURL != "" {
		wantSum, err := m.lookupExpectedSHA256(sumURL, asset.Name)
		if err != nil {
			_ = os.Remove(tmpPath)
			return "", fmt.Errorf("checksum verification failed: %w", err)
		}
		gotSum := hex.EncodeToString(hasher.Sum(nil))
		if gotSum != wantSum {
			_ = os.Remove(tmpPath)
			return "", fmt.Errorf("SHA-256 mismatch (got %s, want %s)", gotSum, wantSum)
		}
	}

	_ = os.Remove(bakPath)
	if err := os.Rename(exePath, bakPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("backup current binary: %w", err)
	}
	if err := os.Rename(tmpPath, exePath); err != nil {
		_ = os.Rename(bakPath, exePath)
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("replace binary: %w", err)
	}

	log.Printf("Self-update installed v%s (%s). Triggering graceful shutdown so systemd restarts...", st.LatestVersion, asset.Name)
	m.mu.RLock()
	restartFn := m.onRestart
	m.mu.RUnlock()
	go func() {
		time.Sleep(700 * time.Millisecond)
		if restartFn != nil {
			restartFn()
			return
		}
		os.Exit(0)
	}()

	return st.LatestVersion, nil
}
