package forge

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestValidateFilePath(t *testing.T) {
	valid := []string{"README.md", "docs/usage.md", "src/deep/nested/file.go", "with space.txt", "unicode-é.md"}
	for _, p := range valid {
		if err := ValidateFilePath(p); err != nil {
			t.Errorf("ValidateFilePath(%q) = %v, want nil", p, err)
		}
	}
	invalid := []string{
		"", "/abs/path", "a/../b", "../x", "a/./b", "a//b", "docs/", "a\\b",
		"docs/*.md", "a?b", "a[b", "a\x00b", "a\x7fb", strings.Repeat("a", MaxFilePathBytes+1),
	}
	for _, p := range invalid {
		if err := ValidateFilePath(p); err == nil {
			t.Errorf("ValidateFilePath(%q) = nil, want error", p)
		}
	}
}

func TestEscapePathSegments(t *testing.T) {
	got := EscapePathSegments("docs/my file/ü.txt")
	want := "docs/my%20file/%C3%BC.txt"
	if got != want {
		t.Fatalf("EscapePathSegments() = %q, want %q", got, want)
	}
	if got := EscapePathSegments("a/b/c"); got != "a/b/c" {
		t.Fatalf("EscapePathSegments(plain) = %q", got)
	}
}

func TestNewFileContentDigest(t *testing.T) {
	fc := NewFileContent("a.txt", []byte("hello"))
	if fc.Digest != "sha256:2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" {
		t.Fatalf("Digest = %q", fc.Digest)
	}
	if fc.Path != "a.txt" || string(fc.Content) != "hello" {
		t.Fatalf("FileContent = %+v", fc)
	}
}

func TestAsFileFetcher(t *testing.T) {
	if AsFileFetcher(nil) != nil {
		t.Fatalf("AsFileFetcher(nil) must be nil")
	}
	if AsFileFetcher(fakeForge{}) != nil {
		t.Fatalf("AsFileFetcher(forge without FileFetcher) must be nil")
	}
	if AsFileFetcher(fakeFetcher{}) == nil {
		t.Fatalf("AsFileFetcher(fetcher) must be non-nil")
	}
}

type fakeForge struct{}

func (fakeForge) PlanDelivery(d *Delivery) (*Plan, error) { return nil, errors.New("unused") }
func (fakeForge) FetchPull(ctx context.Context, installationID int64, owner, repo string, number int) (*PullState, error) {
	return nil, errors.New("unused")
}
func (fakeForge) FetchPullPatch(ctx context.Context, installationID int64, owner, repo string, number int, expectedBase, expectedHead string) ([]byte, error) {
	return nil, errors.New("unused")
}
func (fakeForge) FetchIssue(ctx context.Context, installationID int64, owner, repo string, number int) (*IssueSummary, error) {
	return nil, errors.New("unused")
}
func (fakeForge) ReconcileCheckRun(ctx context.Context, gate PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, checkName, title, summary, conclusion string) (*PublishOutcome, error) {
	return nil, errors.New("unused")
}
func (fakeForge) ReconcilePullReview(ctx context.Context, gate PublishGate, installationID int64, owner, repo string, prNumber int, runID, headSHA, body string, comments []PullReviewComment) (*PublishOutcome, error) {
	return nil, errors.New("unused")
}

type fakeFetcher struct{ fakeForge }

func (fakeFetcher) FetchFile(ctx context.Context, installationID int64, owner, repo, path string, maxBytes int64) (*FileContent, error) {
	return nil, errors.New("unused")
}
