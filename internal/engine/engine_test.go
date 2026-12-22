package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

type fakeProvider struct {
	id       string
	response Response
	err      error
	calls    int
	request  Request
}

func (p *fakeProvider) ID() string {
	if p.id == "" {
		return "fake-provider"
	}
	return p.id
}

func (p *fakeProvider) Review(ctx context.Context, req Request) (Response, error) {
	p.calls++
	p.request = req
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	return p.response, p.err
}

func testSnapshot(patchText string, files ...snapshot.File) *snapshot.Snapshot {
	return &snapshot.Snapshot{
		Source:      "git",
		Mode:        snapshot.ModeWorkingTree,
		Base:        "base-commit",
		Head:        "head-commit",
		PatchDigest: "sha256:test",
		Complete:    true,
		Patch:       []byte(patchText),
		Files:       files,
	}
}

func validateResult(t *testing.T, result review.Result) {
	t.Helper()
	if err := review.Validate(result); err != nil {
		t.Fatalf("result failed validation: %v\n%+v", err, result)
	}
	var encoded bytes.Buffer
	if err := review.EncodeJSON(&encoded, result); err != nil {
		t.Fatalf("EncodeJSON: %v", err)
	}
}

func TestRunCleanCompletedResult(t *testing.T) {
	snap := testSnapshot(
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n line\n+added safe line\n",
		snapshot.File{Path: "a.go", Status: snapshot.FileModified, Added: 1},
	)
	result := Run(context.Background(), snap, Options{})
	validateResult(t, result)

	if result.State != review.StateCompleted || result.Verdict != review.VerdictClean {
		t.Fatalf("state/verdict = %s/%s", result.State, result.Verdict)
	}
	if result.PolicyRevision != PolicyRevision {
		t.Fatalf("policy revision = %q", result.PolicyRevision)
	}
	if result.Coverage.FilesSeen != 1 || result.Coverage.FilesAnalyzed != 1 || len(result.Coverage.Skipped) != 0 {
		t.Fatalf("coverage = %+v", result.Coverage)
	}
	if result.Findings == nil || len(result.Findings) != 0 {
		t.Fatalf("findings = %#v, want non-nil empty", result.Findings)
	}
	if !strings.HasPrefix(result.RunID, "run_") {
		t.Fatalf("run id = %q", result.RunID)
	}
	again := Run(context.Background(), snap, Options{})
	if again.RunID != result.RunID {
		t.Fatalf("run id changed for same snapshot: %q vs %q", result.RunID, again.RunID)
	}
	if result.IncompleteReasons != nil {
		t.Fatalf("completed result has reasons: %v", result.IncompleteReasons)
	}
}

func TestRunFindingsExactDeterministicChecks(t *testing.T) {
	snap := testSnapshot(
		"diff --git a/b.go b/b.go\n"+
			"--- /dev/null\n"+
			"+++ b/b.go\n"+
			"@@ -0,0 +1,4 @@\n"+
			"+<<<<<<< HEAD\n"+
			"+-----BEGIN PRIVATE KEY-----\n"+
			"+token = \"ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789\"\n"+
			"+plain = 1\n",
		snapshot.File{Path: "b.go", Status: snapshot.FileAdded, Added: 4},
	)
	result := Run(context.Background(), snap, Options{})
	validateResult(t, result)
	if result.Verdict != review.VerdictNeedsAttention {
		t.Fatalf("verdict = %q", result.Verdict)
	}
	if len(result.Findings) != 3 {
		t.Fatalf("findings = %d: %+v", len(result.Findings), result.Findings)
	}
	want := []struct {
		line     int
		category string
		message  string
	}{
		{1, "merge-conflict", "A merge conflict marker is present in added code."},
		{2, "secret", "Private key material was added."},
		{3, "secret", "Possible GitHub token credential was added."},
	}
	for i, finding := range result.Findings {
		if finding.Category != want[i].category || finding.Message != want[i].message {
			t.Fatalf("finding %d = %s / %q, want %+v", i, finding.Category, finding.Message, want[i])
		}
		if finding.Evidence[0].StartLine != want[i].line || finding.Evidence[0].EndLine != want[i].line {
			t.Fatalf("finding %d anchor = %+v", i, finding.Evidence[0])
		}
		if finding.Severity != review.SeverityError {
			t.Fatalf("finding %d severity = %q", i, finding.Severity)
		}
	}
	// Clean lines and non-marker separator must not produce findings.
	clean := Run(context.Background(), testSnapshot(
		"diff --git a/c.go b/c.go\n--- a/c.go\n+++ b/c.go\n@@ -1 +1,2 @@\n x = 1\n+=======\n",
		snapshot.File{Path: "c.go", Status: snapshot.FileModified, Added: 1},
	), Options{})
	validateResult(t, clean)
	if clean.State != review.StateCompleted || clean.Verdict != review.VerdictClean {
		t.Fatalf("clean result = %+v", clean)
	}
}

