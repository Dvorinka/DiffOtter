package store

import (
	"strings"
	"testing"
)

func TestComputeFindingFingerprintStableAcrossLines(t *testing.T) {
	a := ComputeFindingFingerprint("Security", "internal\\api\\server.go", "  Missing   CSRF check on route  ")
	b := ComputeFindingFingerprint("security", "internal/api/server.go", "missing csrf check on route")
	if a != b {
		t.Fatalf("expected identical fingerprint, got %q vs %q", a, b)
	}
	c := ComputeFindingFingerprint("security", "internal/api/other.go", "missing csrf check on route")
	if a == c {
		t.Fatalf("expected distinct fingerprint for different path, got %q", a)
	}
	if len(a) != 24 {
		t.Fatalf("expected 24 hex chars, got %d (%q)", len(a), a)
	}
}

func TestDetectStacksChainIndependentAndCycles(t *testing.T) {
	prs := []StackCandidate{
		{Number: 10, BaseRef: "main", HeadRef: "feat/auth-1"},
		{Number: 11, BaseRef: "feat/auth-1", HeadRef: "feat/auth-2"},
		{Number: 12, BaseRef: "feat/auth-2", HeadRef: "feat/auth-3"},
		{Number: 20, BaseRef: "main", HeadRef: "fix/typo"},
		// Cycle should not panic or hang.
		{Number: 30, BaseRef: "cyc/b", HeadRef: "cyc/a"},
		{Number: 31, BaseRef: "cyc/a", HeadRef: "cyc/b"},
	}
	stacks := DetectStacks(prs)
	if len(stacks) != 3 {
		t.Fatalf("got %d stacked PRs, want 3: %+v", len(stacks), stacks)
	}
	for _, want := range []struct {
		num    int
		idx    int
		total  int
		parent int
	}{
		{10, 1, 3, 0},
		{11, 2, 3, 10},
		{12, 3, 3, 11},
	} {
		got, ok := stacks[want.num]
		if !ok {
			t.Fatalf("PR #%d missing from stacks", want.num)
		}
		if got.Index != want.idx || got.Total != want.total || got.ParentPR != want.parent {
			t.Fatalf("PR #%d = %+v, want index=%d total=%d parent=%d", want.num, got, want.idx, want.total, want.parent)
		}
		if !strings.HasPrefix(got.ChainID, "stack-") || len(got.ChainID) != len("stack-")+8 {
			t.Fatalf("PR #%d invalid chainID %q", want.num, got.ChainID)
		}
	}
	if stacks[10].ChainID != stacks[11].ChainID || stacks[11].ChainID != stacks[12].ChainID {
		t.Fatalf("chainID mismatch: %+v", stacks)
	}
	if _, ok := stacks[20]; ok {
		t.Fatalf("independent PR #20 should not be stacked")
	}
	if _, ok := stacks[30]; ok {
		t.Fatalf("cyclic PR #30 should not produce a stack")
	}
}
