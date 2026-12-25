package api

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	diffotteroidc "github.com/Dvorinka/DiffOtter/internal/oidc"
	"github.com/Dvorinka/DiffOtter/internal/store"
	gooidc "github.com/coreos/go-oidc/v3/oidc"
)

// testOIDCIssuer is a loopback OIDC provider for integration tests.
type testOIDCIssuer struct {
	server     *httptest.Server
	privateKey *rsa.PrivateKey
	keyID      string
	issuerURL  string
	audience   string
	subject    string
	nonce      string // captured from /auth request, echoed in token
	expiry     time.Time
	// tokenIssuer overrides the iss claim (for wrong-issuer tests).
	tokenIssuer string
	// signedWith overrides the signing key (for bad-signature tests).
	signedWith *rsa.PrivateKey
}

func newTestOIDCIssuer(t *testing.T) *testOIDCIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	issuer := &testOIDCIssuer{
		privateKey: key,
		keyID:      "test-key-1",
		audience:   "diffotter-test-client",
		subject:    "user-123",
		expiry:     time.Now().Add(time.Hour),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", issuer.handleDiscovery)
	mux.HandleFunc("/keys", issuer.handleJWKS)
	mux.HandleFunc("/auth", issuer.handleAuth)
	mux.HandleFunc("/token", issuer.handleToken)
	issuer.server = httptest.NewServer(mux)
	issuer.issuerURL = issuer.server.URL
	t.Cleanup(issuer.server.Close)
	return issuer
}

func (i *testOIDCIssuer) handleDiscovery(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"issuer":                                i.issuerURL,
		"authorization_endpoint":                i.issuerURL + "/auth",
		"token_endpoint":                        i.issuerURL + "/token",
		"jwks_uri":                              i.issuerURL + "/keys",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
	})
}

func (i *testOIDCIssuer) handleJWKS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	n := i.privateKey.N
	e := i.privateKey.E
	_ = json.NewEncoder(w).Encode(map[string]any{
		"keys": []map[string]any{
			{
				"kty": "RSA",
				"kid": i.keyID,
				"use": "sig",
				"alg": "RS256",
				"n":   base64.RawURLEncoding.EncodeToString(n.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(e)).Bytes()),
			},
		},
	})
}

func (i *testOIDCIssuer) handleAuth(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirectURI := q.Get("redirect_uri")
	state := q.Get("state")
	// Capture the nonce so the token endpoint can echo it back.
	i.nonce = q.Get("nonce")
	if redirectURI == "" {
		http.Error(w, "missing redirect_uri", http.StatusBadRequest)
		return
	}
	code := "test-code-" + state
	u, _ := url.Parse(redirectURI)
	qu := u.Query()
	qu.Set("code", code)
	qu.Set("state", state)
	u.RawQuery = qu.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (i *testOIDCIssuer) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "parse form", http.StatusBadRequest)
		return
	}
	if r.Form.Get("grant_type") != "authorization_code" {
		http.Error(w, "unsupported grant_type", http.StatusBadRequest)
		return
	}
	code := r.Form.Get("code")
	if !strings.HasPrefix(code, "test-code-") {
		http.Error(w, "invalid code", http.StatusBadRequest)
		return
	}
	now := time.Now()
	iss := i.issuerURL
	if i.tokenIssuer != "" {
		iss = i.tokenIssuer
	}
	claims := map[string]any{
		"iss": iss,
		"aud": i.audience,
		"sub": i.subject,
		"iat": now.Unix(),
		"exp": i.expiry.Unix(),
	}
	if i.nonce != "" {
		claims["nonce"] = i.nonce
	}
	header := map[string]any{"alg": "RS256", "kid": i.keyID, "typ": "JWT"}
	signingKey := i.privateKey
	if i.signedWith != nil {
		signingKey = i.signedWith
	}
	rawToken, err := signTestJWT(header, claims, signingKey)
	if err != nil {
		http.Error(w, "sign token", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": "test-access-token",
		"token_type":   "Bearer",
		"expires_in":   3600,
		"id_token":     rawToken,
	})
}

