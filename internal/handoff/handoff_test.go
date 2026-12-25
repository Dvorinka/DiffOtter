package handoff

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func testRepository() *store.Repository {
	return &store.Repository{
		ID:          "r1",
		Forge:       "github",
		Owner:       "octo",
		Name:        "example",
		FullName:    "octo/example",
		WorkspaceID: "w1",
	}
}

func testSnapshot() *store.Snapshot {
	return &store.Snapshot{
		ID:           "s1",
		RepositoryID: "r1",
		Base:         "1111111111111111111111111111111111111111",
		Head:         "2222222222222222222222222222222222222222",
		Mode:         snapshot.ModeBase,
		PatchDigest:  "sha256:abcd",
		Complete:     true,
	}
}

func testRun() *store.Run {
	return &store.Run{
		ID:             "run1",
		SnapshotID:     "s1",
		PolicyRevision: "local-review-v1",
		State:          review.StateCompleted,
		Verdict:        review.VerdictNeedsAttention,
	}
}

func acceptedFinding(id, severity, category, path string) *store.Finding {
	return &store.Finding{
		ID:          store.ID(id),
		RunID:       "run1",
		Severity:    review.Severity(severity),
		Category:    category,
		Message:     "test message for " + id,
		Evidence:    []review.Evidence{{Path: path, Side: review.SideNew, StartLine: 1, EndLine: 1}},
		Disposition: store.DispositionAccepted,
	}
}

func openFinding(id, path string) *store.Finding {
	return &store.Finding{
		ID:          store.ID(id),
		RunID:       "run1",
		Severity:    review.SeverityWarning,
		Category:    "test",
		Message:     "open finding " + id,
		Evidence:    []review.Evidence{{Path: path, Side: review.SideNew, StartLine: 1, EndLine: 1}},
		Disposition: store.DispositionOpen,
	}
}

func TestBuildOnlyAcceptedFindings(t *testing.T) {
	findings := []*store.Finding{
		acceptedFinding("f1", "error", "correctness", "a.go"),
		acceptedFinding("f2", "warning", "security", "b.go"),
		openFinding("f3", "c.go"),
		{
			ID:          "f4",
			RunID:       "run1",
			Severity:    review.SeverityInfo,
			Category:    "style",
			Message:     "dismissed finding",
			Evidence:    []review.Evidence{{Path: "d.go", Side: review.SideNew, StartLine: 1, EndLine: 1}},
			Disposition: store.DispositionDismissed,
		},
	}
	b, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        testRun(),
		Findings:   findings,
		Now:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(b.Findings) != 2 {
		t.Fatalf("expected 2 accepted findings, got %d", len(b.Findings))
	}
	for _, f := range b.Findings {
		if f.ID == "f3" || f.ID == "f4" {
			t.Errorf("non-accepted finding %s leaked into bundle", f.ID)
		}
	}
	// Errors sort before warnings.
	if b.Findings[0].Severity != "error" {
		t.Errorf("expected error first, got %s", b.Findings[0].Severity)
	}
	if b.Findings[1].Severity != "warning" {
		t.Errorf("expected warning second, got %s", b.Findings[1].Severity)
	}
}

func TestBuildRefusesNoAcceptedFindings(t *testing.T) {
	_, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        testRun(),
		Findings:   []*store.Finding{openFinding("f1", "a.go")},
	})
	if err == nil {
		t.Fatal("expected error for no accepted findings")
	}
	if !strings.Contains(err.Error(), "no accepted findings") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestBuildRefusesNonCompletedRun(t *testing.T) {
	run := testRun()
	run.State = review.StatePending
	_, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        run,
		Findings:   []*store.Finding{acceptedFinding("f1", "error", "test", "a.go")},
	})
	if err == nil {
		t.Fatal("expected error for pending run")
	}
}

func TestBuildRefusesIncompleteSnapshot(t *testing.T) {
	snap := testSnapshot()
	snap.Complete = false
	snap.IncompleteReasons = []string{"patch truncated"}
	_, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   snap,
		Run:        testRun(),
		Findings:   []*store.Finding{acceptedFinding("f1", "error", "test", "a.go")},
	})
	if err == nil {
		t.Fatal("expected error for incomplete snapshot")
	}
}

