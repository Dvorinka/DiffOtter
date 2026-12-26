package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

type batchRecordingProvider struct {
	id        string
	calls     int
	requests  []Request
	responder func(call int, req Request) (Response, error)
}

func (p *batchRecordingProvider) ID() string {
	if p.id == "" {
		return "batch-fake"
	}
	return p.id
}

func (p *batchRecordingProvider) Review(ctx context.Context, req Request) (Response, error) {
	p.calls++
	p.requests = append(p.requests, req)
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	if p.responder != nil {
		return p.responder(p.calls, req)
	}
	return Response{}, nil
}

func syntheticFileDiff(path string, hunks ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n", path, path, path, path)
	for _, h := range hunks {
		b.WriteString(h)
		if !strings.HasSuffix(h, "\n") {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func addedHunk(start, count int, prefix string, extraConflict bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", start, count, start, count)
	for i := 0; i < count; i++ {
		if extraConflict && i == 0 {
			b.WriteString("+<<<<<<< HEAD\n")
			continue
		}
		fmt.Fprintf(&b, "+%s line %d %s\n", prefix, start+i, strings.Repeat("x", 2))
	}
	return b.String()
}

func firstAddedAnchor(t *testing.T, req Request) (review.Evidence, bool) {
	t.Helper()
	parsed := patch.Parse(req.Patch)
	for _, f := range parsed {
		for _, line := range f.Added {
			if line.Number > 0 && f.Path != "" {
				return review.Evidence{Path: f.Path, Side: review.SideNew, StartLine: line.Number, EndLine: line.Number}, true
			}
		}
	}
	return review.Evidence{}, false
}

func TestRunProviderBatchesLargeTextDiffWithExactMappingAndDedup(t *testing.T) {
	var patchText strings.Builder
	patchText.WriteString(syntheticFileDiff("a.go",
		addedHunk(1, 5, "alpha", true),
		addedHunk(100, 5, "beta", false),
	))
	patchText.WriteString(syntheticFileDiff("b.go",
		addedHunk(1, 4, "gamma", false),
	))
	allPatch := patchText.String()
	snap := testSnapshot(allPatch,
		snapshot.File{Path: "a.go", Status: snapshot.FileModified, Added: 10},
		snapshot.File{Path: "b.go", Status: snapshot.FileModified, Added: 4},
	)
	maxBytes := 175
	var seenRequests []string
	provider := &batchRecordingProvider{responder: func(call int, req Request) (Response, error) {
		if len(req.Patch) > maxBytes {
			t.Fatalf("request %d is %d bytes, over cap %d", call, len(req.Patch), maxBytes)
		}
		seenRequests = append(seenRequests, string(req.Patch))
		anchor, ok := firstAddedAnchor(t, req)
		if !ok {
			return Response{}, nil
		}
		// Return a duplicate of the first finding on every call so aggregate
		// deduplication is exercised across batches.
		candidate := Candidate{
			Severity: "warning",
			Category: "batch-check",
			Message:  fmt.Sprintf("anchor on %s line %d", anchor.Path, anchor.StartLine),
			Evidence: []review.Evidence{anchor},
		}
		findings := []Candidate{candidate}
		if call == 2 {
			findings = append(findings, candidate)
		}
		return Response{Findings: findings, Usage: &review.Usage{Provider: "batch-fake", InputTokens: 10, OutputTokens: 5, TotalTokens: 15, UsageKnown: true, CostKnown: true, CostUSD: 0.001}}, nil
	}}
	result := Run(context.Background(), snap, Options{Provider: provider, Budgets: Budgets{MaxPatchBytes: maxBytes}})
	validateResult(t, result)
	if provider.calls < 2 {
		t.Fatalf("provider calls = %d, want multiple batches", provider.calls)
	}
	if result.State != review.StateCompleted || result.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("state/verdict = %s/%s reasons=%v", result.State, result.Verdict, result.IncompleteReasons)
	}
	wantLocal := false
	for _, f := range result.Findings {
		if f.Category == "merge-conflict" && f.Evidence[0].Path == "a.go" && f.Evidence[0].StartLine == 1 {
			wantLocal = true
		}
	}
	if !wantLocal {
		t.Fatalf("local deterministic finding missing from aggregate: %+v", result.Findings)
	}
	if len(result.Findings) != provider.calls+1 {
		t.Fatalf("aggregate findings = %d, want %d (local + one provider finding per batch, duplicates dropped): %+v", len(result.Findings), provider.calls+1, result.Findings)
	}
	for i := 1; i < len(result.Findings); i++ {
		prev, cur := result.Findings[i-1], result.Findings[i]
		if prev.Severity == cur.Severity && prev.Evidence[0].Path == cur.Evidence[0].Path && prev.Evidence[0].StartLine > cur.Evidence[0].StartLine {
			t.Fatalf("findings not stably ordered: %+v then %+v", prev, cur)
		}
	}
	if result.Usage == nil || !result.Usage.UsageKnown || !result.Usage.CostKnown || result.Usage.InputTokens != int64(10*provider.calls) {
		t.Fatalf("aggregated usage = %+v", result.Usage)
	}
	if !strings.Contains(strings.Join(result.IncompleteReasons, " "), "") && len(result.IncompleteReasons) != 0 {
		t.Fatalf("unexpected reasons: %v", result.IncompleteReasons)
	}
	// Output is deterministic for identical inputs.
	provider2 := &batchRecordingProvider{responder: func(call int, req Request) (Response, error) {
		anchor, _ := firstAddedAnchor(t, req)
		return Response{Findings: []Candidate{{Severity: "warning", Category: "batch-check", Message: fmt.Sprintf("anchor on %s line %d", anchor.Path, anchor.StartLine), Evidence: []review.Evidence{anchor}}}, Usage: &review.Usage{Provider: "batch-fake", InputTokens: 10, OutputTokens: 5, TotalTokens: 15, UsageKnown: true, CostKnown: true, CostUSD: 0.001}}, nil
	}}
	again := Run(context.Background(), snap, Options{Provider: provider2, Budgets: Budgets{MaxPatchBytes: maxBytes}})
	if !reflect.DeepEqual(result, again) {
		t.Fatalf("batched result changed between identical runs")
	}
	// Exact hunk line mapping survives splitting: the second a.go hunk starts
	// at new line 100.
	joined := strings.Join(seenRequests, "\n")
	if !strings.Contains(joined, "@@ -100,5 +100,5 @@") {
		t.Fatalf("exact hunk header lost during batching: %q", joined)
	}
	if strings.Contains(joined, "a/secret.env") {
		t.Fatalf("prohibited path leaked into provider batch")
	}
}

func TestRunProviderLargeDiffPartialBatchFailureNotClean(t *testing.T) {
	var patchText strings.Builder
	for i := 0; i < 4; i++ {
		patchText.WriteString(syntheticFileDiff(fmt.Sprintf("f%d.go", i), addedHunk(1, 2, fmt.Sprintf("f%d", i), i == 0)))
	}
	snap := testSnapshot(patchText.String(),
		snapshot.File{Path: "f0.go", Status: snapshot.FileModified, Added: 2},
		snapshot.File{Path: "f1.go", Status: snapshot.FileModified, Added: 2},
		snapshot.File{Path: "f2.go", Status: snapshot.FileModified, Added: 2},
		snapshot.File{Path: "f3.go", Status: snapshot.FileModified, Added: 2},
	)
	Provider := &batchRecordingProvider{responder: func(call int, req Request) (Response, error) {
		if call == 2 {
			return Response{}, errors.New("batch two failed")
		}
		anchor, _ := firstAddedAnchor(t, req)
		return Response{Findings: []Candidate{{Severity: "warning", Category: "batch-check", Message: "first batch finding", Evidence: []review.Evidence{anchor}}}}, nil
	}}
	result := Run(context.Background(), snap, Options{Provider: Provider, Budgets: Budgets{MaxPatchBytes: 140}})
	validateResult(t, result)
	if result.State != review.StateFailed || result.Verdict != review.VerdictUnknown {
		t.Fatalf("state/verdict = %s/%s, want failed/unknown", result.State, result.Verdict)
	}
	reason := strings.Join(result.IncompleteReasons, " ")
	if !strings.Contains(reason, "batch 2/") || !strings.Contains(reason, "batch two failed") {
		t.Fatalf("failure reason = %v", result.IncompleteReasons)
	}
	if len(result.Findings) < 1 {
		t.Fatalf("local and earlier-batch findings were discarded: %+v", result.Findings)
	}
	foundLocal := false
	for _, f := range result.Findings {
		if f.Category == "merge-conflict" {
			foundLocal = true
		}
	}
	if !foundLocal {
		t.Fatalf("local deterministic finding missing after partial batch failure")
	}
}

func TestRunProviderLargeDiffHunkTooLargeIsIncompleteNeverClean(t *testing.T) {
	small := syntheticFileDiff("small.go", addedHunk(1, 2, "small", false))
	hugeLine := strings.Repeat("y", 400)
	huge := "diff --git a/huge.txt b/huge.txt\n--- a/huge.txt\n+++ b/huge.txt\n@@ -1,0 +1,1 @@\n+" + hugeLine + "\n"
	snap := testSnapshot(small+huge,
		snapshot.File{Path: "small.go", Status: snapshot.FileModified, Added: 2},
		snapshot.File{Path: "huge.txt", Status: snapshot.FileModified, Added: 1},
	)
	provider := &batchRecordingProvider{}
	result := Run(context.Background(), snap, Options{Provider: provider, Budgets: Budgets{MaxPatchBytes: 180}})
	validateResult(t, result)
	if result.State != review.StateIncomplete || result.Verdict != review.VerdictUnknown {
		t.Fatalf("state/verdict = %s/%s, want incomplete/unknown", result.State, result.Verdict)
	}
	joined := strings.Join(result.IncompleteReasons, " ")
	if !strings.Contains(joined, "provider input limit exceeded") || !strings.Contains(joined, "huge.txt") || !strings.Contains(joined, "limit 180") {
		t.Fatalf("reasons missing explicit oversized hunk path/limit: %v", result.IncompleteReasons)
	}
	if provider.calls == 0 {
		t.Fatalf("available small file was not sent to provider")
	}
	for _, req := range provider.requests {
		if len(req.Patch) > 180 {
			t.Fatalf("request over cap: %d", len(req.Patch))
		}
		if strings.Contains(string(req.Patch), "huge.txt") {
			t.Fatalf("oversized hunk was sent instead of classified")
		}
	}
}

func TestRunProviderLargeDiffRequestBudgetExhaustion(t *testing.T) {
	var patchText strings.Builder
	files := make([]snapshot.File, 0, 26)
	for i := 0; i < 26; i++ {
		path := fmt.Sprintf("f%02d.go", i)
		patchText.WriteString(syntheticFileDiff(path, addedHunk(1, 1, path, false)))
		files = append(files, snapshot.File{Path: path, Status: snapshot.FileModified, Added: 1})
	}
	snap := testSnapshot(patchText.String(), files...)
	provider := &batchRecordingProvider{}
	result := Run(context.Background(), snap, Options{Provider: provider, Budgets: Budgets{MaxPatchBytes: 110}})
	validateResult(t, result)
	if provider.calls > MaxProviderBatchRequests {
		t.Fatalf("provider calls = %d, exceeds request budget %d", provider.calls, MaxProviderBatchRequests)
	}
	if result.State != review.StateIncomplete || result.Verdict != review.VerdictUnknown {
		t.Fatalf("state/verdict = %s/%s, want incomplete/unknown", result.State, result.Verdict)
	}
	joined := strings.Join(result.IncompleteReasons, " ")
	if !strings.Contains(joined, "batch_budget_exhausted") {
		t.Fatalf("missing batch budget reason: %v", result.IncompleteReasons)
	}
}

func TestRunProviderLargeDiffCancellationStopsRemainingBatches(t *testing.T) {
	var patchText strings.Builder
	for i := 0; i < 4; i++ {
		patchText.WriteString(syntheticFileDiff(fmt.Sprintf("c%d.go", i), addedHunk(1, 2, fmt.Sprintf("c%d", i), false)))
	}
	snap := testSnapshot(patchText.String(),
		snapshot.File{Path: "c0.go", Status: snapshot.FileModified, Added: 2},
		snapshot.File{Path: "c1.go", Status: snapshot.FileModified, Added: 2},
		snapshot.File{Path: "c2.go", Status: snapshot.FileModified, Added: 2},
		snapshot.File{Path: "c3.go", Status: snapshot.FileModified, Added: 2},
	)
	ctx, cancel := context.WithCancel(context.Background())
	provider := &batchRecordingProvider{responder: func(call int, req Request) (Response, error) {
		cancel()
		return Response{}, nil
	}}
	result := Run(ctx, snap, Options{Provider: provider, Budgets: Budgets{MaxPatchBytes: 130}})
	validateResult(t, result)
	if provider.calls != 1 {
		t.Fatalf("provider calls after cancellation = %d, want 1", provider.calls)
	}
	if result.State != review.StateFailed || result.Verdict != review.VerdictUnknown {
		t.Fatalf("state/verdict = %s/%s, want failed/unknown", result.State, result.Verdict)
	}
	if !strings.Contains(strings.Join(result.IncompleteReasons, " "), "canceled") {
		t.Fatalf("cancellation reason missing: %v", result.IncompleteReasons)
	}
}

func TestRunProviderLargeDiffSkipsProhibitedAndBinaryPaths(t *testing.T) {
	secret := syntheticFileDiff("secret.env", addedHunk(1, 2, "secret", false))
	normal := syntheticFileDiff("normal.go", addedHunk(1, 2, "normal", false))
	binary := "diff --git a/logo.png b/logo.png\nBinary files a/logo.png and b/logo.png differ\n"
	snap := testSnapshot(secret+normal+binary,
		snapshot.File{Path: "secret.env", Status: snapshot.FileModified, Skipped: true, SkipReason: "prohibited"},
		snapshot.File{Path: "normal.go", Status: snapshot.FileModified, Added: 2},
		snapshot.File{Path: "logo.png", Status: snapshot.FileModified, Binary: true, Skipped: true, SkipReason: "binary"},
	)
	provider := &batchRecordingProvider{}
	result := Run(context.Background(), snap, Options{Provider: provider})
	validateResult(t, result)
	if len(provider.requests) != 1 {
		t.Fatalf("provider requests = %d, want 1", len(provider.requests))
	}
	body := string(provider.requests[0].Patch)
	if strings.Contains(body, "secret.env") || strings.Contains(body, "logo.png") {
		t.Fatalf("skipped/binary path leaked into provider request: %q", body)
	}
	if !strings.Contains(body, "normal.go") {
		t.Fatalf("eligible path missing from provider request: %q", body)
	}
	if result.Coverage.FilesSeen != 3 || result.Coverage.FilesAnalyzed != 1 || len(result.Coverage.Skipped) != 2 {
		t.Fatalf("coverage = %+v", result.Coverage)
	}
	if result.State != review.StateCompleted {
		t.Fatalf("state = %s reasons=%v, want completed with explicit skipped coverage", result.State, result.IncompleteReasons)
	}
}

func TestRunProviderLargeDiffFallbackChain(t *testing.T) {
	var patchText strings.Builder
	patchText.WriteString(syntheticFileDiff("f0.go", addedHunk(1, 3, "f0", false)))
	patchText.WriteString(syntheticFileDiff("f1.go", addedHunk(1, 3, "f1", false)))
	snap := testSnapshot(patchText.String(),
		snapshot.File{Path: "f0.go", Status: snapshot.FileModified, Added: 3},
		snapshot.File{Path: "f1.go", Status: snapshot.FileModified, Added: 3},
	)
	primary := &batchRecordingProvider{id: "primary", responder: func(int, Request) (Response, error) {
		return Response{}, errors.New("primary unavailable")
	}}
	secondary := &batchRecordingProvider{id: "secondary", responder: func(call int, req Request) (Response, error) {
		anchor, _ := firstAddedAnchor(t, req)
		return Response{Findings: []Candidate{{Severity: "warning", Category: "fallback-check", Message: "fallback finding", Evidence: []review.Evidence{anchor}}}}, nil
	}}
	chain, err := NewFallbackProvider(primary, secondary)
	if err != nil {
		t.Fatalf("NewFallbackProvider: %v", err)
	}
	result := Run(context.Background(), snap, Options{Provider: chain, Budgets: Budgets{MaxPatchBytes: 130}})
	validateResult(t, result)
	if result.State != review.StateCompleted {
		t.Fatalf("state = %s reasons=%v", result.State, result.IncompleteReasons)
	}
	if primary.calls < 1 || secondary.calls < 2 || primary.calls > secondary.calls {
		t.Fatalf("primary calls=%d secondary calls=%d, want same batch count >=2", primary.calls, secondary.calls)
	}
	if len(result.Findings) < secondary.calls {
		t.Fatalf("fallback findings missing: %+v", result.Findings)
	}
}

func TestRunPartialSnapshotWithoutFindingsIsNeverClean(t *testing.T) {
	snap := testSnapshot("diff --git a/safe.go b/safe.go\n--- a/safe.go\n+++ b/safe.go\n@@ -1 +1 @@\n-old\n+new\n",
		snapshot.File{Path: "safe.go", Status: snapshot.FileModified, Added: 1},
		snapshot.File{Path: "missing.bin", Status: snapshot.FileModified, Skipped: true, Binary: true, SkipReason: "missing patch: binary (content)"},
	)
	snap.Complete = false
	snap.IncompleteReasons = []string{`missing patch path="missing.bin" reason=binary detail="content"`}
	result := Run(context.Background(), snap, Options{})
	validateResult(t, result)
	if result.State != review.StateIncomplete || result.Verdict != review.VerdictUnknown {
		t.Fatalf("state/verdict = %s/%s, want incomplete/unknown", result.State, result.Verdict)
	}
	if len(result.Findings) != 0 {
		t.Fatalf("unexpected findings: %+v", result.Findings)
	}
	if len(result.IncompleteReasons) == 0 || !strings.Contains(strings.Join(result.IncompleteReasons, " "), "missing.bin") {
		t.Fatalf("missing reasons = %v", result.IncompleteReasons)
	}
	if result.Coverage.FilesSeen != 2 || result.Coverage.FilesAnalyzed != 1 || len(result.Coverage.Skipped) != 1 {
		t.Fatalf("coverage = %+v", result.Coverage)
	}
}

func TestRunPartialSnapshotPreservesLocalAnalysisAndMissingCoverage(t *testing.T) {
	patchText := syntheticFileDiff("available.go",
		"@@ -1,0 +1,2 @@\n+<<<<<<< HEAD\n+plain\n",
	)
	snap := testSnapshot(patchText,
		snapshot.File{Path: "available.go", Status: snapshot.FileAdded, Added: 2, Skipped: true, SkipReason: "missing patch: binary (test)"},
	)
	snap.Complete = false
	snap.IncompleteReasons = []string{`missing patch path="logo.png" reason=binary detail="binary content"`, `missing patch path="missing.txt" reason=unavailable detail="404"`}
	snap.Files = []snapshot.File{
		{Path: "available.go", Status: snapshot.FileAdded, Added: 2},
		{Path: "logo.png", Status: snapshot.FileModified, Skipped: true, Binary: true, SkipReason: "missing patch: binary (binary content)"},
		{Path: "missing.txt", Status: snapshot.FileModified, Skipped: true, SkipReason: "missing patch: unavailable (404)"},
	}
	provider := &batchRecordingProvider{}
	result := Run(context.Background(), snap, Options{Provider: provider})
	validateResult(t, result)
	if provider.calls != 0 {
		t.Fatalf("provider called %d times on incomplete snapshot", provider.calls)
	}
	if result.State != review.StateIncomplete || result.Verdict != review.VerdictUnknown {
		t.Fatalf("state/verdict = %s/%s, want incomplete/unknown", result.State, result.Verdict)
	}
	if len(result.Findings) == 0 || result.Findings[0].Category != "merge-conflict" {
		t.Fatalf("local partial evidence missing: %+v", result.Findings)
	}
	if result.Coverage.FilesSeen != 3 || result.Coverage.FilesAnalyzed != 1 || len(result.Coverage.Skipped) != 2 {
		t.Fatalf("coverage = %+v", result.Coverage)
	}
	joined := strings.Join(result.IncompleteReasons, " ")
	for _, want := range []string{"logo.png", "missing.txt", "binary", "unavailable"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("reasons %q missing %q", joined, want)
		}
	}
}

func TestRunProviderLargeDiffTotalByteBudget(t *testing.T) {
	var patchText strings.Builder
	files := make([]snapshot.File, 0, 5)
	bigLine := strings.Repeat("a", 850*1024)
	for i := 0; i < 5; i++ {
		path := fmt.Sprintf("big%d.txt", i)
		diff := "diff --git a/" + path + " b/" + path + "\n--- a/" + path + "\n+++ b/" + path + "\n@@ -0,0 +1,1 @@\n+" + bigLine + "\n"
		patchText.WriteString(diff)
		files = append(files, snapshot.File{Path: path, Status: snapshot.FileModified, Added: 1})
	}
	snap := testSnapshot(patchText.String(), files...)
	provider := &batchRecordingProvider{}
	result := Run(context.Background(), snap, Options{Provider: provider, Budgets: Budgets{MaxPatchBytes: 1024 * 1024}})
	validateResult(t, result)
	if provider.calls == 0 || provider.calls > MaxProviderBatchRequests {
		t.Fatalf("provider calls = %d", provider.calls)
	}
	total := 0
	for _, req := range provider.requests {
		if len(req.Patch) > 1024*1024 {
			t.Fatalf("request over per-request cap: %d", len(req.Patch))
		}
		total += len(req.Patch)
	}
	if total > MaxProviderBatchBytes {
		t.Fatalf("total provider bytes = %d over global budget %d", total, MaxProviderBatchBytes)
	}
	if result.State != review.StateIncomplete || result.Verdict != review.VerdictUnknown {
		t.Fatalf("state/verdict = %s/%s, want incomplete/unknown", result.State, result.Verdict)
	}
	if !strings.Contains(strings.Join(result.IncompleteReasons, " "), "batch_budget_exhausted") {
		t.Fatalf("missing global byte budget reason: %v", result.IncompleteReasons)
	}
}

func buildProductionSizedTextPatch(targetBytes int) []byte {
	var b strings.Builder
	fileIdx := 0
	for b.Len() < targetBytes {
		path := fmt.Sprintf("pkg%02d/file%02d.go", fileIdx%10, fileIdx)
		const lines = 45
		hunk := fmt.Sprintf("@@ -0,0 +1,%d @@\n", lines)
		b.WriteString("diff --git a/" + path + " b/" + path + "\n--- /dev/null\n+++ b/" + path + "\n")
		b.WriteString(hunk)
		for i := 0; i < lines; i++ {
			if fileIdx == 0 && i == 0 {
				b.WriteString("+<<<<<<< HEAD\n")
				continue
			}
			fmt.Fprintf(&b, "+// synthetic line %d %s\n", i, strings.Repeat("p", 1000))
		}
		fileIdx++
	}
	out := b.String()
	if len(out) < targetBytes {
		out += strings.Repeat("x", targetBytes-len(out))
	}
	return []byte(out[:targetBytes])
}

func TestRunProviderBatchesProductionSizedTextPatch(t *testing.T) {
	const targetBytes = 644901
	patchBytes := buildProductionSizedTextPatch(targetBytes)
	if len(patchBytes) != targetBytes {
		t.Fatalf("fixture bytes = %d, want %d", len(patchBytes), targetBytes)
	}
	parsed := patch.Parse(patchBytes)
	files := make([]snapshot.File, 0, len(parsed))
	for _, f := range parsed {
		if f.Path != "" {
			files = append(files, snapshot.File{Path: f.Path, Status: snapshot.FileAdded, Added: len(f.Added)})
		}
	}
	snap := testSnapshot(string(patchBytes), files...)
	oldIssue := Budgets{}.PatchIssue(patchBytes)
	if oldIssue == "" {
		t.Fatalf("old pre-send cap unexpectedly accepted %d bytes", len(patchBytes))
	}
	provider := &batchRecordingProvider{}
	result := Run(context.Background(), snap, Options{Provider: provider})
	validateResult(t, result)
	if result.State != review.StateCompleted || result.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("state/verdict = %s/%s reasons=%v", result.State, result.Verdict, result.IncompleteReasons)
	}
	if provider.calls < 2 || provider.calls > MaxProviderBatchRequests {
		t.Fatalf("provider calls = %d, want 2..%d", provider.calls, MaxProviderBatchRequests)
	}
	total := 0
	maxRequest := 0
	for _, req := range provider.requests {
		if len(req.Patch) > MaxProviderPatchBytes {
			t.Fatalf("request = %d bytes over strict cap %d", len(req.Patch), MaxProviderPatchBytes)
		}
		total += len(req.Patch)
		if len(req.Patch) > maxRequest {
			maxRequest = len(req.Patch)
		}
	}
	if total > MaxProviderBatchBytes {
		t.Fatalf("total request bytes = %d over %d", total, MaxProviderBatchBytes)
	}
	t.Logf("fixture_bytes=%d old_limit_issue=%q provider_requests=%d max_request_bytes=%d total_request_bytes=%d findings=%d state=%s/%s", len(patchBytes), oldIssue, provider.calls, maxRequest, total, len(result.Findings), result.State, result.Verdict)
}

