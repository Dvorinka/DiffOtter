package review

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func validResult() Result {
	return Result{
		SchemaVersion: SchemaVersion,
		RunID:         "run_test",
		Snapshot: snapshot.Ref{
			Source:      "git",
			Mode:        snapshot.ModeBase,
			Base:        "base-commit",
			Head:        "head-commit",
			PatchDigest: "sha256:test",
		},
		State:          StateCompleted,
		Verdict:        VerdictNeedsAttention,
		Coverage:       Coverage{FilesSeen: 1, FilesAnalyzed: 1, Skipped: []SkippedFile{}},
		PolicyRevision: "policy_test",
		Findings: []Finding{
			{
				ID:       "finding_1",
				Severity: SeverityWarning,
				Category: "correctness",
				Message:  "A real issue.",
				Evidence: []Evidence{
					{Path: "a.go", Side: SideNew, StartLine: 1, EndLine: 1},
				},
			},
		},
		Publication: Publication{State: PublicationNotRequested},
	}
}

func TestFixturesAreValidAndRoundTrip(t *testing.T) {
	for _, name := range []string{"result.example.json", "result.incomplete.json"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			var want Result
			if err := json.Unmarshal(data, &want); err != nil {
				t.Fatalf("fixture JSON: %v", err)
			}
			if err := Validate(want); err != nil {
				t.Fatalf("fixture validation: %v", err)
			}

			var encoded bytes.Buffer
			if err := EncodeJSON(&encoded, want); err != nil {
				t.Fatalf("EncodeJSON: %v", err)
			}
			var got Result
			if err := json.Unmarshal(encoded.Bytes(), &got); err != nil {
				t.Fatalf("encoded JSON: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("round trip mismatch:\ngot:  %+v\nwant: %+v", got, want)
			}
		})
	}
}

func TestEncodeJSONNormalizesNilSlices(t *testing.T) {
	r := validResult()
	r.Verdict = VerdictClean
	r.Findings = nil
	r.Coverage = Coverage{FilesSeen: 0, FilesAnalyzed: 0, Skipped: nil}
	if err := Validate(r); err != nil {
		t.Fatalf("valid clean result rejected: %v", err)
	}

	var buf bytes.Buffer
	if err := EncodeJSON(&buf, r); err != nil {
		t.Fatalf("EncodeJSON: %v", err)
	}
	text := buf.String()
	if !strings.Contains(text, `"findings": []`) {
		t.Fatalf("findings not normalized to empty array:\n%s", text)
	}
	if !strings.Contains(text, `"skipped": []`) {
		t.Fatalf("skipped not normalized to empty array:\n%s", text)
	}
	if strings.Contains(text, `null`) {
		t.Fatalf("encoded result contains null:\n%s", text)
	}
}

func TestValidNonCompletedAndInfoResults(t *testing.T) {
	t.Run("incomplete result", func(t *testing.T) {
		r := validResult()
		r.State = StateIncomplete
		r.Verdict = VerdictUnknown
		r.IncompleteReasons = []string{"provider timeout"}
		r.Coverage = Coverage{
			FilesSeen:     2,
			FilesAnalyzed: 1,
			Skipped:       []SkippedFile{{Path: "b.go", Reason: "budget"}},
		}
		if err := Validate(r); err != nil {
			t.Fatalf("incomplete result rejected: %v", err)
		}
	})

	t.Run("failed result", func(t *testing.T) {
		r := validResult()
		r.State = StateFailed
		r.Verdict = VerdictUnknown
		r.IncompleteReasons = []string{"provider error"}
		if err := Validate(r); err != nil {
			t.Fatalf("failed result rejected: %v", err)
		}
	})

	t.Run("info-only clean result", func(t *testing.T) {
		r := validResult()
		r.Verdict = VerdictClean
		r.Findings[0].Severity = SeverityInfo
		if err := Validate(r); err != nil {
			t.Fatalf("info-only clean result rejected: %v", err)
		}
	})
}

