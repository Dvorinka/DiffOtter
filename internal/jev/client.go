// Package jev implements an opt-in, standards-only client for OpenRouter's
// Decisions API (TypeSafe Jev) or any Decisions-compatible endpoint. It is
// strictly advisory: callers use it to annotate findings and never to
// suppress findings or change verdicts.
package jev

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
)

const (
	DefaultEndpoint       = "https://openrouter.ai/api/v1/decisions"
	DefaultModel          = "typesafe/jev-1.14"
	DefaultTimeout        = 5 * time.Second
	MaxResponseBytes      = 1 << 20
	DefaultMaxFindings    = 24
	BatchSize             = 6
	DefaultMinConfidence  = 0.70
	DefaultMinProbability = 0.60
	CacheMaxEntries       = 128
	CacheTTL              = 5 * time.Minute
	defaultRetryBaseDelay = 50 * time.Millisecond
	maxAttempts           = 2
)

// Categorical error reasons. Errors never carry API keys, authorization
// headers, upstream response bodies or diff snippets.
const (
	ReasonTimeout            = "timeout"
	ReasonRateLimited        = "rate_limited"
	ReasonProviderNotAllowed = "provider_not_allowed"
	ReasonRedirectRefused    = "redirect_refused"
	ReasonHTTPError          = "http_error"
	ReasonInvalidResponse    = "invalid_response"
	ReasonUnavailable        = "unavailable"
)

type categoricalError struct {
	reason string
}

func (e *categoricalError) Error() string  { return e.reason }
func (e *categoricalError) Reason() string { return e.reason }

func categorical(reason string) error { return &categoricalError{reason: reason} }

// ErrProviderDisallowed is returned when the configured provider allowlist
// omits TypeSafe/TypeSafe ZDR for a TypeSafe or OpenRouter Decisions request.
var ErrProviderDisallowed = &categoricalError{reason: ReasonProviderNotAllowed}

// errorReason maps any error to a redacted categorical reason.
func errorReason(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, ErrProviderDisallowed) {
		return ReasonProviderNotAllowed
	}
	var cat *categoricalError
	if errors.As(err, &cat) {
		return cat.reason
	}
	return ReasonUnavailable
}

// Question is one typed Decisions question.
type Question struct {
	Type         string `json:"type"`
	Instructions string `json:"instructions"`
	Criteria     any    `json:"criteria,omitempty"`
}

// Request is the Decisions API request payload.
type Request struct {
	Model     string              `json:"model"`
	Provider  map[string]any      `json:"provider,omitempty"`
	State     any                 `json:"state"`
	Questions map[string]Question `json:"questions"`
}