func signTestJWT(header, claims map[string]any, key *rsa.PrivateKey) (string, error) {
	headerJSON, _ := json.Marshal(header)
	claimsJSON, _ := json.Marshal(claims)
	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	hash := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
	if err != nil {
		return "", err
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// oidcTestServers maps each test OIDC Server to the httptest server whose URL
// was used as the explicit redirect URL before the provider was constructed.
var oidcTestServers sync.Map

// newTestOIDCServer builds an API server with OIDC enabled over a MemStore.
// The callback redirect URL is fixed to the loopback test server before the
// provider is constructed, matching production's immutable explicit config.
func newTestOIDCServer(t *testing.T, issuer *testOIDCIssuer, setup func(m *MemStore)) (*Server, *MemStore) {
	t.Helper()
	m := NewMemStore()
	if setup != nil {
		setup(m)
	}
	sessionSecret := make([]byte, 32)
	rand.Read(sessionSecret)
	mux := http.NewServeMux()
	httpServer := httptest.NewUnstartedServer(mux)
	redirectURL := "http://" + httpServer.Listener.Addr().String() + "/v1/auth/oidc/callback"
	provider, err := diffotteroidc.NewProvider(context.Background(), diffotteroidc.Config{
		Issuer:        issuer.issuerURL,
		ClientID:      "diffotter-test-client",
		RedirectURL:   redirectURL,
		SessionTTL:    time.Hour,
		SessionSecret: sessionSecret,
	})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	sessions := diffotteroidc.NewSessionManager(sessionSecret, time.Hour, false)
	states := diffotteroidc.NewStateStore(10 * time.Minute)
	s := New(m,
		WithTeamMode(true),
		WithAPIToken("operator-token"),
		WithOIDC(provider, sessions, states),
	)
	s.Mux(mux)
	httpServer.Start()
	t.Cleanup(httpServer.Close)
	oidcTestServers.Store(s, httpServer)
	return s, m
}

// loginFlow performs steps 1-2 of the OIDC flow and returns the cookies.
// It returns nil cookies on failure along with the callback status code.
func loginFlow(t *testing.T, s *Server, issuer *testOIDCIssuer) (session, csrf *http.Cookie, callbackStatus int) {
	t.Helper()
	server := newTestServerWithMux(t, s)
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}

	// Step 1: login redirect. Follow it to the test issuer's /auth endpoint
	// which captures the nonce and redirects back with a code.
	resp, err := client.Get(server.URL + "/v1/auth/oidc/login")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("login status = %d, want 302", resp.StatusCode)
	}
	// Follow the redirect to the IdP /auth endpoint.
	location := resp.Header.Get("Location")
	respAuth, err := client.Get(location)
	if err != nil {
		t.Fatalf("auth: %v", err)
	}
	_ = respAuth.Body.Close()
	if respAuth.StatusCode != http.StatusFound {
		t.Fatalf("auth status = %d, want 302", respAuth.StatusCode)
	}
	// Follow the redirect back to the callback.
	callbackURL := respAuth.Header.Get("Location")
	resp2, err := client.Get(callbackURL)
	if err != nil {
		t.Fatalf("callback: %v", err)
	}
	defer func() { _ = resp2.Body.Close() }()
	callbackStatus = resp2.StatusCode
	for _, c := range resp2.Cookies() {
		if c.Name == diffotteroidc.SessionCookieName {
			session = c
		}
		if c.Name == diffotteroidc.CSRFCookieName {
			csrf = c
		}
	}
	return session, csrf, callbackStatus
}

