package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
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
)

type ClientToken struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Token      string `json:"token"`
	Enabled    bool   `json:"enabled"`
	BytesUsed  uint64 `json:"bytesUsed"`
	LastUsedAt int64  `json:"lastUsedAt,omitempty"`
	CreatedAt  int64  `json:"createdAt"`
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

// AuthManager handles SQLite-backed admin credentials, scoped client tokens, and sessions.
type AuthManager struct {
	mu       sync.RWMutex
	db       *sql.DB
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

func NewAuthManager(dataDir string, db *sql.DB, envUser, envPass, envAPIKey string) (*AuthManager, error) {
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
		SELECT id, name, token, enabled, bytes_used, last_used_at, created_at
		FROM clients ORDER BY created_at ASC`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var c ClientToken
		var enabledInt int
		if err := rows.Scan(&c.ID, &c.Name, &c.Token, &enabledInt, &c.BytesUsed, &c.LastUsedAt, &c.CreatedAt); err != nil {
			return err
		}
		c.Enabled = enabledInt != 0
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
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		if t := strings.TrimSpace(auth[7:]); t != "" {
			return t
		}
	}
	if t := strings.TrimSpace(r.Header.Get("X-API-Key")); t != "" {
		return t
	}
	if t := strings.TrimSpace(r.URL.Query().Get("token")); t != "" {
		return t
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
}

func (m *AuthManager) ValidateRequest(r *http.Request) bool {
	ok, _ := m.ValidateRequestClient(r)
	return ok
}

// ValidateRequestClient returns (authorized, clientID). clientID is non-empty when
// the request authenticated using a per-device client token rather than the master key/cookie.
func (m *AuthManager) ValidateRequestClient(r *http.Request) (bool, string) {
	tok := extractToken(r)
	if tok == "" {
		return false, ""
	}

	m.mu.RLock()
	apiKey := m.data.APIKey
	sess, hasSess := m.sessions[tok]
	var matchedClientID string
	var matchedClientEnabled bool
	for _, c := range m.data.Clients {
		if len(tok) == len(c.Token) && subtle.ConstantTimeCompare([]byte(tok), []byte(c.Token)) == 1 {
			matchedClientID = c.ID
			matchedClientEnabled = c.Enabled
			break
		}
	}
	m.mu.RUnlock()

	if apiKey != "" && len(tok) == len(apiKey) && subtle.ConstantTimeCompare([]byte(tok), []byte(apiKey)) == 1 {
		return true, ""
	}
	if matchedClientID != "" {
		if !matchedClientEnabled {
			return false, ""
		}
		m.TouchClient(matchedClientID)
		return true, matchedClientID
	}
	if hasSess {
		if time.Now().Before(sess.expiresAt) {
			return true, ""
		}
		m.mu.Lock()
		delete(m.sessions, tok)
		m.mu.Unlock()
	}
	return false, ""
}

func (m *AuthManager) ListClients() []ClientToken {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ClientToken, len(m.data.Clients))
	copy(out, m.data.Clients)
	return out
}

func (m *AuthManager) CreateClient(name string) (ClientToken, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ClientToken{}, errors.New("client name is required")
	}
	if len(trimmed) > 48 {
		trimmed = trimmed[:48]
	}
	now := time.Now().UnixMilli()
	c := ClientToken{
		ID:        "cl_" + randomHex(6),
		Name:      trimmed,
		Token:     "mz_" + randomHex(20),
		Enabled:   true,
		CreatedAt: now,
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.db.Exec(`
		INSERT INTO clients (id, name, token, enabled, bytes_used, last_used_at, created_at)
		VALUES (?, ?, ?, 1, 0, 0, ?)`, c.ID, c.Name, c.Token, now,
	); err != nil {
		return ClientToken{}, err
	}
	m.data.Clients = append(m.data.Clients, c)
	log.Printf("client created: %s (%s)", c.Name, c.ID)
	return c, nil
}

func (m *AuthManager) UpdateClient(id string, name *string, enabled *bool) (ClientToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.data.Clients {
		if m.data.Clients[i].ID == id {
			nextName := m.data.Clients[i].Name
			if name != nil {
				if trimmed := strings.TrimSpace(*name); trimmed != "" {
					if len(trimmed) > 48 {
						trimmed = trimmed[:48]
					}
					nextName = trimmed
				}
			}
			nextEnabled := m.data.Clients[i].Enabled
			if enabled != nil {
				nextEnabled = *enabled
			}
			if _, err := m.db.Exec(`UPDATE clients SET name = ?, enabled = ? WHERE id = ?`, nextName, boolToInt(nextEnabled), id); err != nil {
				return ClientToken{}, err
			}
			m.data.Clients[i].Name = nextName
			m.data.Clients[i].Enabled = nextEnabled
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

func (m *AuthManager) AddClientBytes(id string, n int64) {
	if id == "" || n <= 0 {
		return
	}
	now := time.Now().UnixMilli()
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.data.Clients {
		if m.data.Clients[i].ID == id {
			m.data.Clients[i].BytesUsed += uint64(n)
			m.data.Clients[i].LastUsedAt = now
			_, _ = m.db.Exec(`UPDATE clients SET bytes_used = ?, last_used_at = ? WHERE id = ?`, m.data.Clients[i].BytesUsed, now, id)
			break
		}
	}
}