// Answer is one Decisions API answer. Confidence is a pointer so an explicit
// 0.0 confidence is preserved instead of being treated as omitted.
type Answer struct {
	Type          string             `json:"type,omitempty"`
	Choice        string             `json:"choice,omitempty"`
	Noul          *float64           `json:"noul,omitempty"`
	Score         *float64           `json:"score,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Confidence    *float64           `json:"confidence,omitempty"`
	Refusal       string             `json:"refusal,omitempty"`
}

// Usage is normalized token and cost usage from a Decisions response.
type Usage struct {
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
	UsageKnown   bool
	CostUSD      float64
	CostKnown    bool
}

// Response is one normalized Decisions API response.
type Response struct {
	ID       string
	Model    string
	Provider string
	Answers  map[string]Answer
	Usage    Usage
}

// Config configures a Decisions-compatible client. Zero values select the
// defaults. Unset ProviderOnly allows all providers; unset ZDR defaults ON
// for OpenRouter endpoints.
type Config struct {
	Endpoint         string
	Model            string
	APIKey           string
	Timeout          time.Duration
	AllowPrivateHTTP bool
	ProviderOnly     []string
	ZDR              *bool
	MaxFindings      int
	MinConfidence    float64
	MinProbability   float64
}

type cacheEntry struct {
	resp      Response
	expiresAt time.Time
}

// Client is a bounded, thread-safe Decisions API client with a refusal-aware
// TTL cache. It implements engine.SupportVerifier (see verify.go).
type Client struct {
	endpoint       string
	model          string
	apiKey         string
	timeout        time.Duration
	openRouter     bool
	provider       map[string]any
	httpClient     *http.Client
	id             string
	maxFindings    int
	minConfidence  float64
	minProbability float64
	retryDelay     time.Duration
	now            func() time.Time
	cacheTTL       time.Duration

	cacheMu sync.Mutex
	cache   map[string]cacheEntry
}

// NewClient validates configuration and constructs a Decisions client. The
// endpoint uses the shared outbound URL policy and redirects are refused so
// credentials are never replayed to another host.
func NewClient(cfg Config) (*Client, error) {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = DefaultModel
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	if timeout < 0 {
		return nil, errors.New("support timeout must be positive")
	}
	if err := configstore.ValidateEndpointURL("supportUrl", endpoint, cfg.AllowPrivateHTTP); err != nil {
		return nil, err
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return nil, errors.New("supportUrl is not a valid URL")
	}
	host := strings.ToLower(parsed.Hostname())
	openRouter := host == "openrouter.ai" || strings.HasSuffix(host, ".openrouter.ai")

	if len(cfg.ProviderOnly) > 0 && (openRouter || strings.HasPrefix(strings.ToLower(model), "typesafe/")) {
		allowed := false
		for _, p := range cfg.ProviderOnly {
			switch strings.ToLower(strings.TrimSpace(p)) {
			case "typesafe", "typesafe/zdr":
				allowed = true
			}
		}
		if !allowed {
			return nil, ErrProviderDisallowed
		}
	}

	maxFindings := cfg.MaxFindings
	if maxFindings == 0 {
		maxFindings = DefaultMaxFindings
	}
	if maxFindings < 0 {
		return nil, errors.New("support max findings must be positive")
	}
	minConfidence := cfg.MinConfidence
	if minConfidence == 0 {
		minConfidence = DefaultMinConfidence
	}
	if math.IsNaN(minConfidence) || math.IsInf(minConfidence, 0) || minConfidence < 0 || minConfidence > 1 {
		return nil, errors.New("support minimum confidence must be between 0 and 1")
	}
	minProbability := cfg.MinProbability
	if minProbability == 0 {
		minProbability = DefaultMinProbability
	}
	if math.IsNaN(minProbability) || math.IsInf(minProbability, 0) || minProbability < 0 || minProbability > 1 {
		return nil, errors.New("support minimum probability must be between 0 and 1")
	}

	zdrEnabled := true
	if cfg.ZDR != nil {
		zdrEnabled = *cfg.ZDR
	}
	var provider map[string]any
	switch {
	case zdrEnabled && (openRouter || cfg.ZDR != nil):
		provider = map[string]any{
			"only":            []string{"typesafe/zdr"},
			"data_collection": "deny",
			"zdr":             true,
			"allow_fallbacks": false,
		}
	case openRouter:
		provider = map[string]any{"allow_fallbacks": false}
		if strings.HasPrefix(strings.ToLower(model), "typesafe/") {
			provider["only"] = []string{"TypeSafe"}
		}
	}

	sum := sha256.Sum256([]byte(endpoint))
	client := &Client{
		endpoint:       endpoint,
		model:          model,
		apiKey:         strings.TrimSpace(cfg.APIKey),
		timeout:        timeout,
		openRouter:     openRouter,
		provider:       provider,
		id:             "jev:" + model + ":" + hex.EncodeToString(sum[:4]),
		maxFindings:    maxFindings,
		minConfidence:  minConfidence,
		minProbability: minProbability,
		retryDelay:     defaultRetryBaseDelay,
		now:            time.Now,
		cacheTTL:       CacheTTL,
		cache:          make(map[string]cacheEntry),
	}
	client.httpClient = &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client, nil
}

// ID names the verifier route without exposing credentials.
func (c *Client) ID() string { return c.id }

// SupportProvider and SupportModel expose the non-secret verifier identity for
// zero-call summaries.
func (c *Client) SupportProvider() string { return "jev" }
func (c *Client) SupportModel() string    { return c.model }

func cloneFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneResponse(in *Response) *Response {
	if in == nil {
		return nil
	}
	out := *in
	if in.Answers != nil {
		out.Answers = make(map[string]Answer, len(in.Answers))
		for k, a := range in.Answers {
			ac := a
			ac.Confidence = cloneFloatPtr(a.Confidence)
			ac.Noul = cloneFloatPtr(a.Noul)
			ac.Score = cloneFloatPtr(a.Score)
			if len(a.Probabilities) > 0 {
				ac.Probabilities = make(map[string]float64, len(a.Probabilities))
				for pk, pv := range a.Probabilities {
					ac.Probabilities[pk] = pv
				}
			}
			out.Answers[k] = ac
		}
	}
	return &out
}

func cacheKey(endpoint, model string, rawReq []byte) string {
	h := sha256.New()
	h.Write([]byte(endpoint))
	h.Write([]byte{0})
	h.Write([]byte(model))
	h.Write([]byte{0})
	h.Write(rawReq)
	return hex.EncodeToString(h.Sum(nil))
}

func (c *Client) cacheLookup(key string) (*Response, bool) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	entry, ok := c.cache[key]
	if !ok {
		return nil, false
	}
	if !c.now().Before(entry.expiresAt) {
		delete(c.cache, key)
		return nil, false
	}
	return cloneResponse(&entry.resp), true
}

func responseHasRefusal(resp *Response) bool {
	if resp == nil {
		return true
	}
	for _, a := range resp.Answers {
		if strings.EqualFold(strings.TrimSpace(a.Type), "refusal") || strings.TrimSpace(a.Refusal) != "" {
			return true
		}
	}
	return false
}

func (c *Client) cacheStore(key string, resp *Response) {
	if resp == nil || len(resp.Answers) == 0 || responseHasRefusal(resp) {
		return
	}
	now := c.now()
	clone := cloneResponse(resp)
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if len(c.cache) >= CacheMaxEntries {
		for k, ent := range c.cache {
			if !now.Before(ent.expiresAt) {
				delete(c.cache, k)
			}
		}
	}
	for len(c.cache) >= CacheMaxEntries {
		oldestKey := ""
		var oldestExp time.Time
		for k, ent := range c.cache {
			if oldestKey == "" || ent.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = ent.expiresAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(c.cache, oldestKey)
	}
	c.cache[key] = cacheEntry{resp: *clone, expiresAt: now.Add(c.cacheTTL)}
}

func (c *Client) clearCache() {
	c.cacheMu.Lock()
	c.cache = make(map[string]cacheEntry)
	c.cacheMu.Unlock()
}

type wireUsage struct {
	InputTokens      *int64   `json:"input_tokens"`
	OutputTokens     *int64   `json:"output_tokens"`
	PromptTokens     *int64   `json:"prompt_tokens"`
	CompletionTokens *int64   `json:"completion_tokens"`
	TotalTokens      *int64   `json:"total_tokens"`
	Cost             *float64 `json:"cost"`
}

type wireResponse struct {
	ID       string            `json:"id"`
	Model    string            `json:"model"`
	Provider string            `json:"provider"`
	Answers  map[string]Answer `json:"answers"`
	Usage    *wireUsage        `json:"usage"`
}

func normalizeUsage(w *wireUsage) (Usage, error) {
	var out Usage
	if w == nil {
		return out, nil
	}
	pick := func(a, b *int64) (*int64, bool) {
		if a != nil {
			return a, true
		}
		if b != nil {
			return b, true
		}
		return nil, false
	}
	in, hasIn := pick(w.InputTokens, w.PromptTokens)
	outTok, hasOut := pick(w.OutputTokens, w.CompletionTokens)
	if hasIn && *in < 0 || hasOut && *outTok < 0 || w.TotalTokens != nil && *w.TotalTokens < 0 {
		return out, errors.New("negative usage")
	}
	if hasIn || hasOut || w.TotalTokens != nil {
		out.UsageKnown = true
		if hasIn {
			out.InputTokens = *in
		}
		if hasOut {
			out.OutputTokens = *outTok
		}
		if w.TotalTokens != nil {
			out.TotalTokens = *w.TotalTokens
		} else {
			out.TotalTokens = out.InputTokens + out.OutputTokens
		}
	}
	if w.Cost != nil {
		cost := *w.Cost
		if !math.IsNaN(cost) && !math.IsInf(cost, 0) && cost >= 0 {
			out.CostUSD = cost
			out.CostKnown = true
		}
	}
	return out, nil
}

func decodeResponse(body []byte) (*Response, error) {
	var wire wireResponse
	if err := json.Unmarshal(body, &wire); err != nil {
		return nil, errors.New("invalid json")
	}
	if wire.Answers == nil {
		return nil, errors.New("missing answers")
	}
	usage, err := normalizeUsage(wire.Usage)
	if err != nil {
		return nil, err
	}
	return &Response{
		ID:       wire.ID,
		Model:    wire.Model,
		Provider: wire.Provider,
		Answers:  wire.Answers,
		Usage:    usage,
	}, nil
}

func isTimeoutError(err error, ctx context.Context) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return false
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func drainAndClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 4096))
	_ = body.Close()
}

// callDecisions sends one bounded Decisions request with capped retries on
// 429/502/503/504, a bounded response size, redirect refusal, TTL caching and
// categorical redacted errors.
func (c *Client) callDecisions(ctx context.Context, req Request) (*Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rawReq, err := json.Marshal(req)
	if err != nil {
		return nil, categorical(ReasonUnavailable)
	}
	key := cacheKey(c.endpoint, req.Model, rawReq)
	if cached, ok := c.cacheLookup(key); ok {
		return cached, nil
	}

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if ctxErr := ctx.Err(); ctxErr != nil {
			if errors.Is(ctxErr, context.DeadlineExceeded) {
				return nil, categorical(ReasonTimeout)
			}
			return nil, categorical(ReasonUnavailable)
		}
		var attemptCtx context.Context
		var cancel context.CancelFunc
		if deadline, has := ctx.Deadline(); !has || time.Until(deadline) > c.timeout {
			attemptCtx, cancel = context.WithTimeout(ctx, c.timeout)
		} else {
			attemptCtx, cancel = context.WithCancel(ctx)
		}
		httpReq, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, c.endpoint, bytes.NewReader(rawReq))
		if err != nil {
			cancel()
			return nil, categorical(ReasonUnavailable)
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "application/json")
		if c.apiKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
		}
		resp, err := c.httpClient.Do(httpReq)
		if err != nil {
			timedOut := isTimeoutError(err, attemptCtx)
			cancel()
			if timedOut {
				return nil, categorical(ReasonTimeout)
			}
			return nil, categorical(ReasonUnavailable)
		}
		status := resp.StatusCode
		if status >= 300 && status < 400 {
			drainAndClose(resp.Body)
			cancel()
			return nil, categorical(ReasonRedirectRefused)
		}
		if status != http.StatusOK {
			drainAndClose(resp.Body)
			cancel()
			retryable := status == http.StatusTooManyRequests || status == http.StatusBadGateway ||
				status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
			if retryable && attempt < maxAttempts-1 {
				if !sleepCtx(ctx, c.retryDelay) {
					if errors.Is(ctx.Err(), context.DeadlineExceeded) {
						return nil, categorical(ReasonTimeout)
					}
					return nil, categorical(ReasonUnavailable)
				}
				continue
			}
			if status == http.StatusTooManyRequests {
				return nil, categorical(ReasonRateLimited)
			}
			return nil, categorical(ReasonHTTPError)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
		_ = resp.Body.Close()
		cancel()
		if readErr != nil {
			if isTimeoutError(readErr, ctx) || errors.Is(readErr, context.DeadlineExceeded) {
				return nil, categorical(ReasonTimeout)
			}
			return nil, categorical(ReasonUnavailable)
		}
		if len(body) > MaxResponseBytes {
			return nil, categorical(ReasonInvalidResponse)
		}
		out, decErr := decodeResponse(body)
		if decErr != nil {
			return nil, categorical(ReasonInvalidResponse)
		}
		c.cacheStore(key, out)
		return out, nil
	}
	return nil, categorical(ReasonUnavailable)
}
