package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookieName = "mazzi_session"
	sessionTTL        = 30 * 24 * time.Hour // 30 days
	hashRounds        = 12000
	defaultMaxDevices = 3
)

type ClientToken struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Role              string `json:"role"`
	Note              string `json:"note,omitempty"`
	Token             string `json:"token"`
	Enabled           bool   `json:"enabled"`
	MaxDevices        int    `json:"maxDevices"`
	MonthlyLimitBytes uint64 `json:"monthlyLimitBytes"`
	ExpiresAt         int64  `json:"expiresAt,omitempty"`
	AllowUpload       bool   `json:"allowUpload"`
	BytesUsed         uint64 `json:"bytesUsed"`
	BytesUploaded     uint64 `json:"bytesUploaded"`
	TracksUploaded    int    `json:"tracksUploaded"`
	LastUsedAt        int64  `json:"lastUsedAt,omitempty"`
	CreatedAt         int64  `json:"createdAt"`
}

type ClientDevice struct {
	ClientID    string `json:"clientId"`
	DeviceID    string `json:"deviceId"`
	DeviceName  string `json:"deviceName"`
	DeviceOS    string `json:"deviceOs"`
	AppVersion  string `json:"appVersion"`
	FirstSeenAt int64  `json:"firstSeenAt"`
	LastSeenAt  int64  `json:"lastSeenAt"`
	LastIP      string `json:"lastIp"`
	BytesUsed   uint64 `json:"bytesUsed"`
	Blocked     bool   `json:"blocked"`
}

type ClientDailyStat struct {
	Day       string `json:"day"`
	BytesDown uint64 `json:"bytesDown"`
	BytesUp   uint64 `json:"bytesUp"`
	Plays     int    `json:"plays"`
	Uploads   int    `json:"uploads"`
}

type DeviceInfo struct {
	ID      string
	Name    string
	OS      string
	Version string
	IP      string
}

type AuthOutcome struct {
	OK       bool
	Status   int
	Reason   string
	ClientID string
	Device   DeviceInfo
}

type AuthData struct {
	Username     string        `json:"username"`
	PasswordSalt string        `json:"passwordSalt"`
	PasswordHash string        `json:"passwordHash"`
	APIKey       string        `json:"apiKey"`
	Clients      []ClientToken `json:"clients,omitempty"`
	UpdatedAt    int64         `json:"updatedAt"`
}

type sessionEntry struct {
	username  string
	expiresAt time.Time
}

// AuthManager handles SQLite-backed admin credentials, scoped client tokens, devices, quotas, and sessions.
type AuthManager struct {
	mu       sync.RWMutex
	db       *MazziDB
	data     AuthData
	sessions map[string]sessionEntry
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func hashPassword(password, salt string) string {
	h := sha256.Sum256([]byte(salt + ":" + password))
	for i := 0; i < hashRounds; i++ {
		next := make([]byte, len(h)+len(salt))
		copy(next, h[:])
		copy(next[len(h):], salt)
		h = sha256.Sum256(next)
	}
	return hex.EncodeToString(h[:])
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func clampStr(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) > max {
		return s[:max]
	}
	return s
}

func normalizeRole(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "family":
		return "family"
	case "vip":
		return "vip"
	case "guest":
		return "guest"
	default:
		return "friend"
	}
}

func todayYMD() string {
	return time.Now().UTC().Format("2006-01-02")
}

func monthPrefix() string {
	return time.Now().UTC().Format("2006-01") + "%"
}

func inferOSFromUA(ua string) string {
	low := strings.ToLower(ua)
	switch {
	case strings.Contains(low, "iphone"):
		return "iOS (iPhone)"
	case strings.Contains(low, "ipad"):
		return "iPadOS"
	case strings.Contains(low, "android"):
		return "Android"
	case strings.Contains(low, "windows"):
		return "Windows"
	case strings.Contains(low, "mac os") || strings.Contains(low, "macintosh"):
		return "macOS"
	case strings.Contains(low, "linux"):
		return "Linux"
	case strings.Contains(low, "appletv") || strings.Contains(low, "smarttv"):
		return "TV"
	default:
		return "Unknown"
	}
}