// newTestServerWithMux returns the OIDC test server bound to the provider's
// explicit redirect URL when one exists, otherwise builds an httptest server.
func newTestServerWithMux(t *testing.T, s *Server) *httptest.Server {
	t.Helper()
	if existing, ok := oidcTestServers.Load(s); ok {
		return existing.(*httptest.Server)
	}
	mux := http.NewServeMux()
	s.Mux(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func seedPrincipal(m *MemStore, issuer *testOIDCIssuer, name, subject string, capability string) *store.Principal {
	p := &store.Principal{
		Name:        name,
		TokenHash:   "hash-" + name,
		OIDCIssuer:  issuer.issuerURL,
		OIDCSubject: subject,
	}
	_ = m.CreatePrincipal(context.Background(), p)
	if capability != "" {
		_, _ = m.CreateMembership(context.Background(), &store.Membership{
			PrincipalID: p.ID,
			WorkspaceID: "shadow",
			Capability:  capability,
		})
	}
	return p
}

func TestOIDCLoginSuccess(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	s, m := newTestOIDCServer(t, issuer, func(m *MemStore) {
		seedPrincipal(m, issuer, "alice", "user-123", "operate")
	})
	_ = m

	session, csrf, status := loginFlow(t, s, issuer)
	if status != http.StatusFound {
		t.Fatalf("callback status = %d, want 302", status)
	}
	if session == nil {
		t.Fatal("no session cookie")
	}
	if !session.HttpOnly {
		t.Error("session cookie not HttpOnly")
	}
	if csrf == nil {
		t.Fatal("no CSRF cookie")
	}

	// Use the session cookie to access a protected route.
	server := newTestServerWithMux(t, s)
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("GET", server.URL+"/v1/me", nil)
	req.AddCookie(session)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("me: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("me status = %d, want 200", resp.StatusCode)
	}
	var me MeResponse
	_ = json.NewDecoder(resp.Body).Decode(&me)
	if me.Name != "alice" {
		t.Errorf("me.Name = %q, want alice", me.Name)
	}
}

func TestOIDCLoginWrongAudience(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	issuer.audience = "wrong-client-id"
	s, _ := newTestOIDCServer(t, issuer, func(m *MemStore) {
		seedPrincipal(m, issuer, "alice", "user-123", "operate")
	})
	_, _, status := loginFlow(t, s, issuer)
	if status != http.StatusUnauthorized {
		t.Fatalf("callback status = %d, want 401 for wrong audience", status)
	}
}

func TestOIDCLoginWrongIssuer(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	issuer.tokenIssuer = "https://evil-issuer.example.com"
	s, _ := newTestOIDCServer(t, issuer, func(m *MemStore) {
		seedPrincipal(m, issuer, "alice", "user-123", "operate")
	})
	_, _, status := loginFlow(t, s, issuer)
	if status != http.StatusUnauthorized {
		t.Fatalf("callback status = %d, want 401 for wrong issuer", status)
	}
}

func TestOIDCLoginExpiredToken(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	issuer.expiry = time.Now().Add(-time.Hour)
	s, _ := newTestOIDCServer(t, issuer, func(m *MemStore) {
		seedPrincipal(m, issuer, "alice", "user-123", "operate")
	})
	_, _, status := loginFlow(t, s, issuer)
	if status != http.StatusUnauthorized {
		t.Fatalf("callback status = %d, want 401 for expired token", status)
	}
}

func TestOIDCLoginBadSignature(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	otherKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	issuer.signedWith = otherKey
	s, _ := newTestOIDCServer(t, issuer, func(m *MemStore) {
		seedPrincipal(m, issuer, "alice", "user-123", "operate")
	})
	_, _, status := loginFlow(t, s, issuer)
	if status != http.StatusUnauthorized {
		t.Fatalf("callback status = %d, want 401 for bad signature", status)
	}
}

func TestOIDCLoginReplayedState(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	s, _ := newTestOIDCServer(t, issuer, func(m *MemStore) {
		seedPrincipal(m, issuer, "alice", "user-123", "operate")
	})
	server := newTestServerWithMux(t, s)
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}

	// Step 1: login.
	resp, _ := client.Get(server.URL + "/v1/auth/oidc/login")
	_ = resp.Body.Close()
	location := resp.Header.Get("Location")

	// Step 2: follow to IdP auth endpoint.
	respAuth, _ := client.Get(location)
	_ = respAuth.Body.Close()
	callbackURL := respAuth.Header.Get("Location")

	// First callback succeeds.
	resp2, _ := client.Get(callbackURL)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusFound {
		t.Fatalf("first callback status = %d, want 302", resp2.StatusCode)
	}

	// Replay the same callback URL: must fail.
	resp3, err := client.Get(callbackURL)
	if err != nil {
		t.Fatalf("replay callback: %v", err)
	}
	defer func() { _ = resp3.Body.Close() }()
	if resp3.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replayed callback status = %d, want 401", resp3.StatusCode)
	}
}