func TestRunCoverageCountsBinaryAndIncompleteSnapshot(t *testing.T) {
	snap := testSnapshot(
		"diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n+new\n"+
			"diff --git a/logo.png b/logo.png\nBinary files a/logo.png and b/logo.png differ\n",
		snapshot.File{Path: "a.txt", Status: snapshot.FileModified, Added: 1},
		snapshot.File{Path: "logo.png", Status: snapshot.FileModified, Binary: true, Skipped: true, SkipReason: "binary"},
	)
	result := Run(context.Background(), snap, Options{})
	validateResult(t, result)
	if result.Coverage.FilesSeen != 2 || result.Coverage.FilesAnalyzed != 1 {
		t.Fatalf("coverage = %+v", result.Coverage)
	}
	wantSkipped := []review.SkippedFile{{Path: "logo.png", Reason: "binary"}}
	if !reflect.DeepEqual(result.Coverage.Skipped, wantSkipped) {
		t.Fatalf("skipped = %+v, want %+v", result.Coverage.Skipped, wantSkipped)
	}

	provider := &fakeProvider{}
	incompleteSnap := testSnapshot("", snapshot.File{Path: "a.txt", Status: snapshot.FileModified})
	incompleteSnap.Complete = false
	incompleteSnap.IncompleteReasons = []string{"working tree changed during capture"}
	incomplete := Run(context.Background(), incompleteSnap, Options{Provider: provider})
	validateResult(t, incomplete)
	if incomplete.State != review.StateIncomplete || incomplete.Verdict != review.VerdictUnknown {
		t.Fatalf("incomplete state/verdict = %s/%s", incomplete.State, incomplete.Verdict)
	}
	if provider.calls != 0 {
		t.Fatalf("provider called for incomplete snapshot")
	}
	if !reflect.DeepEqual(incomplete.IncompleteReasons, []string{"working tree changed during capture"}) {
		t.Fatalf("reasons = %v", incomplete.IncompleteReasons)
	}
	if incomplete.Coverage.FilesSeen != 1 || incomplete.Coverage.FilesAnalyzed != 0 ||
		len(incomplete.Coverage.Skipped) != 1 || incomplete.Coverage.Skipped[0].Reason != "snapshot_incomplete" {
		t.Fatalf("incomplete coverage = %+v", incomplete.Coverage)
	}
	if incomplete.Snapshot.Mode != snapshot.ModeWorkingTree || incomplete.Snapshot.PatchDigest != "sha256:test" {
		t.Fatalf("incomplete snapshot ref = %+v", incomplete.Snapshot)
	}
}

