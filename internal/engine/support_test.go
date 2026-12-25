package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

type fakeSupportVerifier struct {
	id       string
	calls    int
	lastReq  SupportRequest
	response SupportResponse
	err      error
}

func (f *fakeSupportVerifier) ID() string              { return f.id }
func (f *fakeSupportVerifier) SupportProvider() string { return "fake" }
func (f *fakeSupportVerifier) SupportModel() string    { return "fake-model" }
func (f *fakeSupportVerifier) Verify(_ context.Context, req SupportRequest) (SupportResponse, error) {
	f.calls++
	f.lastReq = req
	if f.err != nil {
		return SupportResponse{}, f.err
	}
	if f.response.Summary.Status == "" && f.response.Findings == nil {
		// Default: mark everything actionable with high confidence.
		out := SupportResponse{Findings: map[string]review.FindingSupport{}}
		provider, model := f.SupportProvider(), f.SupportModel()
		for _, in := range req.Findings {
			out.Findings[in.ID] = review.FindingSupport{
				Provider:    provider,
				Model:       model,
				Status:      review.SupportStatusVerified,
				Assessment:  review.SupportAssessmentActionable,
				Confidence:  0.91,
				Probability: 0.91,
				Advisory:    true,
			}
		}
		out.Summary = review.SupportSummary{
			Provider:        provider,
			Model:           model,
			Status:          review.SupportSummaryCompleted,
			CheckedCount:    len(req.Findings),
			VerifiedCount:   len(req.Findings),
			ActionableCount: len(req.Findings),
			UsageKnown:      true,
			InputTokens:     100,
			OutputTokens:    20,
			TotalTokens:     120,
			CostKnown:       true,
			CostUSD:         0.0004,
			AdvisoryOnly:    true,
		}
		return out, nil
	}
	return f.response, nil
}

func supportTestSnapshot() *snapshot.Snapshot {
	patchText := strings.Join([]string{
		"diff --git a/web/src/banner.ts b/web/src/banner.ts",
		"--- /dev/null",
		"+++ b/web/src/banner.ts",
		"@@ -0,0 +1,4 @@",
		"+export function Banner() {",
		"+  debugger;",
		"+  return null;",
		"+}",
		"diff --git a/app.go b/app.go",
		"--- /dev/null",
		"+++ b/app.go",
		"@@ -0,0 +1,2 @@",
		"+cfg := &tls.Config{InsecureSkipVerify: true}",
		"+println(cfg)",
	}, "\n") + "\n"
	return testSnapshot(patchText, snapshot.File{
		Path:   "web/src/banner.ts",
		Status: snapshot.FileAdded,
		Added:  4,
	}, snapshot.File{
		Path:   "app.go",
		Status: snapshot.FileAdded,
		Added:  2,
	})
}

