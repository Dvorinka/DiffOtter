package forgejo

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const (
	testBaseSHA = "1111111111111111111111111111111111111111"
	testHeadSHA = "2222222222222222222222222222222222222222"
	testNewHead = "3333333333333333333333333333333333333333"
)

func validPRPayload(action, state string, draft bool) string {
	draftJSON := "false"
	if draft {
		draftJSON = "true"
	}
	return `{
		"action": "` + action + `",
		"number": 42,
		"repository": {"id": 99, "full_name": "owner/repo"},
		"pull_request": {
			"number": 42,
			"title": "Add feature",
			"body": "Fixes #7",
			"state": "` + state + `",
			"draft": ` + draftJSON + `,
			"html_url": "https://forgejo.example.com/owner/repo/pulls/42",
			"user": {"login": "alice"},
			"base": {"ref": "main", "sha": "` + testBaseSHA + `"},
			"head": {"ref": "feature", "sha": "` + testHeadSHA + `"}
		},
		"sender": {"login": "alice"}
	}`
}

func TestParsePullRequestEventOpened(t *testing.T) {
	event, err := ParsePullRequestEvent([]byte(validPRPayload("opened", "open", false)))
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	if event.Action != "opened" {
		t.Errorf("Action = %q, want %q", event.Action, "opened")
	}
	if event.InstallationID != 99 {
		t.Errorf("InstallationID = %d, want 99", event.InstallationID)
	}
	if event.Repository.ID != 99 {
		t.Errorf("Repository.ID = %d, want 99", event.Repository.ID)
	}
	if event.Repository.FullName != "owner/repo" {
		t.Errorf("Repository.FullName = %q, want %q", event.Repository.FullName, "owner/repo")
	}
	if event.PullRequest.Number != 42 {
		t.Errorf("PullRequest.Number = %d, want 42", event.PullRequest.Number)
	}
	if event.PullRequest.State != "open" {
		t.Errorf("PullRequest.State = %q, want %q", event.PullRequest.State, "open")
	}
	if event.PullRequest.Draft {
		t.Error("PullRequest.Draft = true, want false")
	}
	if event.PullRequest.BaseSHA != testBaseSHA {
		t.Errorf("PullRequest.BaseSHA = %q, want %q", event.PullRequest.BaseSHA, testBaseSHA)
	}
	if event.PullRequest.HeadSHA != testHeadSHA {
		t.Errorf("PullRequest.HeadSHA = %q, want %q", event.PullRequest.HeadSHA, testHeadSHA)
	}
	if event.PullRequest.BaseRef != "main" {
		t.Errorf("PullRequest.BaseRef = %q, want %q", event.PullRequest.BaseRef, "main")
	}
	if event.PullRequest.HeadRef != "feature" {
		t.Errorf("PullRequest.HeadRef = %q, want %q", event.PullRequest.HeadRef, "feature")
	}
	if event.PullRequest.Author != "alice" {
		t.Errorf("PullRequest.Author = %q, want %q", event.PullRequest.Author, "alice")
	}
}

func TestParsePullRequestEventSynchronizedMapped(t *testing.T) {
	// Forgejo uses "synchronized" where GitHub uses "synchronize".
	event, err := ParsePullRequestEvent([]byte(validPRPayload("synchronized", "open", false)))
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	if event.Action != "synchronize" {
		t.Errorf("Action = %q, want %q (mapped from synchronized)", event.Action, "synchronize")
	}
}

func TestParsePullRequestEventClosed(t *testing.T) {
	event, err := ParsePullRequestEvent([]byte(validPRPayload("closed", "closed", false)))
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	if event.Action != "closed" {
		t.Errorf("Action = %q, want %q", event.Action, "closed")
	}
	if event.PullRequest.State != "closed" {
		t.Errorf("PullRequest.State = %q, want %q", event.PullRequest.State, "closed")
	}
}

func TestParsePullRequestEventDraft(t *testing.T) {
	event, err := ParsePullRequestEvent([]byte(validPRPayload("opened", "open", true)))
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	if !event.PullRequest.Draft {
		t.Error("PullRequest.Draft = false, want true")
	}
}

func TestParsePullRequestEventReopened(t *testing.T) {
	event, err := ParsePullRequestEvent([]byte(validPRPayload("reopened", "open", false)))
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	if event.Action != "reopened" {
		t.Errorf("Action = %q, want %q", event.Action, "reopened")
	}
}

func TestParsePullRequestEventInvalidJSON(t *testing.T) {
	if _, err := ParsePullRequestEvent([]byte("{not json")); err == nil {
		t.Fatal("ParsePullRequestEvent() expected error for invalid JSON")
	}
}

func TestParsePullRequestEventMissingRepository(t *testing.T) {
	body := `{"action":"opened","pull_request":{"number":1,"state":"open","base":{"ref":"main","sha":"` + testBaseSHA + `"},"head":{"ref":"feature","sha":"` + testHeadSHA + `"}}}`
	if _, err := ParsePullRequestEvent([]byte(body)); err == nil {
		t.Fatal("ParsePullRequestEvent() expected error for missing repository")
	}
}