func TestRunProviderAcceptsResolvedEvidenceAndReportsLoss(t *testing.T) {
	patchText := "diff --git a/a.go b/a.go\n" +
		"--- a/a.go\n" +
		"+++ b/a.go\n" +
		"@@ -2,3 +2,3 @@\n" +
		" keep\n" +
		"-old line\n" +
		"+new line\n" +
		" tail\n"
	snap := testSnapshot(patchText, snapshot.File{Path: "a.go", Status: snapshot.FileModified, Added: 1, Deleted: 1})
	provider := &fakeProvider{response: Response{Findings: []Candidate{
		{
			Severity: "warning",
			Category: "correctness",
			Message:  "New line loses the old guard.",
			Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 3, EndLine: 3}},
		},
		{
			Severity: "info",
			Category: "maintainability",
			Message:  "Old line was the only comment.",
			Evidence: []review.Evidence{{Path: "a.go", Side: review.SideOld, StartLine: 3, EndLine: 3}},
		},
		{
			Severity: "warning",
			Category: "correctness",
			Message:  "Missing path.",
			Evidence: []review.Evidence{{Path: "", Side: review.SideNew, StartLine: 1, EndLine: 1}},
		},
		{
			Severity: "warning",
			Category: "correctness",
			Message:  "Path is outside snapshot.",
			Evidence: []review.Evidence{{Path: "other.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
		},
		{
			Severity: "warning",
			Category: "correctness",
			Message:  "Line is outside visible hunk.",
			Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 99, EndLine: 99}},
		},
		{
			Severity: "warning",
			Category: "correctness",
			Message:  "Unknown side.",
			Evidence: []review.Evidence{{Path: "a.go", Side: "both", StartLine: 3, EndLine: 3}},
		},
		{
			Severity: "warning",
			Category: "correctness",
			Message:  "No evidence at all.",
		},
	}}}
	result := Run(context.Background(), snap, Options{Provider: provider})
	validateResult(t, result)
	if provider.calls != 1 {
		t.Fatalf("provider calls = %d", provider.calls)
	}
	if result.State != review.StateIncomplete || result.Verdict != review.VerdictUnknown {
		t.Fatalf("state/verdict = %s/%s", result.State, result.Verdict)
	}
	if len(result.Findings) != 2 {
		t.Fatalf("valid findings = %+v", result.Findings)
	}
	for _, finding := range result.Findings {
		if !strings.HasPrefix(finding.ID, "provider_") {
			t.Fatalf("provider finding id = %q", finding.ID)
		}
	}
	if len(result.IncompleteReasons) != 1 {
		t.Fatalf("reasons = %v", result.IncompleteReasons)
	}
	reason := result.IncompleteReasons[0]
	for _, want := range []string{"5 finding(s)", "<missing>", "a.go", "other.go"} {
		if !strings.Contains(reason, want) {
			t.Fatalf("reason %q lacks %q", reason, want)
		}
	}
}

func TestRunProviderInfoOnlyIsCleanAndDuplicateDedupes(t *testing.T) {
	snap := testSnapshot(
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -0,0 +1 @@\n+new line\n",
		snapshot.File{Path: "a.go", Status: snapshot.FileAdded, Added: 1},
	)
	candidate := Candidate{
		Severity: "info",
		Category: "clarity",
		Message:  "Consider naming this value.",
		Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
	}
	provider := &fakeProvider{response: Response{Findings: []Candidate{candidate, candidate}}}
	result := Run(context.Background(), snap, Options{Provider: provider})
	validateResult(t, result)
	if result.State != review.StateCompleted || result.Verdict != review.VerdictClean {
		t.Fatalf("state/verdict = %s/%s", result.State, result.Verdict)
	}
	if len(result.Findings) != 1 || result.Findings[0].Severity != review.SeverityInfo {
		t.Fatalf("findings = %+v", result.Findings)
	}
}

func TestRunProviderFailuresAreNotApprovals(t *testing.T) {
	snap := testSnapshot(
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -0,0 +1 @@\n+new line\n",
		snapshot.File{Path: "a.go", Status: snapshot.FileAdded, Added: 1},
	)
	cases := []struct {
		name       string
		provider   *fakeProvider
		wantReason string
	}{
		{
			name:       "transport error",
			provider:   &fakeProvider{err: errors.New("connection refused")},
			wantReason: "provider review failed: connection refused",
		},
		{
			name: "unsupported severity",
			provider: &fakeProvider{response: Response{Findings: []Candidate{{
				Severity: "critical", Category: "security", Message: "bad",
				Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
			}}}},
			wantReason: "unsupported severity",
		},
		{
			name: "missing category",
			provider: &fakeProvider{response: Response{Findings: []Candidate{{
				Severity: "warning", Message: "bad",
				Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
			}}}},
			wantReason: "missing category",
		},
		{
			name: "missing message",
			provider: &fakeProvider{response: Response{Findings: []Candidate{{
				Severity: "warning", Category: "correctness",
				Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
			}}}},
			wantReason: "missing message",
		},
		{
			name:       "empty provider incomplete reason",
			provider:   &fakeProvider{response: Response{IncompleteReasons: []string{" "}}},
			wantReason: "empty incomplete reason",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := Run(context.Background(), snap, Options{Provider: tc.provider})
			validateResult(t, result)
			if result.State != review.StateFailed || result.Verdict != review.VerdictUnknown {
				t.Fatalf("state/verdict = %s/%s", result.State, result.Verdict)
			}
			if len(result.IncompleteReasons) != 1 || !strings.Contains(result.IncompleteReasons[0], tc.wantReason) {
				t.Fatalf("reasons = %v, want substring %q", result.IncompleteReasons, tc.wantReason)
			}
			if result.Coverage.FilesSeen != 1 || result.Coverage.FilesAnalyzed != 1 {
				t.Fatalf("coverage = %+v", result.Coverage)
			}
		})
	}
}

