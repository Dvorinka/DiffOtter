package bitbucket

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

func TestParsePullRequestEventCreated(t *testing.T) {
	event, err := ParsePullRequestEvent([]byte(testPRPayload), "pullrequest:created")
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	if event.Action != "opened" {
		t.Errorf("Action = %q, want %q", event.Action, "opened")
	}
	if event.InstallationID <= 0 {
		t.Errorf("InstallationID = %d, want positive", event.InstallationID)
	}
	if event.Repository.FullName != "workspace/repo" {
		t.Errorf("Repository.FullName = %q, want %q", event.Repository.FullName, "workspace/repo")
	}
	if event.Repository.ID != event.InstallationID {
		t.Errorf("Repository.ID = %d, want %d (same as InstallationID)", event.Repository.ID, event.InstallationID)
	}
	pr := event.PullRequest
	if pr.Number != 42 {
		t.Errorf("Number = %d, want 42", pr.Number)
	}
	if pr.Title != "Add feature" {
		t.Errorf("Title = %q, want %q", pr.Title, "Add feature")
	}
	if pr.Author != "alice" {
		t.Errorf("Author = %q, want %q", pr.Author, "alice")
	}
	if pr.State != "open" {
		t.Errorf("State = %q, want %q", pr.State, "open")
	}
	if pr.Draft {
		t.Error("Draft = true, want false (Bitbucket Cloud has no draft PRs)")
	}
	if pr.Merged {
		t.Error("Merged = true, want false")
	}
	if pr.BaseRef != "main" {
		t.Errorf("BaseRef = %q, want %q", pr.BaseRef, "main")
	}
	if pr.HeadRef != "feature" {
		t.Errorf("HeadRef = %q, want %q", pr.HeadRef, "feature")
	}
	if pr.BaseSHA != "1111111111111111111111111111111111111111" {
		t.Errorf("BaseSHA = %q", pr.BaseSHA)
	}
	if pr.HeadSHA != "2222222222222222222222222222222222222222" {
		t.Errorf("HeadSHA = %q", pr.HeadSHA)
	}
	if pr.HTMLURL != "https://bitbucket.org/workspace/repo/pull-requests/42" {
		t.Errorf("HTMLURL = %q", pr.HTMLURL)
	}
}

func TestParsePullRequestEventUpdated(t *testing.T) {
	event, err := ParsePullRequestEvent([]byte(testPRPayload), "pullrequest:updated")
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	if event.Action != "synchronize" {
		t.Errorf("Action = %q, want %q", event.Action, "synchronize")
	}
}

func TestParsePullRequestEventFulfilled(t *testing.T) {
	payload := strings.Replace(testPRPayload, `"state": "OPEN"`, `"state": "MERGED"`, 1)
	event, err := ParsePullRequestEvent([]byte(payload), "pullrequest:fulfilled")
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	if event.Action != "closed" {
		t.Errorf("Action = %q, want %q", event.Action, "closed")
	}
	if event.PullRequest.State != "closed" {
		t.Errorf("State = %q, want %q", event.PullRequest.State, "closed")
	}
	if !event.PullRequest.Merged {
		t.Error("Merged = false, want true")
	}
}

func TestParsePullRequestEventRejected(t *testing.T) {
	payload := strings.Replace(testPRPayload, `"state": "OPEN"`, `"state": "DECLINED"`, 1)
	event, err := ParsePullRequestEvent([]byte(payload), "pullrequest:rejected")
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	if event.Action != "closed" {
		t.Errorf("Action = %q, want %q", event.Action, "closed")
	}
	if event.PullRequest.State != "closed" {
		t.Errorf("State = %q, want %q", event.PullRequest.State, "closed")
	}
	if event.PullRequest.Merged {
		t.Error("Merged = true, want false for DECLINED")
	}
}

func TestParsePullRequestEventDeterministicID(t *testing.T) {
	event1, err := ParsePullRequestEvent([]byte(testPRPayload), "pullrequest:created")
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	event2, err := ParsePullRequestEvent([]byte(testPRPayload), "pullrequest:created")
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	if event1.InstallationID != event2.InstallationID {
		t.Errorf("InstallationID not deterministic: %d != %d", event1.InstallationID, event2.InstallationID)
	}
}