func TestParsePullRequestEventMissingPullRequest(t *testing.T) {
	body := `{"action":"opened","repository":{"id":99,"full_name":"owner/repo"}}`
	if _, err := ParsePullRequestEvent([]byte(body)); err == nil {
		t.Fatal("ParsePullRequestEvent() expected error for missing pull_request")
	}
}

func TestParsePullRequestEventInvalidState(t *testing.T) {
	body := `{
		"action": "opened",
		"repository": {"id": 99, "full_name": "owner/repo"},
		"pull_request": {
			"number": 42,
			"state": "merged",
			"base": {"ref": "main", "sha": "` + testBaseSHA + `"},
			"head": {"ref": "feature", "sha": "` + testHeadSHA + `"}
		}
	}`
	if _, err := ParsePullRequestEvent([]byte(body)); err == nil {
		t.Fatal("ParsePullRequestEvent() expected error for invalid state")
	}
}

func TestParsePullRequestEventInvalidSHA(t *testing.T) {
	body := `{
		"action": "opened",
		"repository": {"id": 99, "full_name": "owner/repo"},
		"pull_request": {
			"number": 42,
			"state": "open",
			"base": {"ref": "main", "sha": "not-a-sha"},
			"head": {"ref": "feature", "sha": "` + testHeadSHA + `"}
		}
	}`
	if _, err := ParsePullRequestEvent([]byte(body)); err == nil {
		t.Fatal("ParsePullRequestEvent() expected error for invalid SHA")
	}
}

func TestParsePullRequestEventInvalidFullName(t *testing.T) {
	body := `{
		"action": "opened",
		"repository": {"id": 99, "full_name": "justname"},
		"pull_request": {
			"number": 42,
			"state": "open",
			"base": {"ref": "main", "sha": "` + testBaseSHA + `"},
			"head": {"ref": "feature", "sha": "` + testHeadSHA + `"}
		}
	}`
	if _, err := ParsePullRequestEvent([]byte(body)); err == nil {
		t.Fatal("ParsePullRequestEvent() expected error for invalid full_name")
	}
}

func TestParsePullRequestEventMissingBaseHead(t *testing.T) {
	body := `{
		"action": "opened",
		"repository": {"id": 99, "full_name": "owner/repo"},
		"pull_request": {"number": 42, "state": "open"}
	}`
	if _, err := ParsePullRequestEvent([]byte(body)); err == nil {
		t.Fatal("ParsePullRequestEvent() expected error for missing base/head")
	}
}

func TestParsePullRequestEventInvalidAction(t *testing.T) {
	body := `{
		"action": "INVALID ACTION!",
		"repository": {"id": 99, "full_name": "owner/repo"},
		"pull_request": {
			"number": 42,
			"state": "open",
			"base": {"ref": "main", "sha": "` + testBaseSHA + `"},
			"head": {"ref": "feature", "sha": "` + testHeadSHA + `"}
		}
	}`
	if _, err := ParsePullRequestEvent([]byte(body)); err == nil {
		t.Fatal("ParsePullRequestEvent() expected error for invalid action")
	}
}

func TestParsePullRequestEventNumberFallback(t *testing.T) {
	// When pull_request.number is absent, fall back to the top-level number.
	body := `{
		"action": "opened",
		"number": 42,
		"repository": {"id": 99, "full_name": "owner/repo"},
		"pull_request": {
			"state": "open",
			"base": {"ref": "main", "sha": "` + testBaseSHA + `"},
			"head": {"ref": "feature", "sha": "` + testHeadSHA + `"}
		}
	}`
	event, err := ParsePullRequestEvent([]byte(body))
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	if event.PullRequest.Number != 42 {
		t.Errorf("PullRequest.Number = %d, want 42 (from top-level number)", event.PullRequest.Number)
	}
}

func TestParsePullRequestEventAuthorFallback(t *testing.T) {
	// When pull_request.user is absent, fall back to sender.login.
	body := `{
		"action": "opened",
		"repository": {"id": 99, "full_name": "owner/repo"},
		"pull_request": {
			"number": 42,
			"state": "open",
			"base": {"ref": "main", "sha": "` + testBaseSHA + `"},
			"head": {"ref": "feature", "sha": "` + testHeadSHA + `"}
		},
		"sender": {"login": "bob"}
	}`
	event, err := ParsePullRequestEvent([]byte(body))
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	if event.PullRequest.Author != "bob" {
		t.Errorf("PullRequest.Author = %q, want %q (from sender)", event.PullRequest.Author, "bob")
	}
}

// Ensure the error wraps forge.ErrInvalidEventPayload.
func TestParsePullRequestEventErrorWrapsForgeErr(t *testing.T) {
	_, err := ParsePullRequestEvent([]byte("{bad"))
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "invalid") {
		t.Errorf("error %q should mention invalid payload", err)
	}
	// Check it wraps the forge sentinel.
	if !errorIsForgeInvalidPayload(err) {
		t.Errorf("error %v does not wrap forge.ErrInvalidEventPayload", err)
	}
}

func errorIsForgeInvalidPayload(err error) bool {
	return strings.Contains(err.Error(), forge.ErrInvalidEventPayload.Error())
}
