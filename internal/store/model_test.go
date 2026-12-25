package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func TestWorkspaceValidate(t *testing.T) {
	w := &Workspace{ID: "ws_1", Name: "acme", CreatedAt: time.Now()}
	if err := w.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	days := MinRetentionDays
	w.RetentionDays = &days
	if err := w.Validate(); err != nil {
		t.Fatalf("Validate() with min retention error = %v", err)
	}
	days = MaxRetentionDays
	if err := w.Validate(); err != nil {
		t.Fatalf("Validate() with max retention error = %v", err)
	}
	for _, tc := range []struct {
		name string
		w    *Workspace
	}{
		{"empty id", &Workspace{Name: "acme"}},
		{"empty name", &Workspace{ID: "ws_1"}},
		{"retention below min", &Workspace{ID: "ws_1", Name: "acme", RetentionDays: intPtr(0)}},
		{"retention negative", &Workspace{ID: "ws_1", Name: "acme", RetentionDays: intPtr(-5)}},
		{"retention above max", &Workspace{ID: "ws_1", Name: "acme", RetentionDays: intPtr(MaxRetentionDays + 1)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.w.Validate(); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("Validate() err = %v, want %v", err, ErrInvalidInput)
			}
		})
	}
}

func intPtr(v int) *int { return &v }

func TestRepositoryValidate(t *testing.T) {
	r := &Repository{
		ID:                  "repo_1",
		WorkspaceID:         "ws_1",
		InstallationID:      99,
		ProviderRepository:  "repo_1",
		Owner:               "octo",
		Name:                "example",
		FullName:            "octo/example",
		RepositorySelection: "selected",
		CreatedAt:           time.Now(),
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	for _, tc := range []struct {
		name string
		r    *Repository
	}{
		{"empty id", &Repository{InstallationID: 99, ProviderRepository: "repo_1"}},
		{"zero installation id", &Repository{ID: "repo_1", ProviderRepository: "repo_1"}},
		{"empty provider repository", &Repository{ID: "repo_1", InstallationID: 99}},
		{"bad selection", &Repository{ID: "repo_1", InstallationID: 99, ProviderRepository: "repo_1", RepositorySelection: "all_selected"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.r.Validate(); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("Validate() err = %v, want %v", err, ErrInvalidInput)
			}
		})
	}
}

func TestDeliveryValidate(t *testing.T) {
	d := &Delivery{ID: "del_1", Event: "pull_request", DeliveryID: "dl_1", Body: []byte(`{}`), CreatedAt: time.Now()}
	if err := d.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	for _, tc := range []struct {
		name string
		d    *Delivery
	}{
		{"empty id", &Delivery{Event: "pull_request", DeliveryID: "dl_1"}},
		{"empty event", &Delivery{ID: "del_1", DeliveryID: "dl_1"}},
		{"empty delivery id", &Delivery{ID: "del_1", Event: "pull_request"}},
		{"empty body", &Delivery{ID: "del_1", Event: "pull_request", DeliveryID: "dl_1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.d.Validate(); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("Validate() err = %v, want %v", err, ErrInvalidInput)
			}
		})
	}
}

func TestSnapshotValidate(t *testing.T) {
	s := &Snapshot{
		ID:           "snap_1",
		RepositoryID: "repo_1",
		Mode:         snapshot.ModeWorkingTree,
		Base:         "abc123",
		Head:         "def456",
		PatchDigest:  "sha256:deadbeef",
		Complete:     true,
		CreatedAt:    time.Now(),
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	for _, tc := range []struct {
		name string
		s    *Snapshot
	}{
		{"empty id", &Snapshot{RepositoryID: "repo_1", Mode: snapshot.ModeWorkingTree}},
		{"empty repository id", &Snapshot{ID: "snap_1", Mode: snapshot.ModeWorkingTree}},
		{"bad mode", &Snapshot{ID: "snap_1", RepositoryID: "repo_1", Mode: snapshot.Mode("tree")}},
		{"empty patch digest", &Snapshot{ID: "snap_1", RepositoryID: "repo_1", Mode: snapshot.ModeWorkingTree}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.s.Validate(); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("Validate() err = %v, want %v", err, ErrInvalidInput)
			}
		})
	}
}

func TestRunValidate(t *testing.T) {
	r := &Run{
		ID:             "run_1",
		SnapshotID:     "snap_1",
		PolicyRevision: "local-review-v1",
		State:          review.StateCompleted,
		Verdict:        review.VerdictClean,
		CreatedAt:      time.Now(),
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	for _, tc := range []struct {
		name string
		r    *Run
	}{
		{"empty id", &Run{SnapshotID: "snap_1", PolicyRevision: "r", State: review.StateCompleted, Verdict: review.VerdictClean}},
		{"empty snapshot id", &Run{ID: "run_1", PolicyRevision: "r", State: review.StateCompleted, Verdict: review.VerdictClean}},
		{"bad state", &Run{ID: "run_1", SnapshotID: "snap_1", PolicyRevision: "r", State: review.State("stale"), Verdict: review.VerdictUnknown}},
		{"bad verdict", &Run{ID: "run_1", SnapshotID: "snap_1", PolicyRevision: "r", State: review.StateCompleted, Verdict: review.Verdict("ok")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.r.Validate(); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("Validate() err = %v, want %v", err, ErrInvalidInput)
			}
		})
	}
}

