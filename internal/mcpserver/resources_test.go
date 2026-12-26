package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const testResourceMaxBytes = 65536

type resourceFixtureStore struct {
	*api.MemStore
	patch      []byte
	findings   []*store.Finding
	incomplete []string
}

func (s *resourceFixtureStore) GetSnapshot(ctx context.Context, id store.ID) (*store.Snapshot, error) {
	snap, err := s.MemStore.GetSnapshot(ctx, id)
	if err != nil {
		return nil, err
	}
	cp := *snap
	if s.patch != nil {
		cp.Patch = s.patch
	}
	if s.incomplete != nil {
		cp.IncompleteReasons = s.incomplete
	}
	return &cp, nil
}

func (s *resourceFixtureStore) ListFindings(ctx context.Context, runID store.ID) ([]*store.Finding, error) {
	if s.findings != nil {
		return s.findings, nil
	}
	return s.MemStore.ListFindings(ctx, runID)
}

func readResource(t *testing.T, srv *Server, id int, uri string) (string, *rpcError) {
	t.Helper()
	req, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": "resources/read",
		"params": map[string]any{"uri": uri},
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := serveLines(t, srv, string(req)+"\n")
	if len(lines) != 1 {
		t.Fatalf("resources/read %s: got %d lines", uri, len(lines))
	}
	_, _, rpcErr := rpcResult(t, lines[0])
	if rpcErr != nil {
		return "", rpcErr
	}
	var resp struct {
		Result struct {
			Contents []struct {
				URI      string `json:"uri"`
				MimeType string `json:"mimeType"`
				Text     string `json:"text"`
			} `json:"contents"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &resp); err != nil {
		t.Fatalf("decode resource response: %v\n%s", err, lines[0])
	}
	if len(resp.Result.Contents) != 1 || resp.Result.Contents[0].URI != uri {
		t.Fatalf("resource %s contents = %+v", uri, resp.Result.Contents)
	}
	return resp.Result.Contents[0].Text, nil
}

func TestResourceLimitsDocsTruncateWithinBound(t *testing.T) {
	srv, err := NewServer(Config{Store: api.NewDemoStore(), Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	cliText, rpcErr := readResource(t, srv, 1, "diffotter://docs/cli")
	if rpcErr != nil {
		t.Fatalf("docs/cli resource error: %+v", rpcErr)
	}
	if len(cliText) > testResourceMaxBytes {
		t.Fatalf("docs/cli returned %d bytes, want <= %d", len(cliText), testResourceMaxBytes)
	}
	if !utf8.ValidString(cliText) {
		t.Fatal("docs/cli truncated text is not valid UTF-8")
	}
	if !strings.Contains(cliText, "DiffOtter") || !strings.Contains(cliText, "truncated: resource exceeds the 64 KiB limit") {
		t.Fatalf("docs/cli missing content or truncation notice: len=%d tail=%q", len(cliText), cliText[max(0, len(cliText)-160):])
	}
	mcpText, rpcErr := readResource(t, srv, 2, "diffotter://docs/mcp")
	if rpcErr != nil {
		t.Fatalf("docs/mcp resource error: %+v", rpcErr)
	}
	if len(mcpText) > testResourceMaxBytes || strings.Contains(mcpText, "truncated: resource exceeds the 64 KiB limit") {
		t.Fatalf("docs/mcp unexpectedly truncated: len=%d", len(mcpText))
	}
}

func TestResourceLimitsDiffTruncatesJSONSafely(t *testing.T) {
	patch := strings.Repeat("diff --git a/a.go b/a.go\n+é\n", 6000)
	if len(patch) <= testResourceMaxBytes {
		t.Fatalf("test patch too small: %d", len(patch))
	}
	store := &resourceFixtureStore{MemStore: api.NewDemoStore(), patch: []byte(patch)}
	srv, err := NewServer(Config{Store: store, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	text, rpcErr := readResource(t, srv, 1, "diffotter://reviews/run_pr42_latest/diff")
	if rpcErr != nil {
		t.Fatalf("diff resource error: %+v", rpcErr)
	}
	if len(text) > testResourceMaxBytes {
		t.Fatalf("diff resource returned %d bytes, want <= %d", len(text), testResourceMaxBytes)
	}
	if !json.Valid([]byte(text)) {
		t.Fatal("diff resource returned invalid JSON")
	}
	var wrapped struct {
		UntrustedData bool `json:"untrustedData"`
		Content       struct {
			SnapshotID    string `json:"snapshotId"`
			Patch         string `json:"patch"`
			Truncated     bool   `json:"truncated"`
			TotalBytes    int    `json:"totalBytes"`
			ReturnedBytes int    `json:"returnedBytes"`
		} `json:"content"`
	}
	if err := json.Unmarshal([]byte(text), &wrapped); err != nil {
		t.Fatalf("decode diff resource JSON: %v", err)
	}
	if !wrapped.UntrustedData || wrapped.Content.SnapshotID == "" {
		t.Fatalf("diff resource wrapper = %+v", wrapped)
	}
	if !wrapped.Content.Truncated || wrapped.Content.TotalBytes != len(patch) {
		t.Fatalf("diff truncation metadata = %+v, want truncated total=%d", wrapped.Content, len(patch))
	}
	if wrapped.Content.ReturnedBytes != len(wrapped.Content.Patch) || wrapped.Content.ReturnedBytes <= 0 || wrapped.Content.ReturnedBytes >= len(patch) {
		t.Fatalf("returnedBytes=%d patchLen=%d want bounded prefix", wrapped.Content.ReturnedBytes, len(wrapped.Content.Patch))
	}
	if !utf8.ValidString(wrapped.Content.Patch) || !strings.HasPrefix(patch, wrapped.Content.Patch) {
		t.Fatal("diff patch prefix is not a valid UTF-8 prefix of the stored patch")
	}
}

func TestResourceLimitsFindingsTruncateAndEncodedOverLimitError(t *testing.T) {
	findings := make([]*store.Finding, 0, MaxListFindings)
	for i := 0; i < MaxListFindings; i++ {
		evidence := make([]review.Evidence, 8)
		for j := range evidence {
			evidence[j] = review.Evidence{Path: strings.Repeat("p", 120) + "/file.go", Side: review.SideNew, StartLine: j + 1, EndLine: j + 2}
		}
		findings = append(findings, &store.Finding{
			ID: store.ID(fmt.Sprintf("f_res_%03d", i)), RunID: "run_pr42_latest",
			Severity: review.SeverityWarning, Category: "correctness",
			Message: strings.Repeat("m", 600), Evidence: evidence, Disposition: store.DispositionOpen,
		})
	}
	store := &resourceFixtureStore{MemStore: api.NewDemoStore(), findings: findings}
	srv, err := NewServer(Config{Store: store, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	text, rpcErr := readResource(t, srv, 1, "diffotter://reviews/run_pr42_latest/findings")
	if rpcErr != nil {
		t.Fatalf("findings resource error: %+v", rpcErr)
	}
	if len(text) > testResourceMaxBytes || !json.Valid([]byte(text)) {
		t.Fatalf("findings resource invalid or over limit: len=%d valid=%v", len(text), json.Valid([]byte(text)))
	}
	var wrapped struct {
		Content struct {
			Findings   []map[string]any `json:"findings"`
			Count      int              `json:"count"`
			TotalCount int              `json:"totalCount"`
			Truncated  bool             `json:"truncated"`
		} `json:"content"`
	}
	if err := json.Unmarshal([]byte(text), &wrapped); err != nil {
		t.Fatalf("decode findings resource: %v", err)
	}
	if !wrapped.Content.Truncated || wrapped.Content.TotalCount != len(findings) || wrapped.Content.Count != len(wrapped.Content.Findings) || wrapped.Content.Count <= 0 || wrapped.Content.Count >= len(findings) {
		t.Fatalf("findings truncation metadata = %+v, want 0 < count < total", wrapped.Content)
	}

	// A non-truncatable encoded resource over 64 KiB returns a bounded error.
	bigReasons := make([]string, 20)
	for i := range bigReasons {
		bigReasons[i] = strings.Repeat("r", 5000)
	}
	store2 := &resourceFixtureStore{MemStore: api.NewDemoStore(), incomplete: bigReasons}
	srv2, err := NewServer(Config{Store: store2, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	_, rpcErr = readResource(t, srv2, 2, "diffotter://reviews/run_pr42_latest/summary")
	if rpcErr == nil || rpcErr.Code != codeResponseTooBig || !strings.Contains(string(mustJSON(rpcErr)), "resource_too_large") {
		t.Fatalf("encoded summary over limit error = %+v, want resource_too_large", rpcErr)
	}
}