func TestRunProviderFindingLimitAndProviderReasons(t *testing.T) {
	snap := testSnapshot(
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -0,0 +1 @@\n+new line\n",
		snapshot.File{Path: "a.go", Status: snapshot.FileAdded, Added: 1},
	)
	var candidates []Candidate
	for i := 0; i < MaxProviderFindings+1; i++ {
		candidates = append(candidates, Candidate{
			Severity: "warning",
			Category: "correctness",
			Message:  fmt.Sprintf("Distinct issue %d", i),
			Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
		})
	}
	result := Run(context.Background(), snap, Options{Provider: &fakeProvider{
		response: Response{
			Findings:          candidates,
			IncompleteReasons: []string{"provider stopped after one batch"},
		},
	}})
	validateResult(t, result)
	if result.State != review.StateIncomplete || result.Verdict != review.VerdictUnknown {
		t.Fatalf("state/verdict = %s/%s", result.State, result.Verdict)
	}
	if len(result.Findings) != MaxProviderFindings {
		t.Fatalf("accepted findings = %d, want %d", len(result.Findings), MaxProviderFindings)
	}
	joined := strings.Join(result.IncompleteReasons, " | ")
	for _, want := range []string{"limit 50", "provider stopped after one batch"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("reasons %q missing %q", joined, want)
		}
	}
}

func TestRunProviderInputLimitsDoNotCallProvider(t *testing.T) {
	t.Run("oversized patch", func(t *testing.T) {
		large := strings.Repeat("x", MaxProviderPatchBytes+1)
		snap := testSnapshot("diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -0,0 +1 @@\n+"+large+"\n",
			snapshot.File{Path: "a", Status: snapshot.FileAdded})
		provider := &fakeProvider{}
		result := Run(context.Background(), snap, Options{Provider: provider})
		validateResult(t, result)
		if provider.calls != 0 {
			t.Fatalf("provider called %d times for oversized patch", provider.calls)
		}
		if result.State != review.StateIncomplete || result.Verdict != review.VerdictUnknown {
			t.Fatalf("state/verdict = %s/%s", result.State, result.Verdict)
		}
		if len(result.IncompleteReasons) != 1 || !strings.Contains(result.IncompleteReasons[0], "provider input limit exceeded") {
			t.Fatalf("reasons = %v", result.IncompleteReasons)
		}
	})
	t.Run("invalid UTF-8 patch", func(t *testing.T) {
		snap := testSnapshot("diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -0,0 +1 @@\n+\xff\n",
			snapshot.File{Path: "a", Status: snapshot.FileAdded})
		provider := &fakeProvider{}
		result := Run(context.Background(), snap, Options{Provider: provider})
		validateResult(t, result)
		if provider.calls != 0 {
			t.Fatalf("provider called for non-UTF-8 patch")
		}
		if result.State != review.StateIncomplete || !strings.Contains(strings.Join(result.IncompleteReasons, " "), "UTF-8") {
			t.Fatalf("result = %+v", result)
		}
	})
}

func TestRunUnbornSnapshotAndProviderIdentityAffectRunID(t *testing.T) {
	snap := testSnapshot(
		"diff --git a/a.go b/a.go\nnew file mode 100644\n--- /dev/null\n+++ b/a.go\n@@ -0,0 +1 @@\n+new\n",
		snapshot.File{Path: "a.go", Status: snapshot.FileAdded, Added: 1},
	)
	snap.Mode = snapshot.ModeStaged
	snap.Head = ""
	baseID := Run(context.Background(), snap, Options{}).RunID
	withProvider := Run(context.Background(), snap, Options{Provider: &fakeProvider{id: "route-a"}}).RunID
	withOther := Run(context.Background(), snap, Options{Provider: &fakeProvider{id: "route-b"}}).RunID
	if baseID == withProvider || withProvider == withOther || baseID == withOther {
		t.Fatalf("run ids should differ by provider identity: %q %q %q", baseID, withProvider, withOther)
	}
	explicit := Run(context.Background(), snap, Options{RunID: "run_custom"})
	if explicit.RunID != "run_custom" {
		t.Fatalf("explicit run id = %q", explicit.RunID)
	}
	ref := explicit.Snapshot
	if !ref.Unborn || ref.Head != "" || ref.Mode != snapshot.ModeStaged {
		t.Fatalf("unborn ref = %+v", ref)
	}
}