func TestSupportVerifierAdvisoryOnlyNeverSuppressesOrChangesVerdict(t *testing.T) {
	snap := supportTestSnapshot()
	baseline := Run(context.Background(), snap, Options{})
	validateResult(t, baseline)
	if len(baseline.Findings) == 0 {
		t.Fatal("fixture produced no findings")
	}
	if baseline.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("baseline verdict = %q, want needs_attention", baseline.Verdict)
	}

	// Fake says the highest-severity finding is a likely false positive with
	// 0.99 confidence. It must still remain active with unchanged severity,
	// message, evidence and verdict.
	verifier := &fakeSupportVerifier{id: "fake-support"}
	verifier.response.Findings = map[string]review.FindingSupport{}
	verifier.response.Summary = review.SupportSummary{
		Provider:                 "fake",
		Model:                    "fake-model",
		Status:                   review.SupportSummaryCompleted,
		CheckedCount:             len(baseline.Findings),
		VerifiedCount:            len(baseline.Findings),
		LikelyFalsePositiveCount: len(baseline.Findings),
		UsageKnown:               true,
		InputTokens:              42,
		OutputTokens:             7,
		TotalTokens:              49,
		CostKnown:                false,
		UnknownCostReason:        "fixture cost omitted",
		AdvisoryOnly:             true,
	}
	for _, f := range baseline.Findings {
		verifier.response.Findings[f.ID] = review.FindingSupport{
			Provider:    "fake",
			Model:       "fake-model",
			Status:      review.SupportStatusVerified,
			Assessment:  review.SupportAssessmentLikelyFalsePositive,
			Confidence:  0.99,
			Probability: 0.99,
			Advisory:    true,
		}
	}

	withSupport := Run(context.Background(), snap, Options{SupportVerifier: verifier})
	validateResult(t, withSupport)
	if verifier.calls != 1 {
		t.Fatalf("verifier calls = %d, want 1", verifier.calls)
	}
	if withSupport.State != baseline.State || withSupport.Verdict != baseline.Verdict {
		t.Fatalf("support changed state/verdict: %s/%s vs %s/%s", withSupport.State, withSupport.Verdict, baseline.State, baseline.Verdict)
	}
	if len(withSupport.Findings) != len(baseline.Findings) || len(withSupport.Suppressed) != len(baseline.Suppressed) {
		t.Fatalf("support changed finding counts: %d/%d vs %d/%d", len(withSupport.Findings), len(withSupport.Suppressed), len(baseline.Findings), len(baseline.Suppressed))
	}
	for i, f := range withSupport.Findings {
		bf := baseline.Findings[i]
		if f.ID != bf.ID || f.Severity != bf.Severity || f.Category != bf.Category || f.Message != bf.Message || len(f.Evidence) != len(bf.Evidence) {
			t.Fatalf("support mutated finding %d: %+v vs baseline %+v", i, f, bf)
		}
		if f.Support == nil || f.Support.Status != review.SupportStatusVerified || f.Support.Assessment != review.SupportAssessmentLikelyFalsePositive || !f.Support.Advisory {
			t.Fatalf("finding %s support = %+v", f.ID, f.Support)
		}
	}
	if withSupport.Support == nil || withSupport.Support.Status != review.SupportSummaryCompleted || withSupport.Support.AdvisoryOnly != true {
		t.Fatalf("result support = %+v", withSupport.Support)
	}
	if withSupport.Support.CheckedCount != len(baseline.Findings) || withSupport.Support.LikelyFalsePositiveCount != len(baseline.Findings) {
		t.Fatalf("support summary counts = %+v", withSupport.Support)
	}
	if withSupport.RunID == baseline.RunID {
		t.Fatalf("support verifier did not affect derived run ID")
	}
	// Request contains only bounded active findings with visible excerpts.
	if len(verifier.lastReq.Findings) != len(baseline.Findings) {
		t.Fatalf("support request findings = %d, want %d", len(verifier.lastReq.Findings), len(baseline.Findings))
	}
	for _, in := range verifier.lastReq.Findings {
		if in.ID == "" || in.Path == "" || in.StartLine < 1 {
			t.Fatalf("incomplete support input: %+v", in)
		}
		if len(in.Snippet) > supportSnippetMaxBytes {
			t.Fatalf("snippet too large: %d", len(in.Snippet))
		}
	}
	foundTLS := false
	for _, in := range verifier.lastReq.Findings {
		if strings.Contains(in.Snippet, "InsecureSkipVerify") {
			foundTLS = true
		}
		if len(in.Snippet) > supportSnippetMaxBytes {
			t.Fatalf("snippet too large: %d", len(in.Snippet))
		}
	}
	if !foundTLS {
		t.Fatalf("visible snippets missing anchored InsecureSkipVerify line: %+v", verifier.lastReq.Findings)
	}
}

func TestSupportVerifierZeroFindingsMakesZeroCalls(t *testing.T) {
	patchText := "diff --git a/readme.md b/readme.md\n--- a/readme.md\n+++ b/readme.md\n@@ -1 +1,2 @@\n hello\n+world\n"
	snap := testSnapshot(patchText, snapshot.File{Path: "readme.md", Status: snapshot.FileModified, Added: 1})
	verifier := &fakeSupportVerifier{id: "fake-support"}
	res := Run(context.Background(), snap, Options{SupportVerifier: verifier})
	validateResult(t, res)
	if len(res.Findings) != 0 {
		t.Fatalf("fixture unexpectedly produced findings: %+v", res.Findings)
	}
	if verifier.calls != 0 {
		t.Fatalf("verifier calls = %d, want 0 for clean PR", verifier.calls)
	}
	if res.Support == nil || res.Support.Status != review.SupportSummaryCompleted || res.Support.CheckedCount != 0 || !res.Support.AdvisoryOnly {
		t.Fatalf("zero-finding support summary = %+v", res.Support)
	}
	if res.Support.UsageKnown || res.Support.UnknownUsageReason == "" || res.Support.CostKnown || res.Support.UnknownCostReason == "" {
		t.Fatalf("zero-finding unknown usage/cost not explicit: %+v", res.Support)
	}
	// Support identity is included in derived run ID only when configured.
	baseline := Run(context.Background(), snap, Options{})
	if baseline.RunID == res.RunID {
		t.Fatal("zero-finding support verifier did not affect derived run ID")
	}
}

