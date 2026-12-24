// Package oidc implements OpenID Connect authorization code flow with PKCE
// for DiffOtter single sign-on. One issuer is configured per instance;
// principals are mapped by exact (issuer, subject) pair, never by email.
//
// The flow uses github.com/coreos/go-oidc/v3 for discovery, JWKS-based ID
// token signature verification, issuer and audience validation, and
// golang.org/x/oauth2 for the authorization code exchange with PKCE S256.
// Both are maintained, widely deployed libraries; versions are pinned in
// go.mod (go-oidc v3.22.0, oauth2 v0.38.0) because they are the versions
// available in the offline module cache and current at the time of writing.
package oidc

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// DefaultSessionTTL is the default lifetime of an SSO session cookie.
const DefaultSessionTTL = 8 * time.Hour

// SessionCookieName is the name of the SSO session cookie.
const SessionCookieName = "diffotter_session"

// CSRFCookieName is the name of the double-submit CSRF cookie.
const CSRFCookieName = "diffotter_csrf"

// CSRFHeaderName is the header carrying the double-submit CSRF token.
const CSRFHeaderName = "X-CSRF-Token"

// Config holds the OIDC client configuration for one issuer.
type Config struct {
	Issuer        string
	ClientID      string
	ClientSecret  string
	RedirectURL   string // optional; derived from the login request when empty
	SessionTTL    time.Duration
	SessionSecret []byte // HMAC key for session cookie signing
}

// Validate checks the configuration invariants.
func (c *Config) Validate() error {
	if strings.TrimSpace(c.Issuer) == "" {
		return errors.New("oidc: issuer is required")
	}
	if strings.TrimSpace(c.ClientID) == "" {
		return errors.New("oidc: client ID is required")
	}
	if c.SessionTTL <= 0 {
		c.SessionTTL = DefaultSessionTTL
	}
	if len(c.SessionSecret) < 32 {
		return errors.New("oidc: session secret must be at least 32 bytes")
	}
	return nil
}

// Claims is the verified identity extracted from an ID token.
type Claims struct {
	Issuer  string
	Subject string
}

// Provider wraps a discovered OIDC provider with the oauth2 client config.
type Provider struct {
	provider    *oidc.Provider
	oauth2Cfg   *oauth2.Config
	verifier    *oidc.IDTokenVerifier
	cfg         Config
	redirectURL string
}

// NewProvider discovers the issuer and builds the OIDC client. The issuer
// URL must already have been validated by configstore (HTTPS except
// loopback, no link-local or cloud metadata hosts).
func NewProvider(ctx context.Context, cfg Config) (*Provider, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	provider, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc: discovery: %w", err)
	}
	redirectURL := strings.TrimSpace(cfg.RedirectURL)
	oauth2Cfg := &oauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		Endpoint:     provider.Endpoint(),
		RedirectURL:  redirectURL,
		Scopes:       []string{oidc.ScopeOpenID, "profile"},
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: cfg.ClientID})
	return &Provider{
		provider:    provider,
		oauth2Cfg:   oauth2Cfg,
		verifier:    verifier,
		cfg:         cfg,
		redirectURL: redirectURL,
	}, nil
}

// SetRedirectURL sets the redirect URL used for the authorization request
// and token exchange. When the configured redirect URL is empty, the caller
// derives it from the incoming request and sets it here before LoginURL.
func (p *Provider) SetRedirectURL(url string) {
	p.oauth2Cfg.RedirectURL = url
	p.redirectURL = url
}

// LoginURL builds the authorization redirect URL with the given state,
// nonce, and PKCE S256 code challenge.
func (p *Provider) LoginURL(state, nonce, codeChallenge string) string {
	return p.oauth2Cfg.AuthCodeURL(state,
		oauth2.SetAuthURLParam("nonce", nonce),
		oauth2.S256ChallengeOption(codeChallenge),
	)
}

// Exchange exchanges the authorization code for a token using the PKCE
// verifier, then verifies the returned ID token against the expected nonce.
func (p *Provider) Exchange(ctx context.Context, code, verifier, expectedNonce string) (*Claims, error) {
	token, err := p.oauth2Cfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("oidc: token exchange: %w", err)
	}
	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return nil, errors.New("oidc: token response missing id_token")
	}
	idToken, err := p.verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return nil, fmt.Errorf("oidc: id token verification: %w", err)
	}
	if idToken.Nonce != expectedNonce {
		return nil, errors.New("oidc: nonce mismatch")
	}
	return &Claims{Issuer: idToken.Issuer, Subject: idToken.Subject}, nil
}