func TestBuildRefusesMissingHead(t *testing.T) {
	snap := testSnapshot()
	snap.Head = ""
	_, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   snap,
		Run:        testRun(),
		Findings:   []*store.Finding{acceptedFinding("f1", "error", "test", "a.go")},
	})
	if err == nil {
		t.Fatal("expected error for missing head")
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	b, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        testRun(),
		Findings:   []*store.Finding{acceptedFinding("f1", "error", "correctness", "a.go")},
		Now:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	raw, err := Encode(b)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	decoded, err := Decode(raw)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if decoded.Digest != b.Digest {
		t.Errorf("digest mismatch: %s vs %s", decoded.Digest, b.Digest)
	}
	if decoded.Snapshot.Head != b.Snapshot.Head {
		t.Errorf("head mismatch: %s vs %s", decoded.Snapshot.Head, b.Snapshot.Head)
	}
	if len(decoded.Findings) != len(b.Findings) {
		t.Errorf("findings count mismatch: %d vs %d", len(decoded.Findings), len(b.Findings))
	}
}

func TestDecodeDetectsTampering(t *testing.T) {
	b, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        testRun(),
		Findings:   []*store.Finding{acceptedFinding("f1", "error", "correctness", "a.go")},
		Now:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	raw, err := Encode(b)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}

	// Tamper with the head SHA in the raw JSON.
	tampered := strings.Replace(string(raw), b.Snapshot.Head, "3333333333333333333333333333333333333333", 1)
	_, err = Decode([]byte(tampered))
	if err == nil {
		t.Fatal("expected checksum mismatch for tampered head")
	}

	// Tamper with a finding message.
	tampered2 := strings.Replace(string(raw), "test message for f1", "evil injected message", 1)
	_, err = Decode([]byte(tampered2))
	if err == nil {
		t.Fatal("expected checksum mismatch for tampered message")
	}
}

