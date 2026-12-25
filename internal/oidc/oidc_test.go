package oidc

import (
	"strings"
	"testing"
	"time"
)

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		wantErr bool
	}{
		{"valid", Config{Issuer: "https://issuer.example.com", ClientID: "client", RedirectURL: "https://diffotter.example.com/v1/auth/oidc/callback", SessionSecret: make([]byte, 32)}, false},
		{"missing issuer", Config{ClientID: "client", RedirectURL: "https://diffotter.example.com/v1/auth/oidc/callback", SessionSecret: make([]byte, 32)}, true},
		{"missing client ID", Config{Issuer: "https://issuer.example.com", RedirectURL: "https://diffotter.example.com/v1/auth/oidc/callback", SessionSecret: make([]byte, 32)}, true},
		{"missing redirect URL", Config{Issuer: "https://issuer.example.com", ClientID: "client", SessionSecret: make([]byte, 32)}, true},
		{"short secret", Config{Issuer: "https://issuer.example.com", ClientID: "client", RedirectURL: "https://diffotter.example.com/v1/auth/oidc/callback", SessionSecret: make([]byte, 16)}, true},
		{"default TTL", Config{Issuer: "https://issuer.example.com", ClientID: "client", RedirectURL: "https://diffotter.example.com/v1/auth/oidc/callback", SessionSecret: make([]byte, 32)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.cfg
			err := cfg.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && cfg.SessionTTL != DefaultSessionTTL {
				t.Errorf("SessionTTL = %v, want %v", cfg.SessionTTL, DefaultSessionTTL)
			}
		})
	}
}

func TestGenerateRandom(t *testing.T) {
	a, err := GenerateRandom(32)
	if err != nil {
		t.Fatalf("GenerateRandom: %v", err)
	}
	b, err := GenerateRandom(32)
	if err != nil {
		t.Fatalf("GenerateRandom: %v", err)
	}
	if a == b {
		t.Error("two calls returned the same value")
	}
	if len(a) == 0 {
		t.Error("empty result")
	}
}

func TestStateStoreSingleUse(t *testing.T) {
	s := NewStateStore(time.Minute)
	s.Save("state1", "nonce1", "verifier1")

	nonce, verifier, ok := s.Consume("state1")
	if !ok || nonce != "nonce1" || verifier != "verifier1" {
		t.Fatalf("first Consume = (%q, %q, %v)", nonce, verifier, ok)
	}
	// Replay must fail.
	_, _, ok = s.Consume("state1")
	if ok {
		t.Fatal("replayed state was accepted")
	}
	// Unknown state fails.
	_, _, ok = s.Consume("unknown")
	if ok {
		t.Fatal("unknown state was accepted")
	}
}

func TestStateStoreExpiry(t *testing.T) {
	s := NewStateStore(time.Millisecond)
	s.now = func() time.Time { return time.Now().Add(-time.Hour) }
	s.Save("state1", "nonce1", "verifier1")
	s.now = time.Now
	// Entry was saved with a past expiry; it should be gone.
	_, _, ok := s.Consume("state1")
	if ok {
		t.Fatal("expired state was accepted")
	}
}

func TestSessionManagerRoundTrip(t *testing.T) {
	secret := make([]byte, 32)
	for i := range secret {
		secret[i] = byte(i)
	}
	m := NewSessionManager(secret, time.Hour, true)

	value, expiry := m.NewSession("pr_123")
	if expiry.Before(time.Now()) {
		t.Fatal("expiry is in the past")
	}
	id, ok := m.ValidateSession(value)
	if !ok || id != "pr_123" {
		t.Fatalf("ValidateSession = (%q, %v)", id, ok)
	}
}

func TestSessionManagerTampered(t *testing.T) {
	secret := make([]byte, 32)
	for i := range secret {
		secret[i] = byte(i + 1)
	}
	m := NewSessionManager(secret, time.Hour, true)
	value, _ := m.NewSession("pr_123")

	// Tamper with the principal ID.
	parts := strings.Split(value, ".")
	parts[0] = "pr_evil"
	tampered := strings.Join(parts, ".")
	if _, ok := m.ValidateSession(tampered); ok {
		t.Fatal("tampered session was accepted")
	}

	// Wrong secret.
	wrongSecret := make([]byte, 32)
	for i := range wrongSecret {
		wrongSecret[i] = byte(i + 100)
	}
	m2 := NewSessionManager(wrongSecret, time.Hour, true)
	if _, ok := m2.ValidateSession(value); ok {
		t.Fatal("session validated with wrong secret")
	}
}

func TestSessionManagerExpiry(t *testing.T) {
	secret := make([]byte, 32)
	m := NewSessionManager(secret, time.Millisecond, true)
	m.now = func() time.Time { return time.Now().Add(-time.Hour) }
	value, _ := m.NewSession("pr_123")
	m.now = time.Now
	if _, ok := m.ValidateSession(value); ok {
		t.Fatal("expired session was accepted")
	}
}

func TestSessionManagerMalformed(t *testing.T) {
	secret := make([]byte, 32)
	m := NewSessionManager(secret, time.Hour, true)
	for _, value := range []string{"", "a", "a.b", "a.b.c.d", "..", "pr_123.notanumber.sig"} {
		if _, ok := m.ValidateSession(value); ok {
			t.Errorf("malformed session %q was accepted", value)
		}
	}
}

func TestSessionCookieAttributes(t *testing.T) {
	secret := make([]byte, 32)

	secure := NewSessionManager(secret, time.Hour, true)
	c := secure.SessionCookie("value", time.Now().Add(time.Hour))
	if !c.HttpOnly || !c.Secure || c.SameSite != 2 { // 2 = SameSiteLaxMode
		t.Errorf("secure cookie attributes: HttpOnly=%v Secure=%v SameSite=%v", c.HttpOnly, c.Secure, c.SameSite)
	}

	insecure := NewSessionManager(secret, time.Hour, false)
	c2 := insecure.SessionCookie("value", time.Now().Add(time.Hour))
	if !c2.HttpOnly || c2.Secure {
		t.Errorf("loopback cookie attributes: HttpOnly=%v Secure=%v", c2.HttpOnly, c2.Secure)
	}

	clear := secure.ClearSessionCookie()
	if clear.MaxAge != -1 || clear.Value != "" {
		t.Errorf("clear cookie: MaxAge=%d Value=%q", clear.MaxAge, clear.Value)
	}
}

func TestCSRFValidation(t *testing.T) {
	if !ValidateCSRF("token123", "token123") {
		t.Error("matching tokens rejected")
	}
	if ValidateCSRF("token123", "token456") {
		t.Error("mismatched tokens accepted")
	}
	if ValidateCSRF("", "token123") {
		t.Error("empty cookie accepted")
	}
	if ValidateCSRF("token123", "") {
		t.Error("empty header accepted")
	}
	if ValidateCSRF("", "") {
		t.Error("both empty accepted")
	}
}

func TestIsUnsafeMethod(t *testing.T) {
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		if !IsUnsafeMethod(m) {
			t.Errorf("%s should be unsafe", m)
		}
	}
	for _, m := range []string{"GET", "HEAD", "OPTIONS"} {
		if IsUnsafeMethod(m) {
			t.Errorf("%s should be safe", m)
		}
	}
}

func TestNewCSRFToken(t *testing.T) {
	a, err := NewCSRFToken()
	if err != nil {
		t.Fatalf("NewCSRFToken: %v", err)
	}
	b, err := NewCSRFToken()
	if err != nil {
		t.Fatalf("NewCSRFToken: %v", err)
	}
	if a == b {
		t.Error("two tokens are identical")
	}
}