func TestParsePullRequestEventInvalidJSON(t *testing.T) {
	if _, err := ParsePullRequestEvent([]byte("{not json"), "pullrequest:created"); err == nil {
		t.Fatal("ParsePullRequestEvent() succeeded, want error")
	}
}

func TestParsePullRequestEventMissingRepository(t *testing.T) {
	body := `{"pullrequest": {"id": 1}}`
	if _, err := ParsePullRequestEvent([]byte(body), "pullrequest:created"); err == nil {
		t.Fatal("ParsePullRequestEvent() succeeded, want error")
	}
}

func TestParsePullRequestEventMissingUUID(t *testing.T) {
	body := `{"repository": {"full_name": "workspace/repo"}, "pullrequest": {"id": 1}}`
	if _, err := ParsePullRequestEvent([]byte(body), "pullrequest:created"); err == nil {
		t.Fatal("ParsePullRequestEvent() succeeded, want error")
	}
}

func TestParsePullRequestEventInvalidFullName(t *testing.T) {
	body := `{"repository": {"uuid": "{abc}", "full_name": "invalid"}, "pullrequest": {"id": 1}}`
	if _, err := ParsePullRequestEvent([]byte(body), "pullrequest:created"); err == nil {
		t.Fatal("ParsePullRequestEvent() succeeded, want error")
	}
}

func TestParsePullRequestEventMissingPullRequest(t *testing.T) {
	body := `{"repository": {"uuid": "{abc}", "full_name": "workspace/repo"}}`
	if _, err := ParsePullRequestEvent([]byte(body), "pullrequest:created"); err == nil {
		t.Fatal("ParsePullRequestEvent() succeeded, want error")
	}
}

func TestParsePullRequestEventInvalidState(t *testing.T) {
	payload := strings.Replace(testPRPayload, `"state": "OPEN"`, `"state": "UNKNOWN"`, 1)
	if _, err := ParsePullRequestEvent([]byte(payload), "pullrequest:created"); err == nil {
		t.Fatal("ParsePullRequestEvent() succeeded, want error")
	}
}

func TestParsePullRequestEventMissingSource(t *testing.T) {
	body := `{
		"repository": {"uuid": "{abc}", "full_name": "workspace/repo"},
		"pullrequest": {"id": 1, "state": "OPEN", "destination": {"branch": {"name": "main"}, "commit": {"hash": "1111111111111111111111111111111111111111"}}}
	}`
	if _, err := ParsePullRequestEvent([]byte(body), "pullrequest:created"); err == nil {
		t.Fatal("ParsePullRequestEvent() succeeded, want error")
	}
}

func TestParsePullRequestEventInvalidSHA(t *testing.T) {
	payload := strings.Replace(testPRPayload, "2222222222222222222222222222222222222222", "not-a-sha", 1)
	if _, err := ParsePullRequestEvent([]byte(payload), "pullrequest:created"); err == nil {
		t.Fatal("ParsePullRequestEvent() succeeded, want error")
	}
}

func TestParsePullRequestEventUnknownEventKey(t *testing.T) {
	event, err := ParsePullRequestEvent([]byte(testPRPayload), "repo:push")
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	// Unknown event keys are preserved as-is; the planner ignores them.
	if event.Action != "repo:push" {
		t.Errorf("Action = %q, want %q", event.Action, "repo:push")
	}
}

func TestInstallationIDFromUUID(t *testing.T) {
	id1 := installationIDFromUUID("{12345678-1234-1234-1234-123456789abc}")
	id2 := installationIDFromUUID("{12345678-1234-1234-1234-123456789abc}")
	id3 := installationIDFromUUID("{abcdefab-ffff-ffff-ffff-ffffffffffff}")
	if id1 != id2 {
		t.Errorf("installationIDFromUUID not deterministic: %d != %d", id1, id2)
	}
	if id1 == id3 {
		t.Errorf("installationIDFromUUID collision: %d == %d", id1, id3)
	}
	if id1 <= 0 {
		t.Errorf("installationIDFromUUID = %d, want positive", id1)
	}
}

var _ = forge.ErrInvalidEventPayload