func TestDecodeRejectsMalformed(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"not json", "not json at all"},
		{"wrong schema", `{"schemaVersion":99}`},
		{"missing digest", `{"schemaVersion":1,"snapshot":{"head":"abc"},"repository":{"fullName":"o/r"}}`},
		{"missing head", `{"schemaVersion":1,"integrityDigest":"sha256:x","repository":{"fullName":"o/r"}}`},
		{"missing repo", `{"schemaVersion":1,"integrityDigest":"sha256:x","snapshot":{"head":"abc"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode([]byte(tc.raw))
			if err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestDecodeRejectsUnknownFields(t *testing.T) {
	b, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        testRun(),
		Findings:   []*store.Finding{acceptedFinding("f1", "error", "correctness", "a.go")},
		Now:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	raw, err := Encode(b)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	// Inject an unknown field.
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m["unexpectedField"] = "evil"
	tampered, _ := json.Marshal(m)
	_, err = Decode(tampered)
	if err == nil {
		t.Fatal("expected error for unknown field")
	}
}

func TestVerifyFresh(t *testing.T) {
	b, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        testRun(),
		Findings:   []*store.Finding{acceptedFinding("f1", "error", "correctness", "a.go")},
		Now:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	res := Verify(b, "2222222222222222222222222222222222222222", "octo/example")
	if !res.OK {
		t.Errorf("expected verified, got %s: %s", res.Status, res.Detail)
	}
	if res.Status != "verified" {
		t.Errorf("expected status verified, got %s", res.Status)
	}
}

func TestVerifyStaleHead(t *testing.T) {
	b, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        testRun(),
		Findings:   []*store.Finding{acceptedFinding("f1", "error", "correctness", "a.go")},
		Now:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	res := Verify(b, "3333333333333333333333333333333333333333", "octo/example")
	if res.OK {
		t.Error("expected refusal for stale head")
	}
	if res.Status != "stale" {
		t.Errorf("expected status stale, got %s", res.Status)
	}
}

func TestVerifyRepositoryMismatch(t *testing.T) {
	b, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        testRun(),
		Findings:   []*store.Finding{acceptedFinding("f1", "error", "correctness", "a.go")},
		Now:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	res := Verify(b, "2222222222222222222222222222222222222222", "other/repo")
	if res.OK {
		t.Error("expected refusal for repository mismatch")
	}
	if res.Status != "repository_mismatch" {
		t.Errorf("expected status repository_mismatch, got %s", res.Status)
	}
}

func TestVerifyNoCurrentHead(t *testing.T) {
	b, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        testRun(),
		Findings:   []*store.Finding{acceptedFinding("f1", "error", "correctness", "a.go")},
		Now:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	res := Verify(b, "", "")
	if res.OK {
		t.Error("expected refusal when no current head")
	}
	if res.Status != "no_current_head" {
		t.Errorf("expected status no_current_head, got %s", res.Status)
	}
}

func TestDeterministicEncoding(t *testing.T) {
	input := BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        testRun(),
		Findings: []*store.Finding{
			acceptedFinding("f2", "warning", "security", "b.go"),
			acceptedFinding("f1", "error", "correctness", "a.go"),
		},
		Now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	b1, err := Build(input)
	if err != nil {
		t.Fatalf("Build 1: %v", err)
	}
	b2, err := Build(input)
	if err != nil {
		t.Fatalf("Build 2: %v", err)
	}
	raw1, _ := Encode(b1)
	raw2, _ := Encode(b2)
	if string(raw1) != string(raw2) {
		t.Error("encoding is not deterministic")
	}
	if b1.Digest != b2.Digest {
		t.Error("digest is not deterministic")
	}
}

func TestBundleSizeBound(t *testing.T) {
	// Build a bundle with many findings to approach the size bound.
	findings := make([]*store.Finding, 0, MaxAcceptedFindings)
	for i := 0; i < MaxAcceptedFindings; i++ {
		findings = append(findings, acceptedFinding(
			"f"+string(rune('a'+i%26))+string(rune('0'+i/26)),
			"warning",
			"category",
			"some/long/path/to/file.go",
		))
	}
	b, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        testRun(),
		Findings:   findings,
		Now:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	raw, err := Encode(b)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if len(raw) > MaxBundleBytes {
		t.Errorf("bundle size %d exceeds bound %d", len(raw), MaxBundleBytes)
	}
}

func TestTooManyFindings(t *testing.T) {
	findings := make([]*store.Finding, 0, MaxAcceptedFindings+1)
	for i := 0; i <= MaxAcceptedFindings; i++ {
		findings = append(findings, acceptedFinding(
			"f"+string(rune('a'+i%26))+string(rune('0'+i/26)),
			"warning", "cat", "file.go",
		))
	}
	_, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        testRun(),
		Findings:   findings,
	})
	if err == nil {
		t.Fatal("expected error for too many findings")
	}
}

func TestBuildIncludesFinishingTouches(t *testing.T) {
	run := testRun()
	run.FinishingTouches = []review.FinishingTouchRecipe{
		{
			ID:      "recipe_format-cleanup",
			Name:    "format-cleanup",
			Title:   "Format cleanup",
			Kind:    review.FinishingTouchKindPatch,
			Status:  review.FinishingTouchStatusAvailable,
			Summary: "Trim trailing whitespace. Human approval only; never applied automatically.",
			Files:   []string{"a.go"},
			PatchHunks: []review.FinishingTouchPatchHunk{{
				Path:      "a.go",
				StartLine: 3,
				EndLine:   3,
				Diff:      "--- a/a.go\n+++ b/a.go\n@@ -2,2 +2,2 @@\n context\n-old  \n+old\n",
			}},
		},
	}
	b, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        run,
		Findings:   []*store.Finding{acceptedFinding("f1", "warning", "test", "a.go")},
		Patch:      []byte("diff --git a/a.go b/a.go\n"),
		Version:    "1.0.0",
		Now:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(b.FinishingTouches) != 1 || b.FinishingTouches[0].Name != "format-cleanup" {
		t.Fatalf("bundle finishing touches = %+v", b.FinishingTouches)
	}

	// Round-trip preserves the recipes and the digest covers them.
	raw, err := Encode(b)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(raw)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if len(decoded.FinishingTouches) != 1 {
		t.Fatalf("decoded finishing touches = %d", len(decoded.FinishingTouches))
	}

	// Tampering with the recipes breaks the digest.
	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		t.Fatal(err)
	}
	rawMap["finishingTouches"] = []any{}
	tampered, _ := json.Marshal(rawMap)
	if _, err := Decode(tampered); err == nil {
		t.Fatal("tampered bundle must fail digest verification")
	}
}

func TestBuildWithoutFinishingTouchesUnchanged(t *testing.T) {
	b, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        testRun(),
		Findings:   []*store.Finding{acceptedFinding("f1", "warning", "test", "a.go")},
		Patch:      []byte("diff --git a/a.go b/a.go\n"),
		Version:    "1.0.0",
		Now:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(b.FinishingTouches) != 0 {
		t.Fatalf("bundle finishing touches = %+v, want empty", b.FinishingTouches)
	}
	raw, err := Encode(b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "finishingTouches") {
		t.Fatal("bundle without recipes must omit the finishingTouches field")
	}
}

func TestBuildRefusesInvalidFinishingTouches(t *testing.T) {
	run := testRun()
	run.FinishingTouches = []review.FinishingTouchRecipe{
		{
			ID:      "recipe_bad",
			Name:    "bad",
			Title:   "Bad",
			Kind:    "invalid-kind",
			Status:  review.FinishingTouchStatusAvailable,
			Summary: "invalid",
		},
	}
	_, err := Build(BuildInput{
		Repository: testRepository(),
		Snapshot:   testSnapshot(),
		Run:        run,
		Findings:   []*store.Finding{acceptedFinding("f1", "warning", "test", "a.go")},
		Patch:      []byte("diff --git a/a.go b/a.go\n"),
		Version:    "1.0.0",
		Now:        time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err == nil {
		t.Fatal("Build must refuse invalid finishing touches")
	}
}
