package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	streamTicketQueryParam = "st"
	streamTicketTTL        = 10 * time.Minute
)

func deriveStreamTicketKey(apiKey string) []byte {
	sum := sha256.Sum256([]byte("mazzi-stream-ticket-v1:" + apiKey))
	return sum[:]
}

func computeStreamTicketMAC(key []byte, trackID, clientID, deviceID string, expUnix int64) []byte {
	mac := hmac.New(sha256.New, key)
	// Length-free newline separation; trackID/clientID/deviceID never contain newlines.
	payload := fmt.Sprintf("%s\n%s\n%s\n%d", trackID, clientID, deviceID, expUnix)
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}

// SignStreamTicket mints a short-lived, track- and device-scoped HMAC token for <audio> playback.
// Format: <expUnixSec>.<base64url(clientID)>.<base64url(hmac)>
func (m *AuthManager) SignStreamTicket(trackID, clientID, deviceID string, ttl time.Duration) (string, int64) {
	if ttl <= 0 {
		ttl = streamTicketTTL
	}
	m.mu.RLock()
	apiKey := m.data.APIKey
	m.mu.RUnlock()
	if apiKey == "" {
		return "", 0
	}
	exp := time.Now().Add(ttl).Unix()
	key := deriveStreamTicketKey(apiKey)
	sig := computeStreamTicketMAC(key, trackID, clientID, deviceID, exp)
	cidEnc := base64.RawURLEncoding.EncodeToString([]byte(clientID))
	sigEnc := base64.RawURLEncoding.EncodeToString(sig)
	return fmt.Sprintf("%d.%s.%s", exp, cidEnc, sigEnc), exp * 1000
}

// AuthorizeStreamTicket validates a ?st= query ticket for a specific track ID.
// Returns (outcome, true) when the ticket parameter was present and handled (valid or invalid).
func (m *AuthManager) AuthorizeStreamTicket(r *http.Request, trackID string) (AuthOutcome, bool) {
	ticket := strings.TrimSpace(r.URL.Query().Get(streamTicketQueryParam))
	if ticket == "" {
		return AuthOutcome{}, false
	}
	dev := extractDeviceInfo(r)
	parts := strings.Split(ticket, ".")
	if len(parts) != 3 {
		return AuthOutcome{OK: false, Status: http.StatusUnauthorized, Reason: "invalid stream ticket", Device: dev}, true
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || exp <= 0 {
		return AuthOutcome{OK: false, Status: http.StatusUnauthorized, Reason: "invalid stream ticket", Device: dev}, true
	}
	if time.Now().Unix() > exp {
		return AuthOutcome{OK: false, Status: http.StatusUnauthorized, Reason: "stream ticket expired", Device: dev}, true
	}
	cidBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return AuthOutcome{OK: false, Status: http.StatusUnauthorized, Reason: "invalid stream ticket", Device: dev}, true
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return AuthOutcome{OK: false, Status: http.StatusUnauthorized, Reason: "invalid stream ticket", Device: dev}, true
	}
	clientID := string(cidBytes)

	m.mu.RLock()
	apiKey := m.data.APIKey
	var matched *ClientToken
	if clientID != "" {
		for i := range m.data.Clients {
			if m.data.Clients[i].ID == clientID {
				cp := m.data.Clients[i]
				matched = &cp
				break
			}
		}
	}
	m.mu.RUnlock()

	if apiKey == "" {
		return AuthOutcome{OK: false, Status: http.StatusUnauthorized, Reason: "unauthorized: please sign in", Device: dev}, true
	}

	expectedSig := computeStreamTicketMAC(deriveStreamTicketKey(apiKey), trackID, clientID, dev.ID, exp)
	if !hmac.Equal(gotSig, expectedSig) {
		return AuthOutcome{OK: false, Status: http.StatusUnauthorized, Reason: "invalid stream ticket", Device: dev}, true
	}

	if clientID != "" {
		if matched == nil {
			return AuthOutcome{OK: false, Status: http.StatusForbidden, Reason: "account not found", Device: dev}, true
		}
		if !matched.Enabled {
			return AuthOutcome{OK: false, Status: http.StatusForbidden, Reason: "account disabled by admin", Device: dev}, true
		}
		if matched.ExpiresAt > 0 && time.Now().UnixMilli() > matched.ExpiresAt {
			return AuthOutcome{OK: false, Status: http.StatusForbidden, Reason: "token expired — ask admin to renew", Device: dev}, true
		}
		m.TouchClient(matched.ID)
	}

	return AuthOutcome{OK: true, ClientID: clientID, Device: dev}, true
}

func (s *Server) handleCreateStreamTicket(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing track id")
		return
	}
	if _, _, ok := s.store.GetTrack(id); !ok {
		writeError(w, http.StatusNotFound, "track not found")
		return
	}

	authRes := authFromContext(r)
	if authRes.ClientID != "" {
		if cl, ok := s.auth.GetClientByID(authRes.ClientID); ok && cl.MonthlyLimitBytes > 0 {
			if s.auth.GetClientMonthlyBytes(authRes.ClientID) >= cl.MonthlyLimitBytes {
				writeError(w, http.StatusTooManyRequests, "monthly bandwidth quota reached")
				return
			}
		}
	}

	ticket, expiresAt := s.auth.SignStreamTicket(id, authRes.ClientID, authRes.Device.ID, streamTicketTTL)
	if ticket == "" {
		writeError(w, http.StatusInternalServerError, "failed to sign stream ticket")
		return
	}

	params := url.Values{}
	params.Set(streamTicketQueryParam, ticket)
	if authRes.Device.ID != "" {
		params.Set("did", authRes.Device.ID)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ticket":    ticket,
		"expiresAt": expiresAt,
		"streamUrl": fmt.Sprintf("/api/stream/%s?%s", url.PathEscape(id), params.Encode()),
	})
}