func TestValidateRejectsInvalidResults(t *testing.T) {
	tests := []struct {
		name    string
		build   func() Result
		wantSub string
	}{
		{
			name: "unsupported schema version",
			build: func() Result {
				r := validResult()
				r.SchemaVersion = 2
				return r
			},
			wantSub: "schemaVersion 2",
		},
		{
			name: "empty run id",
			build: func() Result {
				r := validResult()
				r.RunID = " "
				return r
			},
			wantSub: "runId is required",
		},
		{
			name: "missing snapshot source",
			build: func() Result {
				r := validResult()
				r.Snapshot.Source = ""
				return r
			},
			wantSub: "snapshot.source is required",
		},
		{
			name: "invalid snapshot mode",
			build: func() Result {
				r := validResult()
				r.Snapshot.Mode = "other"
				return r
			},
			wantSub: "snapshot.mode",
		},
		{
			name: "missing snapshot base",
			build: func() Result {
				r := validResult()
				r.Snapshot.Base = ""
				return r
			},
			wantSub: "snapshot.base is required",
		},
		{
			name: "missing snapshot head",
			build: func() Result {
				r := validResult()
				r.Snapshot.Head = ""
				return r
			},
			wantSub: "snapshot.head is required",
		},
		{
			name: "missing policy revision",
			build: func() Result {
				r := validResult()
				r.PolicyRevision = ""
				return r
			},
			wantSub: "policyRevision is required",
		},
		{
			name: "unknown state",
			build: func() Result {
				r := validResult()
				r.State = "running"
				return r
			},
			wantSub: "state \"running\" is not supported",
		},
		{
			name: "unknown verdict",
			build: func() Result {
				r := validResult()
				r.Verdict = "maybe"
				return r
			},
			wantSub: "verdict \"maybe\" is not supported",
		},
		{
			name: "completed with unknown verdict",
			build: func() Result {
				r := validResult()
				r.Verdict = VerdictUnknown
				return r
			},
			wantSub: "concrete verdict",
		},
		{
			name: "incomplete with concrete verdict",
			build: func() Result {
				r := validResult()
				r.State = StateIncomplete
				r.Verdict = VerdictClean
				r.IncompleteReasons = []string{"stopped"}
				return r
			},
			wantSub: "requires verdict",
		},
		{
			name: "incomplete without reason",
			build: func() Result {
				r := validResult()
				r.State = StateIncomplete
				r.Verdict = VerdictUnknown
				return r
			},
			wantSub: "at least one incomplete reason",
		},
		{
			name: "blank incomplete reason",
			build: func() Result {
				r := validResult()
				r.State = StateIncomplete
				r.Verdict = VerdictUnknown
				r.IncompleteReasons = []string{" "}
				return r
			},
			wantSub: "incompleteReasons[0] is empty",
		},
		{
			name: "completed with reason",
			build: func() Result {
				r := validResult()
				r.IncompleteReasons = []string{"should not be here"}
				return r
			},
			wantSub: "must not include incompleteReasons",
		},
		{
			name: "negative files seen",
			build: func() Result {
				r := validResult()
				r.Coverage = Coverage{FilesSeen: -1, FilesAnalyzed: 0, Skipped: []SkippedFile{}}
				return r
			},
			wantSub: "filesSeen must not be negative",
		},
		{
			name: "analyzed exceeds seen",
			build: func() Result {
				r := validResult()
				r.Coverage.FilesAnalyzed = 2
				return r
			},
			wantSub: "exceeds coverage.filesSeen",
		},
		{
			name: "completed coverage mismatch",
			build: func() Result {
				r := validResult()
				r.Coverage.FilesAnalyzed = 0
				return r
			},
			wantSub: "account for every seen file",
		},
		{
			name: "duplicate skipped path",
			build: func() Result {
				r := validResult()
				r.Coverage = Coverage{
					FilesSeen:     2,
					FilesAnalyzed: 0,
					Skipped: []SkippedFile{
						{Path: "a.go", Reason: "binary"},
						{Path: "a.go", Reason: "budget"},
					},
				}
				return r
			},
			wantSub: "duplicate path",
		},
		{
			name: "empty skipped path",
			build: func() Result {
				r := validResult()
				r.Coverage = Coverage{FilesSeen: 1, FilesAnalyzed: 0, Skipped: []SkippedFile{{Reason: "binary"}}}
				return r
			},
			wantSub: "skipped[0].path is required",
		},
		{
			name: "empty skipped reason",
			build: func() Result {
				r := validResult()
				r.Coverage = Coverage{FilesSeen: 1, FilesAnalyzed: 0, Skipped: []SkippedFile{{Path: "a.go"}}}
				return r
			},
			wantSub: "skipped[0].reason is required",
		},
		{
			name: "warning finding with clean verdict",
			build: func() Result {
				r := validResult()
				r.Verdict = VerdictClean
				return r
			},
			wantSub: "cannot have verdict",
		},
		{
			name: "needs attention without warning or error finding",
			build: func() Result {
				r := validResult()
				r.Findings[0].Severity = SeverityInfo
				return r
			},
			wantSub: "requires at least one warning or error finding",
		},
		{
			name: "duplicate finding id",
			build: func() Result {
				r := validResult()
				r.Findings = append(r.Findings, r.Findings[0])
				return r
			},
			wantSub: "duplicate id",
		},
		{
			name: "empty finding id",
			build: func() Result {
				r := validResult()
				r.Findings[0].ID = ""
				return r
			},
			wantSub: "findings[0].id is required",
		},
		{
			name: "unknown severity",
			build: func() Result {
				r := validResult()
				r.Findings[0].Severity = "major"
				return r
			},
			wantSub: "severity \"major\" is not supported",
		},
		{
			name: "empty category",
			build: func() Result {
				r := validResult()
				r.Findings[0].Category = ""
				return r
			},
			wantSub: "category is required",
		},
		{
			name: "empty message",
			build: func() Result {
				r := validResult()
				r.Findings[0].Message = ""
				return r
			},
			wantSub: "message is required",
		},
		{
			name: "finding without evidence",
			build: func() Result {
				r := validResult()
				r.Findings[0].Evidence = nil
				return r
			},
			wantSub: "at least one anchor",
		},
		{
			name: "empty evidence path",
			build: func() Result {
				r := validResult()
				r.Findings[0].Evidence[0].Path = ""
				return r
			},
			wantSub: "evidence[0].path is required",
		},
		{
			name: "invalid evidence side",
			build: func() Result {
				r := validResult()
				r.Findings[0].Evidence[0].Side = "both"
				return r
			},
			wantSub: "evidence[0].side",
		},
		{
			name: "zero start line",
			build: func() Result {
				r := validResult()
				r.Findings[0].Evidence[0].StartLine = 0
				return r
			},
			wantSub: "startLine must be >= 1",
		},
		{
			name: "end line before start",
			build: func() Result {
				r := validResult()
				r.Findings[0].Evidence[0].StartLine = 5
				r.Findings[0].Evidence[0].EndLine = 4
				return r
			},
			wantSub: "endLine 4 is before startLine 5",
		},
		{
			name: "unknown publication state",
			build: func() Result {
				r := validResult()
				r.Publication.State = "queued"
				return r
			},
			wantSub: "publication.state \"queued\" is not supported",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.build()
			err := Validate(r)
			if err == nil {
				t.Fatalf("Validate succeeded, want error containing %q", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("Validate error = %q, want substring %q", err, tc.wantSub)
			}
			var out bytes.Buffer
			if encErr := EncodeJSON(&out, r); encErr == nil {
				t.Fatal("EncodeJSON accepted invalid result")
			}
			if out.Len() != 0 {
				t.Fatalf("EncodeJSON wrote output for invalid result: %q", out.String())
			}
		})
	}
}