func TestOIDCLoginUnknownPrincipal(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	// No principal linked.
	s, _ := newTestOIDCServer(t, issuer, nil)
	_, _, status := loginFlow(t, s, issuer)
	if status != http.StatusForbidden {
		t.Fatalf("callback status = %d, want 403 for unknown principal", status)
	}
}

func TestOIDCLoginRevokedPrincipal(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	s, m := newTestOIDCServer(t, issuer, func(m *MemStore) {
		p := seedPrincipal(m, issuer, "alice", "user-123", "operate")
		_, _ = m.RevokePrincipal(context.Background(), p.ID)
	})
	_ = m
	_, _, status := loginFlow(t, s, issuer)
	if status != http.StatusForbidden {
		t.Fatalf("callback status = %d, want 403 for revoked principal", status)
	}
}

func TestOIDCRevocationOnNextRequest(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	s, m := newTestOIDCServer(t, issuer, func(m *MemStore) {
		seedPrincipal(m, issuer, "alice", "user-123", "operate")
	})

	session, _, status := loginFlow(t, s, issuer)
	if status != http.StatusFound || session == nil {
		t.Fatalf("login failed: status=%d", status)
	}

	server := newTestServerWithMux(t, s)
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}

	// Access granted.
	req, _ := http.NewRequest("GET", server.URL+"/v1/me", nil)
	req.AddCookie(session)
	resp, _ := client.Do(req)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("me status = %d, want 200", resp.StatusCode)
	}

	// Revoke the principal.
	principals, _ := m.ListPrincipals(context.Background())
	_, _ = m.RevokePrincipal(context.Background(), principals[0].ID)

	// Next request must fail.
	req2, _ := http.NewRequest("GET", server.URL+"/v1/me", nil)
	req2.AddCookie(session)
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatalf("me after revocation: %v", err)
	}
	defer func() { _ = resp2.Body.Close() }()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("me after revocation status = %d, want 401", resp2.StatusCode)
	}
}

func TestOIDCLogout(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	s, _ := newTestOIDCServer(t, issuer, func(m *MemStore) {
		seedPrincipal(m, issuer, "alice", "user-123", "operate")
	})

	session, csrf, status := loginFlow(t, s, issuer)
	if status != http.StatusFound || session == nil || csrf == nil {
		t.Fatalf("login failed: status=%d", status)
	}

	server := newTestServerWithMux(t, s)
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}

	// Logout without CSRF token: must fail.
	req, _ := http.NewRequest("POST", server.URL+"/v1/auth/oidc/logout", nil)
	req.AddCookie(session)
	req.AddCookie(csrf)
	resp, _ := client.Do(req)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("logout without CSRF status = %d, want 403", resp.StatusCode)
	}

	// Logout with CSRF token: must succeed and clear cookies.
	req2, _ := http.NewRequest("POST", server.URL+"/v1/auth/oidc/logout", nil)
	req2.AddCookie(session)
	req2.AddCookie(csrf)
	req2.Header.Set(diffotteroidc.CSRFHeaderName, csrf.Value)
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatalf("logout: %v", err)
	}
	defer func() { _ = resp2.Body.Close() }()
	if resp2.StatusCode != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", resp2.StatusCode)
	}
	cleared := false
	for _, c := range resp2.Cookies() {
		if c.Name == diffotteroidc.SessionCookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("session cookie was not cleared")
	}
}