func TestSupportVerifierOutageStaysAdvisoryAndRunStaysCompleted(t *testing.T) {
	snap := supportTestSnapshot()
	baseline := Run(context.Background(), snap, Options{})
	verifier := &fakeSupportVerifier{id: "fake-support", err: errors.New("provider unavailable: secret-ish")}
	res := Run(context.Background(), snap, Options{SupportVerifier: verifier})
	validateResult(t, res)
	if res.State != review.StateCompleted || res.Verdict != baseline.Verdict {
		t.Fatalf("support outage changed run outcome: %s/%s, want completed/%s", res.State, res.Verdict, baseline.Verdict)
	}
	if len(res.Findings) != len(baseline.Findings) {
		t.Fatalf("support outage removed findings: %d vs %d", len(res.Findings), len(baseline.Findings))
	}
	if res.Support == nil || res.Support.Status != review.SupportSummaryUnavailable || res.Support.UnavailableCount != len(baseline.Findings) || !res.Support.AdvisoryOnly {
		t.Fatalf("outage support summary = %+v", res.Support)
	}
	if len(res.Support.Errors) != 1 || res.Support.Errors[0] != "unavailable" {
		t.Fatalf("outage errors = %v", res.Support.Errors)
	}
	for _, f := range res.Findings {
		if f.Support == nil || f.Support.Status != review.SupportStatusUnavailable || f.Support.Reason != "unavailable" || !f.Support.Advisory {
			t.Fatalf("outage finding support = %+v", f.Support)
		}
	}
}

func TestSupportVerifierNotCalledOnIncompleteRun(t *testing.T) {
	snap := supportTestSnapshot()
	snap.Complete = false
	snap.IncompleteReasons = []string{"patch truncated"}
	verifier := &fakeSupportVerifier{id: "fake-support"}
	res := Run(context.Background(), snap, Options{SupportVerifier: verifier})
	validateResult(t, res)
	if res.State != review.StateIncomplete || res.Support != nil {
		t.Fatalf("incomplete run state=%s support=%+v", res.State, res.Support)
	}
	if verifier.calls != 0 {
		t.Fatalf("verifier calls = %d, want 0", verifier.calls)
	}

	// Provider-declared incomplete reasons also skip support and stay incomplete.
	provider := &fakeProvider{id: "provider", response: Response{IncompleteReasons: []string{"provider reported partial review"}}}
	verifier2 := &fakeSupportVerifier{id: "fake-support"}
	res2 := Run(context.Background(), supportTestSnapshot(), Options{Provider: provider, SupportVerifier: verifier2})
	validateResult(t, res2)
	if res2.State != review.StateIncomplete || res2.Support != nil || verifier2.calls != 0 {
		t.Fatalf("incomplete provider run state=%s support=%+v calls=%d", res2.State, res2.Support, verifier2.calls)
	}
}

func TestExtractFindingSnippetBoundsAndSides(t *testing.T) {
	patchText := strings.Join([]string{
		"diff --git a/app.go b/app.go",
		"--- a/app.go",
		"+++ b/app.go",
		"@@ -10,4 +10,5 @@",
		" ctx1",
		"-old line",
		"+new line",
		"+second new",
		" ctx2",
		" ctx3",
	}, "\n") + "\n"
	parsed := patch.Parse([]byte(patchText))
	snippet := ExtractFindingSnippet(parsed, review.Evidence{Path: "app.go", Side: review.SideNew, StartLine: 12, EndLine: 12}, 1, 1200)
	if !strings.Contains(snippet, "+second new") || !strings.Contains(snippet, "ctx2") || !strings.Contains(snippet, "+new line") {
		t.Fatalf("new-side snippet = %q", snippet)
	}
	oldSnippet := ExtractFindingSnippet(parsed, review.Evidence{Path: "app.go", Side: review.SideOld, StartLine: 11, EndLine: 11}, 1, 1200)
	if !strings.Contains(oldSnippet, "-old line") {
		t.Fatalf("old-side snippet = %q", oldSnippet)
	}
	bounded := ExtractFindingSnippet(parsed, review.Evidence{Path: "app.go", Side: review.SideNew, StartLine: 12, EndLine: 12}, 1, 12)
	if len(bounded) > 12 {
		t.Fatalf("bounded snippet bytes = %d, want <= 12", len(bounded))
	}
	if got := ExtractFindingSnippet(parsed, review.Evidence{Path: "missing.go", Side: review.SideNew, StartLine: 1, EndLine: 1}, 1, 1200); got != "" {
		t.Fatalf("missing file snippet = %q", got)
	}
}
