package exampleadapter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

const syntheticPatch = "diff --git a/main.go b/main.go\n" +
	"--- a/main.go\n" +
	"+++ b/main.go\n" +
	"@@ -1,3 +1,4 @@\n" +
	" package main\n" +
	" \n" +
	"+// TODO: example marker\n" +
	" func main() {}\n"

func newFixtureClient() *Client {
	c := NewClient()
	c.Pulls["octo/hello#7"] = forge.PullState{
		Number:  7,
		Title:   "Synthetic change",
		State:   "open",
		HeadSHA: "head123",
		BaseSHA: "base456",
	}
	c.Patches["octo/hello#7"] = []byte(syntheticPatch)
	c.Issues["octo/hello#3"] = forge.IssueSummary{Number: 3, Title: "Synthetic issue", State: "open"}
	c.Files["octo/hello/docs/notes.txt"] = []byte("synthetic notes\n")
	return c
}

func TestPlanDeliveryClassifiesPullRequest(t *testing.T) {
	c := NewClient()
	body := []byte(`{"action":"opened","installation_id":42,"repository":{"id":1,"full_name":"octo/hello"},"pull_request":{"number":7,"state":"open","draft":false,"baseSha":"base456","headSha":"head123"}}`)
	plan, err := c.PlanDelivery(&forge.Delivery{Forge: ForgeID, Event: "pull_request", DeliveryID: "d-1", Body: body})
	if err != nil {
		t.Fatalf("PlanDelivery returned error: %v", err)
	}
	if plan.Action != forge.ActionReview {
		t.Fatalf("action = %q, want %q", plan.Action, forge.ActionReview)
	}
	if plan.PullRequest == nil || plan.PullRequest.PullRequest.HeadSHA != "head123" {
		t.Fatalf("plan did not carry the parsed pull request: %+v", plan.PullRequest)
	}
}

func TestPlanDeliveryRefusesMalformedEnvelope(t *testing.T) {
	c := NewClient()
	cases := []struct {
		name     string
		delivery *forge.Delivery
	}{
		{"nil delivery", nil},
		{"empty event", &forge.Delivery{Event: "", DeliveryID: "d-1", Body: []byte("{}")}},
		{"empty delivery ID", &forge.Delivery{Event: "pull_request", DeliveryID: "", Body: []byte("{}")}},
		{"empty body", &forge.Delivery{Event: "pull_request", DeliveryID: "d-1", Body: nil}},
		{"malformed JSON", &forge.Delivery{Event: "pull_request", DeliveryID: "d-1", Body: []byte("not json")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := c.PlanDelivery(tc.delivery); !errors.Is(err, forge.ErrInvalidEventPayload) {
				t.Fatalf("error = %v, want ErrInvalidEventPayload", err)
			}
		})
	}
}

func TestPlanDeliveryIgnoresUnsupportedEvent(t *testing.T) {
	c := NewClient()
	plan, err := c.PlanDelivery(&forge.Delivery{Forge: ForgeID, Event: "push", DeliveryID: "d-2", Body: []byte("{}")})
	if err != nil {
		t.Fatalf("PlanDelivery returned error: %v", err)
	}
	if plan.Action != forge.ActionIgnore {
		t.Fatalf("action = %q, want %q", plan.Action, forge.ActionIgnore)
	}
}

func TestFetchPullPatchEnforcesSizeCap(t *testing.T) {
	c := newFixtureClient()
	c.MaxPatchBytes = 16
	_, err := c.FetchPullPatch(context.Background(), 42, "octo", "hello", 7, "", "")
	if !errors.Is(err, forge.ErrPatchTooLarge) {
		t.Fatalf("error = %v, want ErrPatchTooLarge", err)
	}
}

func TestFetchPullPatchFailsClosedOnStaleHead(t *testing.T) {
	c := newFixtureClient()
	_, err := c.FetchPullPatch(context.Background(), 42, "octo", "hello", 7, "base456", "moved999")
	if !errors.Is(err, forge.ErrPullChanged) {
		t.Fatalf("error = %v, want ErrPullChanged", err)
	}
	patch, err := c.FetchPullPatch(context.Background(), 42, "octo", "hello", 7, "base456", "head123")
	if err != nil {
		t.Fatalf("matching pair returned error: %v", err)
	}
	if string(patch) != syntheticPatch {
		t.Fatalf("patch mismatch")
	}
}