func TestOIDCCSRFOnWrite(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	s, _ := newTestOIDCServer(t, issuer, func(m *MemStore) {
		seedPrincipal(m, issuer, "alice", "user-123", "operate")
	})

	session, csrf, status := loginFlow(t, s, issuer)
	if status != http.StatusFound || session == nil || csrf == nil {
		t.Fatalf("login failed: status=%d", status)
	}

	server := newTestServerWithMux(t, s)
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}

	// POST without CSRF header: rejected.
	req, _ := http.NewRequest("POST", server.URL+"/v1/policy/validate", strings.NewReader("{}"))
	req.AddCookie(session)
	req.AddCookie(csrf)
	req.Header.Set("Content-Type", "application/json")
	resp, _ := client.Do(req)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST without CSRF status = %d, want 403", resp.StatusCode)
	}

	// POST with wrong CSRF header: rejected.
	req2, _ := http.NewRequest("POST", server.URL+"/v1/policy/validate", strings.NewReader("{}"))
	req2.AddCookie(session)
	req2.AddCookie(csrf)
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set(diffotteroidc.CSRFHeaderName, "wrong-token")
	resp2, _ := client.Do(req2)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("POST with wrong CSRF status = %d, want 403", resp2.StatusCode)
	}

	// POST with correct CSRF header: not CSRF-rejected.
	req3, _ := http.NewRequest("POST", server.URL+"/v1/policy/validate", strings.NewReader("{}"))
	req3.AddCookie(session)
	req3.AddCookie(csrf)
	req3.Header.Set("Content-Type", "application/json")
	req3.Header.Set(diffotteroidc.CSRFHeaderName, csrf.Value)
	resp3, err := client.Do(req3)
	if err != nil {
		t.Fatalf("POST with CSRF: %v", err)
	}
	defer func() { _ = resp3.Body.Close() }()
	if resp3.StatusCode == http.StatusForbidden {
		t.Fatal("POST with correct CSRF was forbidden")
	}
}

func TestOIDCBearerTokenStillWorks(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	s, _ := newTestOIDCServer(t, issuer, func(m *MemStore) {
		seedPrincipal(m, issuer, "alice", "user-123", "operate")
	})
	server := newTestServerWithMux(t, s)
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}

	// Operator bearer token works.
	req, _ := http.NewRequest("GET", server.URL+"/v1/me", nil)
	req.Header.Set("Authorization", "Bearer operator-token")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("bearer me: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bearer me status = %d, want 200", resp.StatusCode)
	}

	// POST with bearer token and no CSRF: must not be CSRF-rejected.
	req2, _ := http.NewRequest("POST", server.URL+"/v1/policy/validate", strings.NewReader("{}"))
	req2.Header.Set("Authorization", "Bearer operator-token")
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatalf("bearer POST: %v", err)
	}
	defer func() { _ = resp2.Body.Close() }()
	if resp2.StatusCode == http.StatusForbidden {
		t.Fatal("bearer POST was CSRF-rejected")
	}
}