func extractDeviceInfo(r *http.Request) DeviceInfo {
	ip := clientIPFromRequest(r)
	ua := r.Header.Get("User-Agent")

	devID := strings.TrimSpace(r.Header.Get("X-Device-Id"))
	if devID == "" {
		devID = strings.TrimSpace(r.URL.Query().Get("did"))
	}
	if devID != "" {
		devID = sanitizeID(devID)
	} else {
		// Stable legacy bucket per User-Agent so older clients/scripts are still visible.
		sum := sha256.Sum256([]byte("legacy|" + ua))
		devID = "leg_" + hex.EncodeToString(sum[:6])
	}

	name := clampStr(r.Header.Get("X-Device-Name"), 64)
	if name == "" && strings.HasPrefix(devID, "leg_") {
		name = "Web / Legacy Client"
	}

	devOS := clampStr(r.Header.Get("X-Device-OS"), 40)
	if devOS == "" {
		devOS = inferOSFromUA(ua)
	}

	ver := clampStr(r.Header.Get("X-App-Version"), 24)

	return DeviceInfo{
		ID:      devID,
		Name:    name,
		OS:      devOS,
		Version: ver,
		IP:      ip,
	}
}

func NewAuthManager(dataDir string, db *MazziDB, envUser, envPass, envAPIKey string) (*AuthManager, error) {
	m := &AuthManager{
		db:       db,
		sessions: make(map[string]sessionEntry),
	}

	// One-time migration from legacy auth.json if admin_auth table is empty.
	var count int
	_ = db.QueryRow(`SELECT COUNT(*) FROM admin_auth WHERE id = 1`).Scan(&count)
	if count == 0 {
		legacyPath := filepath.Join(dataDir, "auth.json")
		if raw, err := os.ReadFile(legacyPath); err == nil {
			var d AuthData
			if err := json.Unmarshal(raw, &d); err == nil && d.Username != "" && d.PasswordHash != "" {
				if d.APIKey == "" && strings.TrimSpace(envAPIKey) != "" {
					d.APIKey = strings.TrimSpace(envAPIKey)
				}
				if _, err := db.Exec(`
					INSERT OR REPLACE INTO admin_auth (id, username, password_salt, password_hash, api_key, updated_at)
					VALUES (1, ?, ?, ?, ?, ?)`,
					d.Username, d.PasswordSalt, d.PasswordHash, d.APIKey, d.UpdatedAt,
				); err != nil {
					return nil, err
				}
				for _, c := range d.Clients {
					_, _ = db.Exec(`
						INSERT OR IGNORE INTO clients (id, name, token, enabled, bytes_used, last_used_at, created_at)
						VALUES (?, ?, ?, ?, ?, ?, ?)`,
						c.ID, c.Name, c.Token, boolToInt(c.Enabled), c.BytesUsed, c.LastUsedAt, c.CreatedAt,
					)
				}
				log.Printf("sqlite migration: imported auth.json (admin + %d clients)", len(d.Clients))
				count = 1
			}
		}
	}

	if count > 0 {
		if err := m.loadFromDB(); err != nil {
			return nil, err
		}
		return m, nil
	}

	// First run: seed admin account from env vars or secure random password.
	user := strings.TrimSpace(envUser)
	if user == "" {
		user = "admin"
	}
	pass := strings.TrimSpace(envPass)
	generated := false
	if pass == "" {
		pass = randomHex(8)
		generated = true
	}
	apiKey := strings.TrimSpace(envAPIKey)
	if apiKey == "" {
		apiKey = randomHex(24)
	}
	salt := randomHex(16)
	now := time.Now().UnixMilli()
	m.data = AuthData{
		Username:     user,
		PasswordSalt: salt,
		PasswordHash: hashPassword(pass, salt),
		APIKey:       apiKey,
		UpdatedAt:    now,
	}
	if _, err := db.Exec(`
		INSERT INTO admin_auth (id, username, password_salt, password_hash, api_key, updated_at)
		VALUES (1, ?, ?, ?, ?, ?)`,
		m.data.Username, m.data.PasswordSalt, m.data.PasswordHash, m.data.APIKey, now,
	); err != nil {
		return nil, err
	}

	if generated {
		log.Printf("========================================")
		log.Printf("Initial Admin Login Created (saved in mazzi.db):")
		log.Printf("  Username: %s", user)
		log.Printf("  Password: %s", pass)
		log.Printf("========================================")
	}
	return m, nil
}

