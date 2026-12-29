package protocols

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const maxAPIKeyFileBytes = 16 * 1024

// resolveAPIKey reads a trimmed API key (bounded to 16 KiB) from keyFile when
// configured, falling back to staticKey if keyFile is empty, unreadable, or
// blank. Reading per request lets rotating projected tokens take effect
// without restarting the process.
func resolveAPIKey(staticKey, keyFile string) string {
	path := strings.TrimSpace(keyFile)
	if path != "" {
		f, err := os.Open(path)
		if err == nil {
			data, readErr := io.ReadAll(io.LimitReader(f, maxAPIKeyFileBytes))
			_ = f.Close()
			if readErr == nil {
				if trimmed := strings.TrimSpace(string(data)); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return staticKey
}

// SupportsTemperature reports whether a model accepts an explicit temperature
// parameter. Reasoning and newer OpenAI model families reject explicit
// temperature values.
func SupportsTemperature(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.LastIndexByte(m, '/'); idx >= 0 {
		m = m[idx+1:]
	}
	if strings.HasSuffix(m, "-thinking") || strings.HasSuffix(m, ":thinking") {
		return false
	}
	for _, suffix := range []string{":free", ":extended", ":exacto"} {
		m = strings.TrimSuffix(m, suffix)
	}
	switch {
	case m == "o1", strings.HasPrefix(m, "o1-"),
		m == "o3", strings.HasPrefix(m, "o3-"),
		m == "o4", strings.HasPrefix(m, "o4-"),
		m == "gpt-5", strings.HasPrefix(m, "gpt-5-"), strings.HasPrefix(m, "gpt-5."),
		m == "gpt-6", strings.HasPrefix(m, "gpt-6-"), strings.HasPrefix(m, "gpt-6."),
		m == "deepseek-reasoner", strings.HasPrefix(m, "deepseek-r1"):
		return false
	default:
		return true
	}
}

func FindingsJSONSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"findings"},
		"properties": map[string]any{
			"findings": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"severity", "category", "message", "evidence"},
					"properties": map[string]any{
						"severity": map[string]any{
							"type": "string",
							"enum": []string{"info", "warning", "error"},
						},
						"category": map[string]any{"type": "string"},
						"message":  map[string]any{"type": "string"},
						"evidence": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":                 "object",
								"additionalProperties": false,
								"required":             []string{"path", "side", "startLine", "endLine"},
								"properties": map[string]any{
									"path":      map[string]any{"type": "string"},
									"side":      map[string]any{"type": "string", "enum": []string{"old", "new"}},
									"startLine": map[string]any{"type": "integer"},
									"endLine":   map[string]any{"type": "integer"},
								},
							},
						},
					},
				},
			},
		},
	}
}

// StripOuterFence unwraps a single outer Markdown backtick fence of N >= 3
// backticks, matching a closing fence line of at least N backticks so embedded
// triple-backtick snippets inside JSON strings are never truncated mid-payload.
// Returns (inner, lang, fenced, ok).
func StripOuterFence(raw string) (inner, lang string, fenced, ok bool) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "```") {
		return s, "", false, true
	}
	fenceLen := 0
	for fenceLen < len(s) && s[fenceLen] == '`' {
		fenceLen++
	}
	if fenceLen < 3 {
		return s, "", false, true
	}
	nl := strings.IndexByte(s, '\n')
	if nl < 0 {
		return "", "", true, false
	}
	lang = strings.ToLower(strings.TrimSpace(s[fenceLen:nl]))
	body := s[nl+1:]
	// Scan backward by lines to locate a closing fence line of at least fenceLen backticks.
	lines := strings.Split(body, "\n")
	closeIdx := -1
	for i := len(lines) - 1; i >= 0; i-- {
		trimmed := strings.TrimRight(lines[i], " \t\r")
		if trimmed == "" {
			continue
		}
		allTicks := true
		for j := 0; j < len(trimmed); j++ {
			if trimmed[j] != '`' {
				allTicks = false
				break
			}
		}
		if allTicks && len(trimmed) >= fenceLen {
			closeIdx = i
		}
		break
	}
	if closeIdx < 0 {
		return "", lang, true, false
	}
	return strings.TrimSpace(strings.Join(lines[:closeIdx], "\n")), lang, true, true
}

