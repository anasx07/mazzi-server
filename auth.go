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

// AuthManager handles persistent admin credentials, API key auth, and sessions.
type AuthManager struct {
	mu       sync.RWMutex
	filePath string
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

func NewAuthManager(dataDir, envUser, envPass, envAPIKey string) (*AuthManager, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "auth.json")
	m := &AuthManager{
		filePath: path,
		sessions: make(map[string]sessionEntry),
	}

	if raw, err := os.ReadFile(path); err == nil {
		var d AuthData
		if err := json.Unmarshal(raw, &d); err == nil && d.Username != "" && d.PasswordHash != "" {
			if d.APIKey == "" && strings.TrimSpace(envAPIKey) != "" {
				d.APIKey = strings.TrimSpace(envAPIKey)
			}
			m.data = d
			_ = m.saveLocked()
			return m, nil
		}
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
	m.data = AuthData{
		Username:     user,
		PasswordSalt: salt,
		PasswordHash: hashPassword(pass, salt),
		APIKey:       apiKey,
		UpdatedAt:    time.Now().UnixMilli(),
	}
	if err := m.saveLocked(); err != nil {
		return nil, err
	}

	if generated {
		log.Printf("========================================")
		log.Printf("Initial Admin Login Created (saved in %s):", path)
		log.Printf("  Username: %s", user)
		log.Printf("  Password: %s", pass)
		log.Printf("========================================")
	}
	return m, nil
}

func (m *AuthManager) saveLocked() error {
	raw, err := json.MarshalIndent(m.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.filePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.filePath)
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

	u := strings.TrimSpace(newUsername)
	if u != "" {
		if len(u) < 3 {
			return "", errors.New("username must be at least 3 characters")
		}
		m.data.Username = u
	}

	if newPassword != "" {
		if len(newPassword) < 6 {
			return "", errors.New("new password must be at least 6 characters")
		}
		salt := randomHex(16)
		m.data.PasswordSalt = salt
		m.data.PasswordHash = hashPassword(newPassword, salt)
	}

	m.data.UpdatedAt = time.Now().UnixMilli()
	if err := m.saveLocked(); err != nil {
		return "", err
	}
	return m.data.Username, nil
}

func (m *AuthManager) RotateAPIKey() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data.APIKey = randomHex(24)
	m.data.UpdatedAt = time.Now().UnixMilli()
	if err := m.saveLocked(); err != nil {
		return "", err
	}
	return m.data.APIKey, nil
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
	c := ClientToken{
		ID:        "cl_" + randomHex(6),
		Name:      trimmed,
		Token:     "mz_" + randomHex(20),
		Enabled:   true,
		CreatedAt: time.Now().UnixMilli(),
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data.Clients = append(m.data.Clients, c)
	m.data.UpdatedAt = time.Now().UnixMilli()
	if err := m.saveLocked(); err != nil {
		return ClientToken{}, err
	}
	log.Printf("client created: %s (%s)", c.Name, c.ID)
	return c, nil
}

func (m *AuthManager) UpdateClient(id string, name *string, enabled *bool) (ClientToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.data.Clients {
		if m.data.Clients[i].ID == id {
			if name != nil {
				trimmed := strings.TrimSpace(*name)
				if trimmed != "" {
					if len(trimmed) > 48 {
						trimmed = trimmed[:48]
					}
					m.data.Clients[i].Name = trimmed
				}
			}
			if enabled != nil {
				m.data.Clients[i].Enabled = *enabled
			}
			m.data.UpdatedAt = time.Now().UnixMilli()
			if err := m.saveLocked(); err != nil {
				return ClientToken{}, err
			}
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
			m.data.Clients = append(m.data.Clients[:i], m.data.Clients[i+1:]...)
			m.data.UpdatedAt = time.Now().UnixMilli()
			if err := m.saveLocked(); err != nil {
				return false, err
			}
			log.Printf("client deleted: %s (%s)", name, id)
			return true, nil
		}
	}
	return false, nil
}

func (m *AuthManager) TouchClient(id string) {
	now := time.Now().UnixMilli()
	m.mu.Lock()
	for i := range m.data.Clients {
		if m.data.Clients[i].ID == id {
			if now-m.data.Clients[i].LastUsedAt >= 30_000 {
				m.data.Clients[i].LastUsedAt = now
				_ = m.saveLocked()
			}
			break
		}
	}
	m.mu.Unlock()
}

func (m *AuthManager) AddClientBytes(id string, n int64) {
	if id == "" || n <= 0 {
		return
	}
	m.mu.Lock()
	for i := range m.data.Clients {
		if m.data.Clients[i].ID == id {
			m.data.Clients[i].BytesUsed += uint64(n)
			m.data.Clients[i].LastUsedAt = time.Now().UnixMilli()
			_ = m.saveLocked()
			break
		}
	}
	m.mu.Unlock()
}
