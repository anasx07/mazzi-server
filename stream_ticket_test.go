package main

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newTestAuthManager(apiKey string) *AuthManager {
	return &AuthManager{
		data: AuthData{
			APIKey: apiKey,
		},
		sessions: make(map[string]sessionEntry),
	}
}

func makeStreamReq(trackID, ticket, deviceID string) *http.Request {
	params := url.Values{}
	if ticket != "" {
		params.Set(streamTicketQueryParam, ticket)
	}
	if deviceID != "" {
		params.Set("did", deviceID)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/stream/"+trackID+"?"+params.Encode(), nil)
	return req
}

func TestStreamTicket_ValidRoundTrip(t *testing.T) {
	am := newTestAuthManager("master-secret-key-1")
	ticket, expMs := am.SignStreamTicket("dz_123", "", "dev-abc", 10*time.Minute)
	if ticket == "" || expMs <= time.Now().UnixMilli() {
		t.Fatalf("expected non-empty ticket with future expiry, got %q / %d", ticket, expMs)
	}

	res, handled := am.AuthorizeStreamTicket(makeStreamReq("dz_123", ticket, "dev-abc"), "dz_123")
	if !handled || !res.OK {
		t.Fatalf("expected valid ticket to authorize, got handled=%v ok=%v reason=%q", handled, res.OK, res.Reason)
	}
}

func TestStreamTicket_RejectsWrongTrackWrongDeviceExpiredTamperedAndRotatedKey(t *testing.T) {
	am := newTestAuthManager("master-secret-key-1")
	ticket, _ := am.SignStreamTicket("dz_123", "", "dev-abc", 10*time.Minute)

	// Wrong track ID
	if res, handled := am.AuthorizeStreamTicket(makeStreamReq("dz_999", ticket, "dev-abc"), "dz_999"); !handled || res.OK {
		t.Fatalf("expected wrong trackID to be rejected")
	}

	// Wrong device ID
	if res, handled := am.AuthorizeStreamTicket(makeStreamReq("dz_123", ticket, "dev-other"), "dz_123"); !handled || res.OK {
		t.Fatalf("expected wrong deviceID to be rejected")
	}

	// Tampered signature
	parts := strings.Split(ticket, ".")
	parts[2] = parts[2] + "X"
	tampered := strings.Join(parts, ".")
	if res, handled := am.AuthorizeStreamTicket(makeStreamReq("dz_123", tampered, "dev-abc"), "dz_123"); !handled || res.OK {
		t.Fatalf("expected tampered signature to be rejected")
	}

	// Expired ticket (signed with a past Unix timestamp)
	pastExp := time.Now().Add(-10 * time.Second).Unix()
	pastSig := computeStreamTicketMAC(deriveStreamTicketKey("master-secret-key-1"), "dz_123", "", "dev-abc", pastExp)
	expired := fmt.Sprintf("%d.%s.%s", pastExp, base64.RawURLEncoding.EncodeToString([]byte("")), base64.RawURLEncoding.EncodeToString(pastSig))
	if res, handled := am.AuthorizeStreamTicket(makeStreamReq("dz_123", expired, "dev-abc"), "dz_123"); !handled || res.OK {
		t.Fatalf("expected expired ticket to be rejected")
	}

	// Master key rotation immediately invalidates existing ticket
	am.mu.Lock()
	am.data.APIKey = "master-secret-key-2"
	am.mu.Unlock()
	if res, handled := am.AuthorizeStreamTicket(makeStreamReq("dz_123", ticket, "dev-abc"), "dz_123"); !handled || res.OK {
		t.Fatalf("expected ticket signed with old APIKey to be rejected after rotation")
	}
}

func TestStreamTicket_AbsentReturnsNotHandled(t *testing.T) {
	am := newTestAuthManager("master-secret-key-1")
	if _, handled := am.AuthorizeStreamTicket(makeStreamReq("dz_123", "", "dev-abc"), "dz_123"); handled {
		t.Fatalf("expected missing ?st= param to return handled=false")
	}
}