func extractJSONObject(raw string) ([]byte, error) {
	inner, _, fenced, ok := StripOuterFence(raw)
	if fenced && !ok {
		return nil, &ProviderError{Code: "invalid_response", Message: "model returned an invalid or unterminated code fence"}
	}
	s := strings.TrimSpace(inner)
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start < 0 || end < start {
		return nil, &ProviderError{Code: "invalid_response", Message: "model did not return a JSON object"}
	}
	return []byte(s[start : end+1]), nil
}

func decodeFindings(text string) ([]Candidate, error) {
	obj, err := extractJSONObject(text)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Findings *[]Candidate `json:"findings"`
	}
	if err := json.Unmarshal(obj, &payload); err != nil {
		return nil, &ProviderError{Code: "invalid_response", Message: "findings JSON is malformed"}
	}
	if payload.Findings == nil {
		return nil, &ProviderError{Code: "invalid_response", Message: "response is missing findings array"}
	}
	out := *payload.Findings
	for i := range out {
		out[i].Category = NormalizeCategory(out[i].Category)
	}
	return out, nil
}

func classifyTransportError(ctx context.Context, err error) *ProviderError {
	if ctx.Err() == context.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded) {
		return &ProviderError{Code: "timeout", Message: "request timed out"}
	}
	if strings.Contains(strings.ToLower(err.Error()), "timeout") {
		return &ProviderError{Code: "timeout", Message: "request timed out"}
	}
	return &ProviderError{Code: "unavailable", Message: "provider connection failed"}
}

func isRetryableHTTPStatus(status int) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func retryDelay(attempt int, retryAfter string) time.Duration {
	if secs, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && secs > 0 {
		d := time.Duration(secs) * time.Second
		if d > 5*time.Second {
			return 5 * time.Second
		}
		return d
	}
	d := time.Duration(1<<attempt) * 150 * time.Millisecond
	if d > 2*time.Second {
		return 2 * time.Second
	}
	return d
}

func doJSONPost(ctx context.Context, client *http.Client, endpoint string, headers map[string]string, payload any) ([]byte, int64, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, &ProviderError{Code: "invalid_response", Message: "failed encoding request"}
	}
	const maxAttempts = 3
	var totalDur int64
	var lastErr *ProviderError
	for attempt := 0; attempt < maxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
		if err != nil {
			return nil, totalDur, &ProviderError{Code: "unavailable", Message: "failed creating request"}
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		for k, v := range headers {
			if strings.TrimSpace(v) != "" {
				req.Header.Set(k, v)
			}
		}
		start := time.Now()
		resp, err := client.Do(req)
		totalDur += time.Since(start).Milliseconds()
		if err != nil {
			lastErr = classifyTransportError(ctx, err)
			if ctx.Err() != nil || attempt == maxAttempts-1 {
				return nil, totalDur, lastErr
			}
			select {
			case <-ctx.Done():
				return nil, totalDur, classifyTransportError(ctx, ctx.Err())
			case <-time.After(retryDelay(attempt, "")):
				continue
			}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			status := resp.StatusCode
			retryAfter := resp.Header.Get("Retry-After")
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
			_ = resp.Body.Close()
			lastErr = classifyHTTPStatus(status)
			if !isRetryableHTTPStatus(status) || attempt == maxAttempts-1 {
				return nil, totalDur, lastErr
			}
			select {
			case <-ctx.Done():
				return nil, totalDur, classifyTransportError(ctx, ctx.Err())
			case <-time.After(retryDelay(attempt, retryAfter)):
				continue
			}
		}
		body, err := readBounded(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, totalDur, err
		}
		return body, totalDur, nil
	}
	return nil, totalDur, lastErr
}

func firstPositiveInt(values ...int) int {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

func modelsURLFromEndpoint(endpoint, suffix string) string {
	trimmed := strings.TrimRight(endpoint, "/")
	for _, tail := range []string{"/chat/completions", "/responses", "/messages", "/api/chat"} {
		if strings.HasSuffix(trimmed, tail) {
			return strings.TrimSuffix(trimmed, tail) + suffix
		}
	}
	return trimmed + suffix
}