func TestRunAnchorRejectsAddedOldSideAndDeletedNewSide(t *testing.T) {
	snap := testSnapshot(
		"diff --git a/new.go b/new.go\n"+
			"new file mode 100644\n"+
			"--- /dev/null\n"+
			"+++ b/new.go\n"+
			"@@ -0,0 +1 @@\n"+
			"+added\n"+
			"diff --git a/gone.go b/gone.go\n"+
			"deleted file mode 100644\n"+
			"--- a/gone.go\n"+
			"+++ /dev/null\n"+
			"@@ -1 +0,0 @@\n"+
			"-gone\n",
		snapshot.File{Path: "new.go", Status: snapshot.FileAdded, Added: 1},
		snapshot.File{Path: "gone.go", Status: snapshot.FileDeleted, Deleted: 1},
	)
	provider := &fakeProvider{response: Response{Findings: []Candidate{
		{
			Severity: "warning", Category: "correctness", Message: "bad old on added",
			Evidence: []review.Evidence{{Path: "new.go", Side: review.SideOld, StartLine: 1, EndLine: 1}},
		},
		{
			Severity: "warning", Category: "correctness", Message: "bad new on deleted",
			Evidence: []review.Evidence{{Path: "gone.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
		},
		{
			Severity: "warning", Category: "correctness", Message: "valid old on deleted",
			Evidence: []review.Evidence{{Path: "gone.go", Side: review.SideOld, StartLine: 1, EndLine: 1}},
		},
	}}}
	result := Run(context.Background(), snap, Options{Provider: provider})
	validateResult(t, result)
	if result.State != review.StateIncomplete || len(result.Findings) != 1 {
		t.Fatalf("result = %+v", result)
	}
	if result.Findings[0].Evidence[0].Side != review.SideOld || result.Findings[0].Evidence[0].Path != "gone.go" {
		t.Fatalf("accepted finding anchor = %+v", result.Findings[0].Evidence)
	}
}

func TestRunPolicySuppressionAndRevision(t *testing.T) {
	snap := testSnapshot(
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n line\n+<<<<<<< HEAD\n",
		snapshot.File{Path: "a.go", Status: snapshot.FileModified, Added: 1},
	)
	base := Run(context.Background(), snap, Options{})
	validateResult(t, base)
	if base.Verdict != review.VerdictNeedsAttention || len(base.Findings) != 1 || len(base.Suppressed) != 0 {
		t.Fatalf("base result = %+v", base)
	}

	pol := &policy.Policy{
		SchemaVersion: 1,
		Suppressions: []policy.Suppression{
			{Category: "merge-conflict", Path: "*.go", Reason: "generated fixture"},
		},
	}
	result := Run(context.Background(), snap, Options{Policy: pol})
	validateResult(t, result)
	if result.State != review.StateCompleted || result.Verdict != review.VerdictClean {
		t.Fatalf("suppressed state/verdict = %s/%s", result.State, result.Verdict)
	}
	if len(result.Findings) != 0 || len(result.Suppressed) != 1 {
		t.Fatalf("suppressed findings = %+v / %+v", result.Findings, result.Suppressed)
	}
	if result.Suppressed[0].Reason != "generated fixture" ||
		result.Suppressed[0].Finding.ID != base.Findings[0].ID {
		t.Fatalf("suppressed entry = %+v", result.Suppressed[0])
	}
	if result.PolicyRevision != PolicyRevision+"+"+pol.Revision() || result.PolicyRevision == base.PolicyRevision {
		t.Fatalf("policy revision = %q", result.PolicyRevision)
	}
	if result.RunID == base.RunID {
		t.Fatalf("run id must change with policy revision")
	}

	unmatched := &policy.Policy{
		SchemaVersion: 1,
		Suppressions:  []policy.Suppression{{Category: "merge-conflict", Path: "other.go", Reason: "narrow"}},
	}
	kept := Run(context.Background(), snap, Options{Policy: unmatched})
	validateResult(t, kept)
	if kept.Verdict != review.VerdictNeedsAttention || len(kept.Findings) != 1 || len(kept.Suppressed) != 0 {
		t.Fatalf("unmatched policy result = %+v", kept)
	}
}

func TestRunBudgetsOverrideDefaults(t *testing.T) {
	snap := testSnapshot(
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -0,0 +1,2 @@\n+one\n+two\n",
		snapshot.File{Path: "a.go", Status: snapshot.FileAdded, Added: 2},
	)
	candidates := []Candidate{
		{
			Severity: "warning",
			Category: "correctness",
			Message:  "First",
			Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
		},
		{
			Severity: "warning",
			Category: "correctness",
			Message:  "Second",
			Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 2, EndLine: 2}},
		},
	}
	result := Run(context.Background(), snap, Options{
		Provider: &fakeProvider{response: Response{Findings: candidates}},
		Budgets:  Budgets{MaxFindings: 1},
	})
	validateResult(t, result)
	if result.State != review.StateIncomplete || len(result.Findings) != 1 {
		t.Fatalf("custom finding budget result = %+v", result)
	}
	if !strings.Contains(strings.Join(result.IncompleteReasons, " "), "limit 1") {
		t.Fatalf("reasons = %v", result.IncompleteReasons)
	}

	t.Run("patch budget prevents provider call", func(t *testing.T) {
		provider := &fakeProvider{}
		result := Run(context.Background(), snap, Options{
			Provider: provider,
			Budgets:  Budgets{MaxPatchBytes: 16},
		})
		validateResult(t, result)
		if provider.calls != 0 {
			t.Fatalf("provider called %d times over patch budget", provider.calls)
		}
		if result.State != review.StateIncomplete ||
			!strings.Contains(strings.Join(result.IncompleteReasons, " "), "limit 16") {
			t.Fatalf("patch budget result = %+v", result)
		}
	})

	t.Run("budgets affect run id", func(t *testing.T) {
		base := Run(context.Background(), snap, Options{}).RunID
		same := Run(context.Background(), snap, Options{Budgets: Budgets{
			MaxPatchBytes: MaxProviderPatchBytes,
			MaxFindings:   MaxProviderFindings,
		}}).RunID
		if same != base {
			t.Fatalf("explicit defaults changed run id: %q vs %q", same, base)
		}
		changed := Run(context.Background(), snap, Options{Budgets: Budgets{MaxFindings: 5}}).RunID
		if changed == base {
			t.Fatalf("finding budget did not change run id")
		}
		changedPatch := Run(context.Background(), snap, Options{Budgets: Budgets{MaxPatchBytes: 1024}}).RunID
		if changedPatch == base || changedPatch == changed {
			t.Fatalf("patch budget did not change run id")
		}
	})
}