func TestFindingValidate(t *testing.T) {
	f := &Finding{
		ID:        "finding_1",
		RunID:     "run_1",
		Severity:  review.SeverityError,
		Category:  "merge-conflict",
		Message:   "conflict marker added",
		Evidence:  []review.Evidence{{Path: "a.txt", Side: review.SideNew, StartLine: 2, EndLine: 2}},
		CreatedAt: time.Now(),
	}
	if err := f.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	for _, tc := range []struct {
		name string
		f    *Finding
	}{
		{"empty id", &Finding{RunID: "run_1", Severity: review.SeverityError, Category: "c", Message: "m", Evidence: []review.Evidence{{Path: "a.txt", Side: review.SideNew, StartLine: 1, EndLine: 1}}}},
		{"empty run id", &Finding{ID: "finding_1", Severity: review.SeverityError, Category: "c", Message: "m", Evidence: []review.Evidence{{Path: "a.txt", Side: review.SideNew, StartLine: 1, EndLine: 1}}}},
		{"bad severity", &Finding{ID: "finding_1", RunID: "run_1", Severity: review.Severity("fatal"), Category: "c", Message: "m", Evidence: []review.Evidence{{Path: "a.txt", Side: review.SideNew, StartLine: 1, EndLine: 1}}}},
		{"empty category", &Finding{ID: "finding_1", RunID: "run_1", Severity: review.SeverityError, Message: "m", Evidence: []review.Evidence{{Path: "a.txt", Side: review.SideNew, StartLine: 1, EndLine: 1}}}},
		{"no evidence", &Finding{ID: "finding_1", RunID: "run_1", Severity: review.SeverityError, Category: "c", Message: "m"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.f.Validate(); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("Validate() err = %v, want %v", err, ErrInvalidInput)
			}
		})
	}
}

func TestSideValid(t *testing.T) {
	if _, ok := review.SideNew.Valid(); !ok {
		t.Fatal("SideNew.Valid() should be true")
	}
	if _, ok := review.SideOld.Valid(); !ok {
		t.Fatal("SideOld.Valid() should be true")
	}
	if _, ok := review.Side("left").Valid(); ok {
		t.Fatal("Side('left').Valid() should be false")
	}
}

func TestSnapshotModeValid(t *testing.T) {
	if !snapshot.ModeWorkingTree.Valid() || !snapshot.ModeStaged.Valid() || !snapshot.ModeBase.Valid() {
		t.Fatal("all snapshot modes should be valid")
	}
	if snapshot.Mode("tree").Valid() {
		t.Fatal("snapshot.Mode('tree').Valid() should be false")
	}
}

func TestMarshalUnmarshalEvidence(t *testing.T) {
	ev := []review.Evidence{
		{Path: "a.txt", Side: review.SideNew, StartLine: 2, EndLine: 2},
		{Path: "b.txt", Side: review.SideOld, StartLine: 5, EndLine: 7},
	}
	data, err := MarshalEvidence(ev)
	if err != nil {
		t.Fatalf("MarshalEvidence() error = %v", err)
	}
	if !strings.Contains(string(data), "a.txt") || !strings.Contains(string(data), "b.txt") {
		t.Fatalf("MarshalEvidence() = %q, missing paths", data)
	}
	back, err := UnmarshalEvidence(data)
	if err != nil {
		t.Fatalf("UnmarshalEvidence() error = %v", err)
	}
	if len(back) != 2 || back[0].Path != "a.txt" || back[1].Path != "b.txt" ||
		back[0].Side != review.SideNew || back[1].Side != review.SideOld ||
		back[0].StartLine != 2 || back[1].StartLine != 5 || back[1].EndLine != 7 {
		t.Fatalf("UnmarshalEvidence() = %+v", back)
	}
}

func TestUnmarshalEvidenceRejectsBadSide(t *testing.T) {
	data := []byte(`[{"path":"a.txt","side":"left","startLine":1,"endLine":1}]`)
	if _, err := UnmarshalEvidence(data); !strings.Contains(err.Error(), "invalid evidence side") {
		t.Fatalf("UnmarshalEvidence() err = %v, want invalid evidence side", err)
	}
}

func TestNewID(t *testing.T) {
	seen := make(map[ID]struct{}, 100)
	for i := 0; i < 100; i++ {
		id := NewID("test_")
		if !strings.HasPrefix(string(id), "test_") {
			t.Fatalf("NewID() = %q, want prefix test_", id)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("NewID() returned duplicate ID %q on iteration %d", id, i)
		}
		seen[id] = struct{}{}
	}
}
