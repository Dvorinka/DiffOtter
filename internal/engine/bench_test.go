package engine

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func buildLargePRSnapshot(files, linesPerFile int) *snapshot.Snapshot {
	var b strings.Builder
	snapFiles := make([]snapshot.File, 0, files)
	for f := 0; f < files; f++ {
		path := fmt.Sprintf("internal/svc%02d/handler%02d.go", f%10, f)
		fmt.Fprintf(&b, "diff --git a/%s b/%s\n", path, path)
		fmt.Fprintf(&b, "--- /dev/null\n+++ b/%s\n", path)
		fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", linesPerFile)
		b.WriteString("+package svc\n")
		for l := 2; l <= linesPerFile; l++ {
			if f%20 == 0 && l == 10 {
				b.WriteString("+func risky() { _ = &tls.Config{InsecureSkipVerify: true} }\n")
			} else if f%25 == 0 && l == 20 {
				b.WriteString("+func bad() { os.Chmod(\"a\", 0o777) }\n")
			} else {
				fmt.Fprintf(&b, "+func helper%d() int { return %d }\n", l, l)
			}
		}
		snapFiles = append(snapFiles, snapshot.File{
			Path:   path,
			Status: snapshot.FileAdded,
			Added:  linesPerFile,
		})
	}
	raw := []byte(b.String())
	return &snapshot.Snapshot{
		Source:      "git",
		Mode:        snapshot.ModeBase,
		Base:        strings.Repeat("1", 40),
		Head:        strings.Repeat("2", 40),
		PatchDigest: "sha256:large-pr-bench",
		Complete:    true,
		Patch:       raw,
		Files:       snapFiles,
	}
}

func TestEngineRunLargePRDeterminismAndCoverage(t *testing.T) {
	snap := buildLargePRSnapshot(100, 100)
	r1 := Run(context.Background(), snap, Options{})
	r2 := Run(context.Background(), snap, Options{})
	validateResult(t, r1)
	if !reflect.DeepEqual(r1, r2) {
		t.Fatal("large PR engine run was not deterministic")
	}
	if r1.State != review.StateCompleted || r1.Coverage.FilesSeen != 100 || r1.Coverage.FilesAnalyzed != 100 {
		t.Fatalf("unexpected large PR state/coverage: state=%s cov=%+v", r1.State, r1.Coverage)
	}
	if len(r1.Findings) < 8 {
		t.Fatalf("expected seeded findings across 100 files, got %d", len(r1.Findings))
	}
}

func BenchmarkEngineRunLargePR(b *testing.B) {
	snap := buildLargePRSnapshot(100, 100)
	b.SetBytes(int64(len(snap.Patch)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res := Run(context.Background(), snap, Options{})
		if res.State != review.StateCompleted {
			b.Fatalf("unexpected state %s", res.State)
		}
	}
}
