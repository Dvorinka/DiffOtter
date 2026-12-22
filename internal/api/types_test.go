package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInstallationValidate(t *testing.T) {
	now := time.Now().UTC()
	inst := &Installation{
		ID:                  99,
		AccountLogin:        "octo-org",
		AccountType:         "Organization",
		RepositorySelection: RepositorySelectionSelected,
		Permissions: map[string]string{
			"metadata":      "read",
			"contents":      "read",
			"pull_requests": "read",
		},
		AccessState:   InstallationActive,
		LastEventAt:   &now,
		LastSuccessAt: &now,
	}
	if err := inst.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// Invalid: empty account login
	inst2 := *inst
	inst2.AccountLogin = ""
	if err := inst2.Validate(); err == nil {
		t.Fatal("expected validation error for empty account login")
	}

	// Invalid: bad permission value
	inst3 := *inst
	inst3.Permissions = map[string]string{"metadata": "admin"}
	if err := inst3.Validate(); err == nil {
		t.Fatal("expected validation error for bad permission value")
	}

	// Invalid: zero ID
	inst4 := *inst
	inst4.ID = 0
	if err := inst4.Validate(); err == nil {
		t.Fatal("expected validation error for zero ID")
	}
}

func TestRepositoryValidate(t *testing.T) {
	now := time.Now().UTC()
	repo := &Repository{
		ID:                   "r20261221115323.935714",
		WorkspaceID:          "w20261221115323.90976",
		InstallationID:       77,
		ProviderRepositoryID: "900179233",
		Owner:                "octo",
		Name:                 "example",
		FullName:             "octo/example",
		RepositorySelection:  RepositorySelectionSelected,
		AccessState:          RepositoryActive,
		LastEventAt:          &now,
		CreatedAt:            now,
	}
	if err := repo.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// Invalid: empty ID
	repo2 := *repo
	repo2.ID = ""
	if err := repo2.Validate(); err == nil {
		t.Fatal("expected validation error for empty ID")
	}

	// Invalid: bad access state
	repo3 := *repo
	repo3.AccessState = "bogus"
	if err := repo3.Validate(); err == nil {
		t.Fatal("expected validation error for bad access state")
	}
}

func TestSnapshotValidate(t *testing.T) {
	now := time.Now().UTC()
	snap := &Snapshot{
		ID:                "s20261221115352.429814",
		RepositoryID:      "r20261221115352.418924",
		PullRequestNumber: 42,
		Mode:              ModeBase,
		Base:              "1111111111111111111111111111111111111111",
		Head:              "3333333333333333333333333333333333333333",
		PatchDigest:       "sha256:abcd1234",
		Complete:          true,
		CreatedAt:         now,
	}
	if err := snap.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// Invalid: empty base
	snap2 := *snap
	snap2.Base = ""
	if err := snap2.Validate(); err == nil {
		t.Fatal("expected validation error for empty base")
	}

	// Invalid: bad mode
	snap3 := *snap
	snap3.Mode = "bogus"
	if err := snap3.Validate(); err == nil {
		t.Fatal("expected validation error for bad mode")
	}
}

func TestRunValidate(t *testing.T) {
	now := time.Now().UTC()
	run := &Run{
		ID:              "r20261221115354.484652",
		SnapshotID:      "s20261221115352.429814",
		PolicyRevision:  "policy_example",
		State:           StateCompleted,
		Verdict:         VerdictClean,
		CreatedAt:       now,
		CompletedAt:     &now,
		FindingsCount:   0,
		SuppressedCount: 0,
	}
	if err := run.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// Invalid: completed run with unknown verdict
	run2 := *run
	run2.Verdict = VerdictUnknown
	if err := run2.Validate(); err == nil {
		t.Fatal("expected validation error for completed run with unknown verdict")
	}

	// Invalid: non-completed run with concrete verdict
	run3 := *run
	run3.State = StateIncomplete
	run3.Verdict = VerdictClean
	if err := run3.Validate(); err == nil {
		t.Fatal("expected validation error for incomplete run with concrete verdict")
	}

	// Invalid: incomplete run with no reasons
	run4 := *run
	run4.State = StateIncomplete
	run4.Verdict = VerdictUnknown
	run4.IncompleteReasons = nil
	if err := run4.Validate(); err == nil {
		t.Fatal("expected validation error for incomplete run with no reasons")
	}
}

