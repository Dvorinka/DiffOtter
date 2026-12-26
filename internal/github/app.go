package github

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

type AppTokenSource struct {
	BaseURL    string
	HTTP       *http.Client
	AppID      string
	PrivateKey *rsa.PrivateKey
	Now        func() time.Time

	mu    sync.Mutex
	cache map[int64]appTokenCacheEntry
}

type appTokenCacheEntry struct {
	token     string
	expiresAt time.Time
}

func ParseAppPrivateKey(pemData []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemData)
	if block == nil {
		return nil, errors.New("no PEM block in GitHub App private key")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse GitHub App private key: %w", err)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("GitHub App private key is not RSA")
	}
	return key, nil
}

func (s *AppTokenSource) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *AppTokenSource) httpClient() *http.Client {
	return forge.NoRedirectHTTPClient(s.HTTP, defaultHTTPTimeout)
}

func (s *AppTokenSource) baseURL() string {
	if s.BaseURL == "" {
		return DefaultAPIBaseURL
	}
	return strings.TrimRight(s.BaseURL, "/")
}

func (s *AppTokenSource) MintJWT() (string, error) {
	now := s.now()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{
		"iss": s.AppID,
		"iat": now.Add(-60 * time.Second).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
	})
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(claims)
	signingInput := header + "." + payload
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.PrivateKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign GitHub App JWT: %w", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func (s *AppTokenSource) Token(ctx context.Context, installationID int64) (string, error) {
	s.mu.Lock()
	if s.cache == nil {
		s.cache = make(map[int64]appTokenCacheEntry)
	}
	if entry, ok := s.cache[installationID]; ok && entry.expiresAt.After(s.now().Add(time.Minute)) {
		s.mu.Unlock()
		return entry.token, nil
	}
	s.mu.Unlock()

	jwt, err := s.MintJWT()
	if err != nil {
		return "", err
	}
	path := "/app/installations/" + strconv.FormatInt(installationID, 10) + "/access_tokens"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL()+path, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("X-GitHub-Api-Version", APIVersion)
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("installation token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("%w: %d", ErrUnexpectedStatus, resp.StatusCode)
	}
	var raw struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&raw); err != nil {
		return "", fmt.Errorf("%w: %v", ErrMalformedResponse, err)
	}
	if raw.Token == "" {
		return "", ErrMalformedResponse
	}
	expiresAt, _ := time.Parse(time.RFC3339, raw.ExpiresAt)
	s.mu.Lock()
	s.cache[installationID] = appTokenCacheEntry{token: raw.Token, expiresAt: expiresAt}
	s.mu.Unlock()
	return raw.Token, nil
}