func TestValidateSuppressedFindings(t *testing.T) {
	valid := validResult()
	valid.Findings = []Finding{}
	valid.Verdict = VerdictClean
	valid.Suppressed = []SuppressedFinding{{
		Finding: Finding{
			ID:       "local_1",
			Severity: SeverityError,
			Category: "secret",
			Message:  "key",
			Evidence: []Evidence{{Path: "a.go", Side: SideNew, StartLine: 1, EndLine: 1}},
		},
		Reason: "fixture",
	}}
	if err := Validate(valid); err != nil {
		t.Fatalf("valid suppressed result rejected: %v", err)
	}

	noReason := valid
	noReason.Suppressed = []SuppressedFinding{valid.Suppressed[0]}
	noReason.Suppressed[0].Reason = ""
	if err := Validate(noReason); err == nil || !strings.Contains(err.Error(), "suppressed[0].reason is required") {
		t.Fatalf("missing reason error = %v", err)
	}

	duplicate := validResult()
	duplicate.Findings = []Finding{valid.Suppressed[0].Finding}
	duplicate.Verdict = VerdictNeedsAttention
	duplicate.Suppressed = valid.Suppressed
	if err := Validate(duplicate); err == nil || !strings.Contains(err.Error(), "duplicate id") {
		t.Fatalf("duplicate id error = %v", err)
	}

	badAnchor := valid
	badAnchor.Suppressed = []SuppressedFinding{valid.Suppressed[0]}
	badAnchor.Suppressed[0].Finding.Evidence = nil
	if err := Validate(badAnchor); err == nil || !strings.Contains(err.Error(), "suppressed[0].finding.evidence") {
		t.Fatalf("missing suppressed evidence error = %v", err)
	}
}
