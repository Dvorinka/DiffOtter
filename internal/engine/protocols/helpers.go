package protocols

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

func extractJSONObject(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "```") {
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			s = s[idx+1:]
		}
		if end := strings.LastIndex(s, "```"); end >= 0 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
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

func doJSONPost(ctx context.Context, client *http.Client, endpoint string, headers map[string]string, payload any) ([]byte, int64, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, &ProviderError{Code: "invalid_response", Message: "failed encoding request"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, 0, &ProviderError{Code: "unavailable", Message: "failed creating request"}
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
	dur := time.Since(start).Milliseconds()
	if err != nil {
		return nil, dur, classifyTransportError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, dur, classifyHTTPStatus(resp.StatusCode)
	}
	body, err := readBounded(resp.Body)
	if err != nil {
		return nil, dur, err
	}
	return body, dur, nil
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