func TestFetchFileRefusesTraversalAndCapsSize(t *testing.T) {
	c := newFixtureClient()
	for _, path := range []string{"../secret", "/etc/passwd", "a/../../b", "docs/../notes.txt"} {
		if _, err := c.FetchFile(context.Background(), 42, "octo", "hello", path, 0); err == nil {
			t.Fatalf("path %q was not refused", path)
		}
	}
	if _, err := c.FetchFile(context.Background(), 42, "octo", "hello", "docs/notes.txt", 4); !errors.Is(err, forge.ErrFileTooLarge) {
		t.Fatalf("error = %v, want ErrFileTooLarge", err)
	}
	content, err := c.FetchFile(context.Background(), 42, "octo", "hello", "docs/notes.txt", 1024)
	if err != nil {
		t.Fatalf("FetchFile returned error: %v", err)
	}
	if content.Path != "docs/notes.txt" || !strings.HasPrefix(content.Digest, "sha256:") {
		t.Fatalf("unexpected file content: %+v", content)
	}
}

func TestPublishingStaysDisabled(t *testing.T) {
	c := newFixtureClient()
	gate := forge.PublishGate{GlobalEnabled: true, RepoEnabled: true, Permissions: map[string]string{"checks": "write"}}
	if _, err := c.ReconcileCheckRun(context.Background(), gate, 42, "octo", "hello", 7, "run-1", "head123", "check", "title", "summary", "neutral"); !errors.Is(err, forge.ErrPublishDisabled) {
		t.Fatalf("ReconcileCheckRun error = %v, want ErrPublishDisabled", err)
	}
	if _, err := c.ReconcilePullReview(context.Background(), gate, 42, "octo", "hello", 7, "run-1", "head123", "body", nil); !errors.Is(err, forge.ErrPublishDisabled) {
		t.Fatalf("ReconcilePullReview error = %v, want ErrPublishDisabled", err)
	}
}

func TestProviderReviewAnchorsSyntheticFinding(t *testing.T) {
	p := NewProvider()
	resp, err := p.Review(context.Background(), engine.Request{Patch: []byte(syntheticPatch)})
	if err != nil {
		t.Fatalf("Review returned error: %v", err)
	}
	if len(resp.Findings) != 1 {
		t.Fatalf("findings = %d, want 1", len(resp.Findings))
	}
	ev := resp.Findings[0].Evidence[0]
	if ev.Path != "main.go" || ev.Side != review.SideNew || ev.StartLine != 3 || ev.EndLine != 3 {
		t.Fatalf("unexpected anchor: %+v", ev)
	}
	if resp.Usage == nil || resp.Usage.UsageKnown {
		t.Fatalf("usage must be recorded as unknown, got %+v", resp.Usage)
	}
}

func TestProviderReviewEmptyAndOversized(t *testing.T) {
	p := NewProvider()
	resp, err := p.Review(context.Background(), engine.Request{Patch: []byte("diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-old\n+new\n")})
	if err != nil {
		t.Fatalf("Review returned error: %v", err)
	}
	if len(resp.Findings) != 0 {
		t.Fatalf("findings = %d, want 0", len(resp.Findings))
	}
	big := make([]byte, engine.MaxProviderPatchBytes+1)
	if _, err := p.Review(context.Background(), engine.Request{Patch: big}); err == nil {
		t.Fatalf("oversized patch was accepted")
	}
}

func ExampleClient() {
	c := newFixtureClient()
	plan, _ := c.PlanDelivery(&forge.Delivery{
		Forge:      ForgeID,
		Event:      "pull_request",
		DeliveryID: "d-1",
		Body:       []byte(`{"action":"opened","installation_id":42,"repository":{"id":1,"full_name":"octo/hello"},"pull_request":{"number":7,"state":"open","baseSha":"base456","headSha":"head123"}}`),
	})
	patch, _ := c.FetchPullPatch(context.Background(), 42, "octo", "hello", 7, "base456", "head123")
	fmt.Println(plan.Action == forge.ActionReview, len(patch) > 0)
	// Output: true true
}