func (m *AuthManager) loadFromDB() error {
	var d AuthData
	if err := m.db.QueryRow(`
		SELECT username, password_salt, password_hash, api_key, updated_at
		FROM admin_auth WHERE id = 1`).Scan(
		&d.Username, &d.PasswordSalt, &d.PasswordHash, &d.APIKey, &d.UpdatedAt,
	); err != nil {
		return err
	}

	rows, err := m.db.Query(`
		SELECT id, name, role, note, token, enabled, max_devices, monthly_limit_bytes, expires_at, allow_upload,
		       bytes_used, bytes_uploaded, tracks_uploaded, last_used_at, created_at
		FROM clients ORDER BY created_at ASC`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var c ClientToken
		var enabledInt, allowUploadInt int
		if err := rows.Scan(
			&c.ID, &c.Name, &c.Role, &c.Note, &c.Token, &enabledInt,
			&c.MaxDevices, &c.MonthlyLimitBytes, &c.ExpiresAt, &allowUploadInt,
			&c.BytesUsed, &c.BytesUploaded, &c.TracksUploaded, &c.LastUsedAt, &c.CreatedAt,
		); err != nil {
			return err
		}
		c.Enabled = enabledInt != 0
		c.AllowUpload = allowUploadInt != 0
		if c.Role == "" {
			c.Role = "friend"
		}
		d.Clients = append(d.Clients, c)
	}
	m.data = d
	return rows.Err()
}

func (m *AuthManager) verifyPasswordLocked(password string) bool {
	got := hashPassword(password, m.data.PasswordSalt)
	return subtle.ConstantTimeCompare([]byte(got), []byte(m.data.PasswordHash)) == 1
}

func (m *AuthManager) Login(username, password string) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	userOK := subtle.ConstantTimeCompare([]byte(strings.TrimSpace(username)), []byte(m.data.Username)) == 1
	passOK := m.verifyPasswordLocked(password)
	if !userOK || !passOK {
		return "", "", errors.New("invalid username or password")
	}

	token := randomHex(32)
	m.sessions[token] = sessionEntry{
		username:  m.data.Username,
		expiresAt: time.Now().Add(sessionTTL),
	}
	return token, m.data.Username, nil
}

func (m *AuthManager) Logout(token string) {
	if token == "" {
		return
	}
	m.mu.Lock()
	delete(m.sessions, token)
	m.mu.Unlock()
}

func (m *AuthManager) UpdateCredentials(currentPassword, newUsername, newPassword string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.verifyPasswordLocked(currentPassword) {
		return "", errors.New("current password is incorrect")
	}

	u := m.data.Username
	if trimmed := strings.TrimSpace(newUsername); trimmed != "" {
		if len(trimmed) < 3 {
			return "", errors.New("username must be at least 3 characters")
		}
		u = trimmed
	}

	salt := m.data.PasswordSalt
	hash := m.data.PasswordHash
	if newPassword != "" {
		if len(newPassword) < 6 {
			return "", errors.New("new password must be at least 6 characters")
		}
		salt = randomHex(16)
		hash = hashPassword(newPassword, salt)
	}

	now := time.Now().UnixMilli()
	if _, err := m.db.Exec(`
		UPDATE admin_auth SET username = ?, password_salt = ?, password_hash = ?, updated_at = ?
		WHERE id = 1`, u, salt, hash, now,
	); err != nil {
		return "", err
	}
	m.data.Username = u
	m.data.PasswordSalt = salt
	m.data.PasswordHash = hash
	m.data.UpdatedAt = now
	return u, nil
}