// GenerateRandom returns a base64url-encoded random string with n bytes of
// entropy, used for state, nonce, and PKCE verifiers.
func GenerateRandom(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// StateStore holds pending authorization state (state, nonce, PKCE verifier)
// in memory with a TTL. Entries are single-use: Consume deletes on read.
// In-memory storage is sufficient because a server restart simply asks the
// user to sign in again; no pending login survives a restart.
type StateStore struct {
	mu      sync.Mutex
	entries map[string]stateEntry
	ttl     time.Duration
	now     func() time.Time
}

type stateEntry struct {
	nonce    string
	verifier string
	expires  time.Time
}

// NewStateStore creates a state store with the given entry TTL.
func NewStateStore(ttl time.Duration) *StateStore {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &StateStore{
		entries: make(map[string]stateEntry),
		ttl:     ttl,
		now:     time.Now,
	}
}

// Save stores a pending state entry.
func (s *StateStore) Save(state, nonce, verifier string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expiredLocked()
	s.entries[state] = stateEntry{
		nonce:    nonce,
		verifier: verifier,
		expires:  s.now().Add(s.ttl),
	}
}

// Consume removes and returns the entry for state. It returns false when the
// state is unknown or expired, which makes replay fail.
func (s *StateStore) Consume(state string) (nonce, verifier string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expiredLocked()
	entry, exists := s.entries[state]
	if !exists {
		return "", "", false
	}
	delete(s.entries, state)
	return entry.nonce, entry.verifier, true
}

func (s *StateStore) expiredLocked() {
	now := s.now()
	for k, e := range s.entries {
		if now.After(e.expires) {
			delete(s.entries, k)
		}
	}
}

// SessionManager signs and verifies session cookie values. The session value
// is <principalID>.<expiryUnix>.<hex-hmac>, where the HMAC-SHA256 covers the
// first two fields with the configured session secret.
type SessionManager struct {
	secret []byte
	ttl    time.Duration
	secure bool
	now    func() time.Time
}

// NewSessionManager creates a session manager. secure controls the Secure
// cookie attribute; it should be true unless the server is on loopback HTTP.
func NewSessionManager(secret []byte, ttl time.Duration, secure bool) *SessionManager {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	return &SessionManager{
		secret: secret,
		ttl:    ttl,
		secure: secure,
		now:    time.Now,
	}
}

// NewSession creates a signed session value for principalID and returns the
// value and its expiry time.
func (m *SessionManager) NewSession(principalID string) (value string, expiry time.Time) {
	expiry = m.now().Add(m.ttl).UTC()
	payload := principalID + "." + fmt.Sprintf("%d", expiry.Unix())
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return payload + "." + sig, expiry
}

// ValidateSession verifies the session value and returns the principal ID.
// It returns false when the signature is invalid or the session has expired.
func (m *SessionManager) ValidateSession(value string) (principalID string, ok bool) {
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return "", false
	}
	payload := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(payload))
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(parts[2])) {
		return "", false
	}
	var expiryUnix int64
	if _, err := fmt.Sscanf(parts[1], "%d", &expiryUnix); err != nil {
		return "", false
	}
	if m.now().Unix() >= expiryUnix {
		return "", false
	}
	if parts[0] == "" {
		return "", false
	}
	return parts[0], true
}

// SessionCookie builds the session cookie with HttpOnly, SameSite=Lax, and
// Secure when the manager is in secure mode.
func (m *SessionManager) SessionCookie(value string, expiry time.Time) *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    value,
		Path:     "/",
		Expires:  expiry,
		HttpOnly: true,
		Secure:   m.secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// ClearSessionCookie returns an expired session cookie to clear the browser.
func (m *SessionManager) ClearSessionCookie() *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   m.secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// CSRFCookie builds the double-submit CSRF cookie. It is not HttpOnly so the
// web client can read it and send it back in the X-CSRF-Token header.
func (m *SessionManager) CSRFCookie(token string) *http.Cookie {
	return &http.Cookie{
		Name:     CSRFCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: false,
		Secure:   m.secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// ClearCSRFCookie returns an expired CSRF cookie.
func (m *SessionManager) ClearCSRFCookie() *http.Cookie {
	return &http.Cookie{
		Name:     CSRFCookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HttpOnly: false,
		Secure:   m.secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// NewCSRFToken generates a random CSRF token.
func NewCSRFToken() (string, error) {
	return GenerateRandom(32)
}

// ValidateCSRF checks the double-submit CSRF token: the header value must
// match the cookie value and both must be non-empty.
func ValidateCSRF(cookieValue, headerValue string) bool {
	if cookieValue == "" || headerValue == "" {
		return false
	}
	return hmac.Equal([]byte(cookieValue), []byte(headerValue))
}

// IsUnsafeMethod reports whether the HTTP method is state-changing and needs
// CSRF protection for cookie-authenticated requests.
func IsUnsafeMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}