func TestRunPolicySource(t *testing.T) {
	snap := testSnapshot(
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -0,0 +1,2 @@\n+one\n+two\n",
		snapshot.File{Path: "a.go", Status: snapshot.FileAdded, Added: 2},
	)
	if got := Run(context.Background(), snap, Options{}); got.PolicySource != "built-in" {
		t.Fatalf("built-in policy source = %q, want built-in", got.PolicySource)
	}
	pol := &policy.Policy{SchemaVersion: 1}
	if got := Run(context.Background(), snap, Options{Policy: pol}); got.PolicySource != "policy" {
		t.Fatalf("unlabeled policy source = %q, want policy", got.PolicySource)
	}
	const path = "/repo/.diffotter.json"
	if got := Run(context.Background(), snap, Options{Policy: pol, PolicySource: path}); got.PolicySource != path {
		t.Fatalf("labeled policy source = %q, want %q", got.PolicySource, path)
	}
}

func TestRunDeterministicForSameInputs(t *testing.T) {
	snap := testSnapshot(
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -0,0 +1,3 @@\n+one\n+two\n+three\n",
		snapshot.File{Path: "a.go", Status: snapshot.FileAdded, Added: 3},
	)
	pol := &policy.Policy{SchemaVersion: 1}
	options := Options{
		Provider: &fakeProvider{response: Response{Findings: []Candidate{
			{
				Severity: "warning",
				Category: "correctness",
				Message:  "First",
				Evidence: []review.Evidence{{Path: "a.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
			},
		}}},
		Policy:       pol,
		PolicySource: "/repo/.diffotter.json",
		Budgets:      Budgets{MaxFindings: 10, MaxPatchBytes: 1024},
	}
	first := Run(context.Background(), snap, options)
	second := Run(context.Background(), snap, options)
	validateResult(t, first)
	validateResult(t, second)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("run results differ for identical inputs:\nfirst:  %+v\nsecond: %+v", first, second)
	}
	if first.RunID != second.RunID || first.PolicySource != "/repo/.diffotter.json" {
		t.Fatalf("identical inputs produced different ids/sources: %q %q", first.RunID, second.RunID)
	}
}