func TestFindingValidate(t *testing.T) {
	finding := &Finding{
		ID:       "f20261221115354.484652",
		RunID:    "r20261221115354.484652",
		Severity: SeverityWarning,
		Category: "correctness",
		Message:  "An entry remains readable at its exact expiry time.",
		Evidence: []Evidence{
			{Path: "internal/cache/store.go", Side: SideNew, StartLine: 14, EndLine: 14},
		},
	}
	if err := finding.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// Invalid: empty evidence
	finding2 := *finding
	finding2.Evidence = nil
	if err := finding2.Validate(); err == nil {
		t.Fatal("expected validation error for empty evidence")
	}

	// Invalid: bad side
	finding3 := *finding
	finding3.Evidence[0].Side = "bogus"
	if err := finding3.Validate(); err == nil {
		t.Fatal("expected validation error for bad side")
	}

	// Invalid: endLine before startLine
	finding4 := *finding
	finding4.Evidence[0].StartLine = 10
	finding4.Evidence[0].EndLine = 5
	if err := finding4.Validate(); err == nil {
		t.Fatal("expected validation error for endLine before startLine")
	}
}

func TestCoverageValidate(t *testing.T) {
	coverage := &Coverage{
		FilesSeen:     2,
		FilesAnalyzed: 1,
		Skipped: []SkippedFile{
			{Path: "assets/logo.png", Reason: "binary"},
		},
	}
	if err := coverage.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// Invalid: filesAnalyzed > filesSeen
	coverage2 := *coverage
	coverage2.FilesAnalyzed = 5
	if err := coverage2.Validate(); err == nil {
		t.Fatal("expected validation error for filesAnalyzed > filesSeen")
	}

	// Invalid: duplicate skipped path
	coverage3 := *coverage
	coverage3.Skipped = []SkippedFile{
		{Path: "a.txt", Reason: "binary"},
		{Path: "a.txt", Reason: "binary"},
	}
	if err := coverage3.Validate(); err == nil {
		t.Fatal("expected validation error for duplicate skipped path")
	}
}

func TestProblemTypes(t *testing.T) {
	notFound := NotFound("/v1/snapshots/abc", "snapshot \"abc\" not found")
	if notFound.Status != 404 || notFound.Title != "Not Found" || notFound.Instance != "/v1/snapshots/abc" {
		t.Fatalf("NotFound = %+v", notFound)
	}
	if notFound.Error() == "" {
		t.Fatal("expected non-empty error message")
	}

	forbidden := Forbidden("/v1/repos/octo/example", "caller lacks workspace access")
	if forbidden.Status != 403 {
		t.Fatalf("Forbidden status = %d", forbidden.Status)
	}

	unauthorized := Unauthorized("/v1/runs/abc", "missing bearer token")
	if unauthorized.Status != 401 {
		t.Fatalf("Unauthorized status = %d", unauthorized.Status)
	}

	if !IsNotFound(notFound) {
		t.Fatal("expected IsNotFound to return true")
	}
	if !IsForbidden(forbidden) {
		t.Fatal("expected IsForbidden to return true")
	}
	if !IsUnauthorized(unauthorized) {
		t.Fatal("expected IsUnauthorized to return true")
	}
}

func TestRoundTripJSON(t *testing.T) {
	now := time.Now().UTC()
	inst := &Installation{
		ID:                  99,
		AccountLogin:        "octo-org",
		AccountType:         "Organization",
		RepositorySelection: RepositorySelectionSelected,
		Permissions: map[string]string{
			"metadata":      "read",
			"contents":      "read",
			"pull_requests": "read",
		},
		AccessState:   InstallationActive,
		LastEventAt:   &now,
		LastSuccessAt: &now,
	}
	data, err := json.Marshal(inst)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var out Installation
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if out.ID != inst.ID || out.AccountLogin != inst.AccountLogin {
		t.Fatalf("round trip mismatch: %+v vs %+v", out, inst)
	}
}

func TestLoadFixtures(t *testing.T) {
	files, err := filepath.Glob("testdata/*.json")
	if err != nil {
		t.Fatalf("glob fixtures: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("no fixture files found")
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		if !json.Valid(data) {
			t.Fatalf("%s is not valid JSON", f)
		}
		t.Logf("fixture %s: valid JSON (%d bytes)", f, len(data))
	}
}