func (m *AuthManager) RotateAPIKey() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := randomHex(24)
	now := time.Now().UnixMilli()
	if _, err := m.db.Exec(`UPDATE admin_auth SET api_key = ?, updated_at = ? WHERE id = 1`, next, now); err != nil {
		return "", err
	}
	m.data.APIKey = next
	m.data.UpdatedAt = now
	return next, nil
}

func (m *AuthManager) Me() (username, apiKey string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.data.Username, m.data.APIKey
}

func extractToken(r *http.Request) string {
	return extractTokenWithQuery(r, false)
}

func extractTokenWithQuery(r *http.Request, allowQueryToken bool) string {
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		if t := strings.TrimSpace(auth[7:]); t != "" {
			return t
		}
	}
	if t := strings.TrimSpace(r.Header.Get("X-API-Key")); t != "" {
		return t
	}
	if allowQueryToken {
		if t := strings.TrimSpace(r.URL.Query().Get("token")); t != "" {
			return t
		}
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
}

func (m *AuthManager) ValidateRequest(r *http.Request) bool {
	return m.AuthorizeRequest(r).OK
}

func (m *AuthManager) ValidateRequestClient(r *http.Request) (bool, string) {
	res := m.AuthorizeRequest(r)
	return res.OK, res.ClientID
}

// AuthorizeRequest validates the token, checks enabled/expiry, and upserts/enforces the persistent device ID.
func (m *AuthManager) AuthorizeRequest(r *http.Request) AuthOutcome {
	return m.authorizeWithToken(r, extractToken(r))
}

// AuthorizeStreamLegacyQueryToken validates legacy ?token= query strings strictly for /api/stream/{id}.
func (m *AuthManager) AuthorizeStreamLegacyQueryToken(r *http.Request) AuthOutcome {
	return m.authorizeWithToken(r, extractTokenWithQuery(r, true))
}

func (m *AuthManager) authorizeWithToken(r *http.Request, tok string) AuthOutcome {
	dev := extractDeviceInfo(r)
	if tok == "" {
		return AuthOutcome{OK: false, Status: http.StatusUnauthorized, Reason: "unauthorized: please sign in", Device: dev}
	}

	m.mu.RLock()
	apiKey := m.data.APIKey
	sess, hasSess := m.sessions[tok]
	var matched *ClientToken
	for i := range m.data.Clients {
		c := m.data.Clients[i]
		if len(tok) == len(c.Token) && subtle.ConstantTimeCompare([]byte(tok), []byte(c.Token)) == 1 {
			cp := c
			matched = &cp
			break
		}
	}
	m.mu.RUnlock()

	if apiKey != "" && len(tok) == len(apiKey) && subtle.ConstantTimeCompare([]byte(tok), []byte(apiKey)) == 1 {
		return AuthOutcome{OK: true, ClientID: "", Device: dev}
	}

	if matched != nil {
		if !matched.Enabled {
			return AuthOutcome{OK: false, Status: http.StatusForbidden, Reason: "account disabled by admin", Device: dev}
		}
		if matched.ExpiresAt > 0 && time.Now().UnixMilli() > matched.ExpiresAt {
			return AuthOutcome{OK: false, Status: http.StatusForbidden, Reason: "token expired — ask admin to renew", Device: dev}
		}
		if ok, reason := m.UpsertDeviceAndCheck(matched.ID, dev, matched.MaxDevices); !ok {
			return AuthOutcome{OK: false, Status: http.StatusForbidden, Reason: reason, Device: dev}
		}
		m.TouchClient(matched.ID)
		return AuthOutcome{OK: true, ClientID: matched.ID, Device: dev}
	}

	if hasSess {
		if time.Now().Before(sess.expiresAt) {
			return AuthOutcome{OK: true, ClientID: "", Device: dev}
		}
		m.mu.Lock()
		delete(m.sessions, tok)
		m.mu.Unlock()
	}
	return AuthOutcome{OK: false, Status: http.StatusUnauthorized, Reason: "unauthorized: please sign in", Device: dev}
}

func (m *AuthManager) GetClientByID(id string) (ClientToken, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, c := range m.data.Clients {
		if c.ID == id {
			return c, true
		}
	}
	return ClientToken{}, false
}