func TestOIDCMetaExposesLoginURL(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	s, _ := newTestOIDCServer(t, issuer, nil)
	server := newTestServerWithMux(t, s)

	resp, err := http.Get(server.URL + "/v1/meta")
	if err != nil {
		t.Fatalf("meta: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var meta ServerMeta
	_ = json.NewDecoder(resp.Body).Decode(&meta)
	if !meta.OIDCEnabled {
		t.Error("oidcEnabled is false, want true")
	}
	if meta.OIDCLoginURL != "/v1/auth/oidc/login" {
		t.Errorf("oidcLoginUrl = %q", meta.OIDCLoginURL)
	}
}

func TestOIDCLoginUsesConfiguredRedirectURLNotHostHeader(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	s, _ := newTestOIDCServer(t, issuer, nil)
	server := newTestServerWithMux(t, s)
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequest(http.MethodGet, server.URL+"/v1/auth/oidc/login", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "attacker.example"
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("login status = %d, want 302", resp.StatusCode)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse location: %v", err)
	}
	got := loc.Query().Get("redirect_uri")
	want := "http://" + server.Listener.Addr().String() + "/v1/auth/oidc/callback"
	if got != want {
		t.Fatalf("redirect_uri = %q, want configured %q", got, want)
	}
	if strings.Contains(got, "attacker.example") {
		t.Fatalf("redirect_uri derived from Host header: %q", got)
	}
}

func TestMetaAuthRequiredInTeamModeWithoutAPIToken(t *testing.T) {
	s := New(NewMemStore(), WithTeamMode(true))
	server := newTestServerWithMux(t, s)
	resp, err := http.Get(server.URL + "/v1/meta")
	if err != nil {
		t.Fatalf("meta: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var meta ServerMeta
	if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
		t.Fatal(err)
	}
	if !meta.AuthRequired {
		t.Fatal("authRequired = false in team mode")
	}
}

func TestOIDCLoginNotConfigured(t *testing.T) {
	m := NewMemStore()
	s := New(m, WithTeamMode(true), WithAPIToken("operator-token"))
	server := newTestServerWithMux(t, s)

	resp, err := http.Get(server.URL + "/v1/auth/oidc/login")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("login status = %d, want 404 when OIDC not configured", resp.StatusCode)
	}
}

var _ = gooidc.ScopeOpenID

func TestMemStoreOIDCPrincipalMethods(t *testing.T) {
	m := NewMemStore()
	ctx := context.Background()

	// Create a principal with OIDC identity.
	p := &store.Principal{
		Name:        "alice",
		TokenHash:   "hash-alice",
		OIDCIssuer:  "https://idp.example.com",
		OIDCSubject: "user-123",
	}
	if err := m.CreatePrincipal(ctx, p); err != nil {
		t.Fatalf("CreatePrincipal: %v", err)
	}
	if p.OIDCIssuer != "https://idp.example.com" || p.OIDCSubject != "user-123" {
		t.Fatalf("principal OIDC fields not preserved: %+v", p)
	}

	// Lookup by OIDC identity.
	found, err := m.GetPrincipalByOIDC(ctx, "https://idp.example.com", "user-123")
	if err != nil {
		t.Fatalf("GetPrincipalByOIDC: %v", err)
	}
	if found.ID != p.ID {
		t.Errorf("GetPrincipalByOIDC returned wrong principal: %s", found.ID)
	}

	// Unknown identity returns ErrNotFound.
	if _, err := m.GetPrincipalByOIDC(ctx, "https://idp.example.com", "unknown"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetPrincipalByOIDC unknown = %v, want ErrNotFound", err)
	}
	if _, err := m.GetPrincipalByOIDC(ctx, "https://other-idp.example.com", "user-123"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetPrincipalByOIDC wrong issuer = %v, want ErrNotFound", err)
	}

	// Duplicate OIDC identity on create is rejected.
	dup := &store.Principal{
		Name:        "bob",
		TokenHash:   "hash-bob",
		OIDCIssuer:  "https://idp.example.com",
		OIDCSubject: "user-123",
	}
	if err := m.CreatePrincipal(ctx, dup); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("CreatePrincipal duplicate OIDC = %v, want ErrDuplicate", err)
	}

	// SetPrincipalOIDC links an identity.
	p2 := &store.Principal{Name: "carol", TokenHash: "hash-carol"}
	if err := m.CreatePrincipal(ctx, p2); err != nil {
		t.Fatalf("CreatePrincipal carol: %v", err)
	}
	updated, err := m.SetPrincipalOIDC(ctx, p2.ID, "https://idp.example.com", "user-456")
	if err != nil {
		t.Fatalf("SetPrincipalOIDC: %v", err)
	}
	if updated.OIDCIssuer != "https://idp.example.com" || updated.OIDCSubject != "user-456" {
		t.Errorf("SetPrincipalOIDC result = %+v", updated)
	}

	// Linking to an already-claimed identity fails.
	if _, err := m.SetPrincipalOIDC(ctx, p2.ID, "https://idp.example.com", "user-123"); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("SetPrincipalOIDC duplicate = %v, want ErrDuplicate", err)
	}

	// Mismatched issuer/subject (one empty) is invalid.
	if _, err := m.SetPrincipalOIDC(ctx, p2.ID, "https://idp.example.com", ""); !errors.Is(err, store.ErrInvalidInput) {
		t.Errorf("SetPrincipalOIDC mismatched = %v, want ErrInvalidInput", err)
	}

	// Unlink clears the identity.
	cleared, err := m.SetPrincipalOIDC(ctx, p2.ID, "", "")
	if err != nil {
		t.Fatalf("SetPrincipalOIDC unlink: %v", err)
	}
	if cleared.OIDCIssuer != "" || cleared.OIDCSubject != "" {
		t.Errorf("unlinked principal still has OIDC fields: %+v", cleared)
	}

	// Unknown principal ID.
	if _, err := m.SetPrincipalOIDC(ctx, "pr_nonexistent", "https://idp.example.com", "user-789"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SetPrincipalOIDC unknown ID = %v, want ErrNotFound", err)
	}
}
