//go:build jeveval

package jev

import (
	"context"
	"os"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

// TestLiveEval is an explicit operator gate and is excluded from normal test
// runs by the jeveval build tag. It makes one live Decisions request only when
// DIFFOTTER_JEV_LIVE_EVAL_KEY is set; it never runs in CI or unit tests.
func TestLiveEval(t *testing.T) {
	key := os.Getenv("DIFFOTTER_JEV_LIVE_EVAL_KEY")
	if key == "" {
		t.Skip("DIFFOTTER_JEV_LIVE_EVAL_KEY not set")
	}
	model := os.Getenv("DIFFOTTER_JEV_LIVE_EVAL_MODEL")
	client, err := NewClient(Config{Model: model, APIKey: key})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	resp, err := client.Verify(context.Background(), engine.SupportRequest{Findings: []engine.SupportFindingInput{{
		ID:        "live_eval_1",
		Path:      "internal/example/client.go",
		Side:      review.SideNew,
		StartLine: 22,
		EndLine:   22,
		Severity:  review.SeverityError,
		Category:  "security",
		Message:   "TLS verification is disabled on the outbound client.",
		Snippet:   "+\t\tInsecureSkipVerify: true,",
	}}})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if resp.Summary.CheckedCount != 1 {
		t.Fatalf("checked = %d, want 1; summary=%+v", resp.Summary.CheckedCount, resp.Summary)
	}
	t.Logf("live jev eval summary: status=%s verified=%d abstained=%d unavailable=%d errors=%v",
		resp.Summary.Status, resp.Summary.VerifiedCount, resp.Summary.AbstainedCount, resp.Summary.UnavailableCount, resp.Summary.Errors)
}