func (m *AuthManager) ListClients() []ClientToken {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ClientToken, len(m.data.Clients))
	copy(out, m.data.Clients)
	return out
}

type CreateClientOptions struct {
	Name              string `json:"name"`
	Role              string `json:"role"`
	Note              string `json:"note"`
	MaxDevices        *int   `json:"maxDevices"`
	MonthlyLimitBytes uint64 `json:"monthlyLimitBytes"`
	ExpiresAt         int64  `json:"expiresAt"`
	AllowUpload       *bool  `json:"allowUpload"`
}

func (m *AuthManager) CreateClientWithOpts(opts CreateClientOptions) (ClientToken, error) {
	trimmed := clampStr(opts.Name, 48)
	if trimmed == "" {
		return ClientToken{}, errors.New("client name is required")
	}
	maxDev := defaultMaxDevices
	if opts.MaxDevices != nil && *opts.MaxDevices >= 0 {
		maxDev = *opts.MaxDevices
	}
	allowUpload := true
	if opts.AllowUpload != nil {
		allowUpload = *opts.AllowUpload
	}
	now := time.Now().UnixMilli()
	c := ClientToken{
		ID:                "cl_" + randomHex(6),
		Name:              trimmed,
		Role:              normalizeRole(opts.Role),
		Note:              clampStr(opts.Note, 160),
		Token:             "mz_" + randomHex(20),
		Enabled:           true,
		MaxDevices:        maxDev,
		MonthlyLimitBytes: opts.MonthlyLimitBytes,
		ExpiresAt:         opts.ExpiresAt,
		AllowUpload:       allowUpload,
		CreatedAt:         now,
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.db.Exec(`
		INSERT INTO clients
		(id, name, role, note, token, enabled, max_devices, monthly_limit_bytes, expires_at, allow_upload, bytes_used, bytes_uploaded, tracks_uploaded, last_used_at, created_at)
		VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?, ?, 0, 0, 0, 0, ?)`,
		c.ID, c.Name, c.Role, c.Note, c.Token, c.MaxDevices, c.MonthlyLimitBytes, c.ExpiresAt, boolToInt(c.AllowUpload), now,
	); err != nil {
		return ClientToken{}, err
	}
	m.data.Clients = append(m.data.Clients, c)
	log.Printf("client created: %s (%s, role=%s, maxDevices=%d)", c.Name, c.ID, c.Role, c.MaxDevices)
	return c, nil
}

type UpdateClientOptions struct {
	Name              *string `json:"name"`
	Role              *string `json:"role"`
	Note              *string `json:"note"`
	Enabled           *bool   `json:"enabled"`
	MaxDevices        *int    `json:"maxDevices"`
	MonthlyLimitBytes *uint64 `json:"monthlyLimitBytes"`
	ExpiresAt         *int64  `json:"expiresAt"`
	AllowUpload       *bool   `json:"allowUpload"`
}

func (m *AuthManager) UpdateClientWithOpts(id string, opts UpdateClientOptions) (ClientToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.data.Clients {
		if m.data.Clients[i].ID == id {
			c := m.data.Clients[i]
			if opts.Name != nil {
				if trimmed := clampStr(*opts.Name, 48); trimmed != "" {
					c.Name = trimmed
				}
			}
			if opts.Role != nil {
				c.Role = normalizeRole(*opts.Role)
			}
			if opts.Note != nil {
				c.Note = clampStr(*opts.Note, 160)
			}
			if opts.Enabled != nil {
				c.Enabled = *opts.Enabled
			}
			if opts.MaxDevices != nil && *opts.MaxDevices >= 0 {
				c.MaxDevices = *opts.MaxDevices
			}
			if opts.MonthlyLimitBytes != nil {
				c.MonthlyLimitBytes = *opts.MonthlyLimitBytes
			}
			if opts.ExpiresAt != nil {
				c.ExpiresAt = *opts.ExpiresAt
			}
			if opts.AllowUpload != nil {
				c.AllowUpload = *opts.AllowUpload
			}
			if _, err := m.db.Exec(`
				UPDATE clients
				SET name = ?, role = ?, note = ?, enabled = ?, max_devices = ?, monthly_limit_bytes = ?, expires_at = ?, allow_upload = ?
				WHERE id = ?`,
				c.Name, c.Role, c.Note, boolToInt(c.Enabled), c.MaxDevices, c.MonthlyLimitBytes, c.ExpiresAt, boolToInt(c.AllowUpload), id,
			); err != nil {
				return ClientToken{}, err
			}
			m.data.Clients[i] = c
			return c, nil
		}
	}
	return ClientToken{}, errors.New("client not found")
}

func (m *AuthManager) RotateClientToken(id string) (ClientToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.data.Clients {
		if m.data.Clients[i].ID == id {
			nextToken := "mz_" + randomHex(20)
			if _, err := m.db.Exec(`UPDATE clients SET token = ? WHERE id = ?`, nextToken, id); err != nil {
				return ClientToken{}, err
			}
			m.data.Clients[i].Token = nextToken
			log.Printf("client token rotated: %s (%s)", m.data.Clients[i].Name, id)
			return m.data.Clients[i], nil
		}
	}
	return ClientToken{}, errors.New("client not found")
}

func (m *AuthManager) DeleteClient(id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.data.Clients {
		if m.data.Clients[i].ID == id {
			name := m.data.Clients[i].Name
			if _, err := m.db.Exec(`DELETE FROM clients WHERE id = ?`, id); err != nil {
				return false, err
			}
			m.data.Clients = append(m.data.Clients[:i], m.data.Clients[i+1:]...)
			log.Printf("client deleted: %s (%s)", name, id)
			return true, nil
		}
	}
	return false, nil
}

// UpsertDeviceAndCheck registers/updates a persistent device ID and enforces block & max-device quota.
func (m *AuthManager) UpsertDeviceAndCheck(clientID string, dev DeviceInfo, maxDevices int) (bool, string) {
	now := time.Now().UnixMilli()
	var blockedInt int
	var lastSeen int64
	var lastIP, lastName, lastOS, lastVer string

	err := m.db.QueryRow(`
		SELECT blocked, last_seen_at, last_ip, device_name, device_os, app_version
		FROM client_devices WHERE client_id = ? AND device_id = ?`,
		clientID, dev.ID,
	).Scan(&blockedInt, &lastSeen, &lastIP, &lastName, &lastOS, &lastVer)

	if err == nil {
		if blockedInt != 0 {
			return false, "device blocked by admin"
		}
		// Preserve existing real metadata when <audio> stream requests omit X-Device-* headers.
		nextName := dev.Name
		if nextName == "" || (strings.HasPrefix(nextName, "Device dev_") && lastName != "" && !strings.HasPrefix(lastName, "Device dev_")) {
			nextName = lastName
		}
		nextOS := dev.OS
		if nextOS == "" || (nextOS == "Unknown" && lastOS != "" && lastOS != "Unknown") {
			nextOS = lastOS
		}
		nextVer := dev.Version
		if nextVer == "" {
			nextVer = lastVer
		}
		// Throttle DB writes to once per 30s unless metadata/IP changed.
		if now-lastSeen >= 30_000 || lastIP != dev.IP || lastName != nextName || lastOS != nextOS || lastVer != nextVer {
			_, _ = m.db.Exec(`
				UPDATE client_devices
				SET device_name = ?, device_os = ?, app_version = ?, last_seen_at = ?, last_ip = ?
				WHERE client_id = ? AND device_id = ?`,
				nextName, nextOS, nextVer, now, dev.IP, clientID, dev.ID,
			)
		}
		return true, ""
	}

	// New device: enforce maxDevices quota if > 0 (ignore legacy auto-bucket only? No, count real + legacy so unknown scripts cannot bypass quota).
	if maxDevices > 0 {
		var activeCount int
		_ = m.db.QueryRow(`SELECT COUNT(*) FROM client_devices WHERE client_id = ? AND blocked = 0`, clientID).Scan(&activeCount)
		if activeCount >= maxDevices {
			return false, fmt.Sprintf("device limit reached (%d/%d) — ask admin to remove an old device", activeCount, maxDevices)
		}
	}

	_, _ = m.db.Exec(`
		INSERT OR IGNORE INTO client_devices
		(client_id, device_id, device_name, device_os, app_version, first_seen_at, last_seen_at, last_ip, bytes_used, blocked)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
		clientID, dev.ID, dev.Name, dev.OS, dev.Version, now, now, dev.IP,
	)
	log.Printf("new device registered for %s: %s (%s, ip=%s)", clientID, dev.Name, dev.OS, dev.IP)
	return true, ""
}

func (m *AuthManager) ListClientDevices(clientID string) []ClientDevice {
	rows, err := m.db.Query(`
		SELECT client_id, device_id, device_name, device_os, app_version, first_seen_at, last_seen_at, last_ip, bytes_used, blocked
		FROM client_devices
		WHERE client_id = ?
		ORDER BY last_seen_at DESC`, clientID)
	if err != nil {
		return []ClientDevice{}
	}
	defer rows.Close()

	out := make([]ClientDevice, 0)
	for rows.Next() {
		var d ClientDevice
		var blockedInt int
		if err := rows.Scan(&d.ClientID, &d.DeviceID, &d.DeviceName, &d.DeviceOS, &d.AppVersion, &d.FirstSeenAt, &d.LastSeenAt, &d.LastIP, &d.BytesUsed, &blockedInt); err != nil {
			continue
		}
		d.Blocked = blockedInt != 0
		out = append(out, d)
	}
	return out
}

func (m *AuthManager) SetDeviceBlocked(clientID, deviceID string, blocked bool) error {
	res, err := m.db.Exec(`UPDATE client_devices SET blocked = ? WHERE client_id = ? AND device_id = ?`, boolToInt(blocked), clientID, deviceID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("device not found")
	}
	return nil
}

func (m *AuthManager) DeleteClientDevice(clientID, deviceID string) (bool, error) {
	res, err := m.db.Exec(`DELETE FROM client_devices WHERE client_id = ? AND device_id = ?`, clientID, deviceID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (m *AuthManager) TouchClient(id string) {
	now := time.Now().UnixMilli()
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.data.Clients {
		if m.data.Clients[i].ID == id {
			if now-m.data.Clients[i].LastUsedAt >= 30_000 {
				m.data.Clients[i].LastUsedAt = now
				_, _ = m.db.Exec(`UPDATE clients SET last_used_at = ? WHERE id = ?`, now, id)
			}
			break
		}
	}
}

func (m *AuthManager) AddClientTraffic(clientID, deviceID string, bytesDown int64, ip string) {
	if clientID == "" || bytesDown <= 0 {
		return
	}
	now := time.Now().UnixMilli()
	day := todayYMD()

	m.mu.Lock()
	for i := range m.data.Clients {
		if m.data.Clients[i].ID == clientID {
			m.data.Clients[i].BytesUsed += uint64(bytesDown)
			m.data.Clients[i].LastUsedAt = now
			_, _ = m.db.Exec(`UPDATE clients SET bytes_used = ?, last_used_at = ? WHERE id = ?`, m.data.Clients[i].BytesUsed, now, clientID)
			break
		}
	}
	m.mu.Unlock()

	if deviceID != "" {
		_, _ = m.db.Exec(`
			UPDATE client_devices
			SET bytes_used = bytes_used + ?, last_seen_at = ?, last_ip = ?
			WHERE client_id = ? AND device_id = ?`,
			bytesDown, now, ip, clientID, deviceID,
		)
	}
	_, _ = m.db.Exec(`
		INSERT INTO client_daily_stats (client_id, day_ymd, bytes_down, bytes_up, plays, uploads)
		VALUES (?, ?, ?, 0, 0, 0)
		ON CONFLICT(client_id, day_ymd) DO UPDATE SET bytes_down = bytes_down + excluded.bytes_down`,
		clientID, day, bytesDown,
	)
}

func (m *AuthManager) AddClientUpload(clientID string, bytesUp int64) {
	if clientID == "" || bytesUp < 0 {
		return
	}
	now := time.Now().UnixMilli()
	day := todayYMD()

	m.mu.Lock()
	for i := range m.data.Clients {
		if m.data.Clients[i].ID == clientID {
			m.data.Clients[i].BytesUploaded += uint64(bytesUp)
			m.data.Clients[i].TracksUploaded++
			m.data.Clients[i].LastUsedAt = now
			_, _ = m.db.Exec(`
				UPDATE clients SET bytes_uploaded = ?, tracks_uploaded = ?, last_used_at = ? WHERE id = ?`,
				m.data.Clients[i].BytesUploaded, m.data.Clients[i].TracksUploaded, now, clientID,
			)
			break
		}
	}
	m.mu.Unlock()

	_, _ = m.db.Exec(`
		INSERT INTO client_daily_stats (client_id, day_ymd, bytes_down, bytes_up, plays, uploads)
		VALUES (?, ?, 0, ?, 0, 1)
		ON CONFLICT(client_id, day_ymd) DO UPDATE SET
			bytes_up = bytes_up + excluded.bytes_up,
			uploads = uploads + 1`,
		clientID, day, bytesUp,
	)
}

func (m *AuthManager) AddClientPlay(clientID string) {
	if clientID == "" || clientID == "admin" {
		return
	}
	day := todayYMD()
	_, _ = m.db.Exec(`
		INSERT INTO client_daily_stats (client_id, day_ymd, bytes_down, bytes_up, plays, uploads)
		VALUES (?, ?, 0, 0, 1, 0)
		ON CONFLICT(client_id, day_ymd) DO UPDATE SET plays = plays + 1`,
		clientID, day,
	)
}

func (m *AuthManager) GetClientMonthlyBytes(clientID string) uint64 {
	var total uint64
	_ = m.db.QueryRow(`
		SELECT COALESCE(SUM(bytes_down), 0)
		FROM client_daily_stats
		WHERE client_id = ? AND day_ymd LIKE ?`,
		clientID, monthPrefix(),
	).Scan(&total)
	return total
}

func (m *AuthManager) GetClientPlaysTotal(clientID string) int {
	var total int
	_ = m.db.QueryRow(`SELECT COALESCE(SUM(plays), 0) FROM client_daily_stats WHERE client_id = ?`, clientID).Scan(&total)
	return total
}

func (m *AuthManager) GetClientDailyStats(clientID string, days int) []ClientDailyStat {
	if days <= 0 || days > 90 {
		days = 14
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	rows, err := m.db.Query(`
		SELECT day_ymd, bytes_down, bytes_up, plays, uploads
		FROM client_daily_stats
		WHERE client_id = ? AND day_ymd >= ?
		ORDER BY day_ymd ASC`, clientID, cutoff)
	if err != nil {
		return []ClientDailyStat{}
	}
	defer rows.Close()
	out := make([]ClientDailyStat, 0)
	for rows.Next() {
		var st ClientDailyStat
		if err := rows.Scan(&st.Day, &st.BytesDown, &st.BytesUp, &st.Plays, &st.Uploads); err != nil {
			continue
		}
		out = append(out, st)
	}
	return out
}

func (m *AuthManager) GetClientHelpedCount(clientID string) int {
	var helped int
	_ = m.db.QueryRow(`
		SELECT COUNT(*)
		FROM taste_events e
		JOIN tracks t ON t.id = e.track_id
		WHERE t.uploaded_by = ? AND e.client_id != ? AND e.event_type IN ('play', 'complete')`,
		clientID, clientID,
	).Scan(&helped)
	return helped
}

func (m *AuthManager) GetClientDistinctIPs24h(clientID string) int {
	cutoff := time.Now().Add(-24 * time.Hour).UnixMilli()
	var n int
	_ = m.db.QueryRow(`
		SELECT COUNT(DISTINCT last_ip)
		FROM client_devices
		WHERE client_id = ? AND last_seen_at >= ? AND last_ip != ''`,
		clientID, cutoff,
	).Scan(&n)
	return n
}