func TestRunProviderBatchesLoopbackOpenAICompatible(t *testing.T) {
	var patchText strings.Builder
	patchText.WriteString(syntheticFileDiff("a.go", addedHunk(1, 2, "alpha", false)))
	patchText.WriteString(syntheticFileDiff("b.go", addedHunk(1, 2, "beta", false)))
	snap := testSnapshot(patchText.String(),
		snapshot.File{Path: "a.go", Status: snapshot.FileModified, Added: 2},
		snapshot.File{Path: "b.go", Status: snapshot.FileModified, Added: 2},
	)
	var requests int
	var bodies []chatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode provider request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		bodies = append(bodies, req)
		content := ""
		if len(req.Messages) > 1 {
			content = req.Messages[1].Content
		}
		start := strings.Index(content, "<<<DIFF\n")
		end := strings.Index(content, "\nDIFF>>>")
		if start < 0 || end < 0 {
			t.Fatalf("provider prompt missing diff markers")
		}
		batchPatch := []byte(content[start+len("<<<DIFF\n") : end+1])
		anchor, ok := firstAddedAnchor(t, Request{Patch: batchPatch})
		if !ok {
			t.Fatalf("batch patch had no added anchor")
		}
		payload := fmt.Sprintf(`{"findings":[{"severity":"warning","category":"loopback-batch","message":"batch finding %s","evidence":[{"path":%q,"side":"new","startLine":%d,"endLine":%d}]}]}`,
			anchor.Path, anchor.Path, anchor.StartLine, anchor.EndLine)
		response := fmt.Sprintf(`{"choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":11,"completion_tokens":3,"total_tokens":14}}`, payload)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(response))
	}))
	defer server.Close()
	provider, err := NewOpenAICompatible(OpenAIConfig{Endpoint: server.URL, Model: "loopback-model"})
	if err != nil {
		t.Fatalf("NewOpenAICompatible: %v", err)
	}
	result := Run(context.Background(), snap, Options{Provider: provider, Budgets: Budgets{MaxPatchBytes: 140}})
	validateResult(t, result)
	if result.State != review.StateCompleted || result.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("state/verdict = %s/%s reasons=%v", result.State, result.Verdict, result.IncompleteReasons)
	}
	if requests != len(result.Findings) || requests < 2 {
		t.Fatalf("loopback requests=%d findings=%d, want matching >=2", requests, len(result.Findings))
	}
	if result.Usage == nil || !result.Usage.UsageKnown || result.Usage.InputTokens != int64(11*requests) || result.Usage.OutputTokens != int64(3*requests) {
		t.Fatalf("aggregated usage = %+v", result.Usage)
	}
	if result.Usage.CostKnown {
		t.Fatalf("usage without provider cost reported costKnown=true: %+v", result.Usage)
	}
	for _, req := range bodies {
		if len(req.Messages) != 2 || req.Model != "loopback-model" || req.Stream {
			t.Fatalf("unexpected provider request shape: %+v", req)
		}
	}
}
