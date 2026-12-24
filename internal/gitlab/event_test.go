package gitlab

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const validMRPayload = `{
	"object_kind": "merge_request",
	"event_type": "merge_request",
	"user": {"username": "jsmith"},
	"project": {
		"id": 15,
		"path_with_namespace": "gitlab-org/gitlab-test",
		"web_url": "https://gitlab.com/gitlab-org/gitlab-test"
	},
	"object_attributes": {
		"iid": 42,
		"title": "Add feature",
		"state": "opened",
		"draft": false,
		"work_in_progress": false,
		"action": "open",
		"url": "https://gitlab.com/gitlab-org/gitlab-test/-/merge_requests/42",
		"source_branch": "feature",
		"target_branch": "main",
		"last_commit": {"id": "2222222222222222222222222222222222222222"},
		"author": {"username": "jsmith"}
	}
}`

func TestParseMergeRequestEventValid(t *testing.T) {
	event, err := ParseMergeRequestEvent([]byte(validMRPayload))
	if err != nil {
		t.Fatalf("ParseMergeRequestEvent() error = %v", err)
	}
	if event.Action != "opened" {
		t.Errorf("Action = %q, want %q", event.Action, "opened")
	}
	if event.InstallationID != 15 {
		t.Errorf("InstallationID = %d, want 15", event.InstallationID)
	}
	if event.Repository.ID != 15 {
		t.Errorf("Repository.ID = %d, want 15", event.Repository.ID)
	}
	if event.Repository.FullName != "gitlab-org/gitlab-test" {
		t.Errorf("Repository.FullName = %q, want %q", event.Repository.FullName, "gitlab-org/gitlab-test")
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
	if event.PullRequest.HeadSHA != "2222222222222222222222222222222222222222" {
		t.Errorf("PullRequest.HeadSHA = %q, want %q", event.PullRequest.HeadSHA, "2222222222222222222222222222222222222222")
	}
	if event.PullRequest.BaseSHA != "" {
		t.Errorf("PullRequest.BaseSHA = %q, want empty (resolved from API diff_refs)", event.PullRequest.BaseSHA)
	}
	if event.PullRequest.BaseRef != "main" {
		t.Errorf("PullRequest.BaseRef = %q, want %q", event.PullRequest.BaseRef, "main")
	}
	if event.PullRequest.HeadRef != "feature" {
		t.Errorf("PullRequest.HeadRef = %q, want %q", event.PullRequest.HeadRef, "feature")
	}
	if event.PullRequest.Author != "jsmith" {
		t.Errorf("PullRequest.Author = %q, want %q", event.PullRequest.Author, "jsmith")
	}
}

func TestParseMergeRequestEventActionMapping(t *testing.T) {
	cases := []struct {
		gitlabAction string
		wantAction   string
	}{
		{"open", "opened"},
		{"reopen", "reopened"},
		{"update", "synchronize"},
		{"ready", "ready_for_review"},
		{"close", "closed"},
		{"merge", "closed"},
		{"draft", "converted_to_draft"},
		{"approved", "approved"},
	}
	for _, tc := range cases {
		t.Run(tc.gitlabAction, func(t *testing.T) {
			payload := strings.Replace(validMRPayload, `"action": "open"`, `"action": "`+tc.gitlabAction+`"`, 1)
			event, err := ParseMergeRequestEvent([]byte(payload))
			if err != nil {
				t.Fatalf("ParseMergeRequestEvent() error = %v", err)
			}
			if event.Action != tc.wantAction {
				t.Errorf("Action = %q, want %q", event.Action, tc.wantAction)
			}
		})
	}
}

func TestParseMergeRequestEventStateMapping(t *testing.T) {
	cases := []struct {
		gitlabState string
		wantState   string
		wantMerged  bool
	}{
		{"opened", "open", false},
		{"closed", "closed", false},
		{"merged", "closed", true},
		{"locked", "closed", false},
	}
	for _, tc := range cases {
		t.Run(tc.gitlabState, func(t *testing.T) {
			payload := strings.Replace(validMRPayload, `"state": "opened"`, `"state": "`+tc.gitlabState+`"`, 1)
			event, err := ParseMergeRequestEvent([]byte(payload))
			if err != nil {
				t.Fatalf("ParseMergeRequestEvent() error = %v", err)
			}
			if event.PullRequest.State != tc.wantState {
				t.Errorf("State = %q, want %q", event.PullRequest.State, tc.wantState)
			}
			if event.PullRequest.Merged != tc.wantMerged {
				t.Errorf("Merged = %v, want %v", event.PullRequest.Merged, tc.wantMerged)
			}
		})
	}
}

func TestParseMergeRequestEventDraft(t *testing.T) {
	payload := strings.Replace(validMRPayload, `"draft": false`, `"draft": true`, 1)
	event, err := ParseMergeRequestEvent([]byte(payload))
	if err != nil {
		t.Fatalf("ParseMergeRequestEvent() error = %v", err)
	}
	if !event.PullRequest.Draft {
		t.Error("Draft = false, want true")
	}
	// work_in_progress also means draft
	payload = strings.Replace(validMRPayload, `"work_in_progress": false`, `"work_in_progress": true`, 1)
	event, err = ParseMergeRequestEvent([]byte(payload))
	if err != nil {
		t.Fatalf("ParseMergeRequestEvent() error = %v", err)
	}
	if !event.PullRequest.Draft {
		t.Error("Draft = false for work_in_progress, want true")
	}
}

func TestParseMergeRequestEventErrors(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		wantErr string
	}{
		{"invalid JSON", `{not json`, "payload is not valid JSON"},
		{"wrong object_kind", `{"object_kind":"push"}`, "object_kind must be merge_request"},
		{"missing project", `{"object_kind":"merge_request"}`, "project.id is required"},
		{"zero project id", `{"object_kind":"merge_request","project":{"id":0}}`, "project.id is required"},
		{"bad full name", `{"object_kind":"merge_request","project":{"id":1,"path_with_namespace":"bad"}}`, "is not owner/name"},
		{"missing object_attributes", `{"object_kind":"merge_request","project":{"id":1,"path_with_namespace":"a/b"}}`, "object_attributes is required"},
		{"zero iid", `{"object_kind":"merge_request","project":{"id":1,"path_with_namespace":"a/b"},"object_attributes":{"iid":0}}`, "iid must be positive"},
		{"bad state", `{"object_kind":"merge_request","project":{"id":1,"path_with_namespace":"a/b"},"object_attributes":{"iid":1,"state":"unknown","action":"open","source_branch":"f","target_branch":"m"}}`, "state \"unknown\" is not recognized"},
		{"bad head sha", `{"object_kind":"merge_request","project":{"id":1,"path_with_namespace":"a/b"},"object_attributes":{"iid":1,"state":"opened","action":"open","source_branch":"f","target_branch":"m","last_commit":{"id":"xyz"}}}`, "must be a 40 or 64 character hex commit SHA"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseMergeRequestEvent([]byte(tc.payload))
			if err == nil {
				t.Fatal("ParseMergeRequestEvent() = nil error, want error")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want containing %q", err.Error(), tc.wantErr)
			}
			if !strings.Contains(err.Error(), forge.ErrInvalidEventPayload.Error()) {
				t.Errorf("error = %q, want wrapping ErrInvalidEventPayload", err.Error())
			}
		})
	}
}

func TestParseMergeRequestEventShouldAutoReview(t *testing.T) {
	cases := []struct {
		action string
		state  string
		draft  bool
		want   bool
	}{
		{"open", "opened", false, true},
		{"reopen", "opened", false, true},
		{"update", "opened", false, true},
		{"ready", "opened", false, true},
		{"open", "opened", true, false},
		{"close", "closed", false, false},
		{"merge", "merged", false, false},
		{"approved", "opened", false, false},
	}
	for _, tc := range cases {
		payload := strings.Replace(validMRPayload, `"action": "open"`, `"action": "`+tc.action+`"`, 1)
		payload = strings.Replace(payload, `"state": "opened"`, `"state": "`+tc.state+`"`, 1)
		if tc.draft {
			payload = strings.Replace(payload, `"draft": false`, `"draft": true`, 1)
		}
		event, err := ParseMergeRequestEvent([]byte(payload))
		if err != nil {
			t.Fatalf("ParseMergeRequestEvent() error = %v", err)
		}
		if got := event.ShouldAutoReview(); got != tc.want {
			t.Errorf("action=%q state=%q draft=%v: ShouldAutoReview() = %v, want %v", tc.action, tc.state, tc.draft, got, tc.want)
		}
	}
}

func TestParseMergeRequestEventNestedNamespace(t *testing.T) {
	body := []byte(`{"object_kind":"merge_request","project":{"id":7,"path_with_namespace":"group/sub/project","web_url":"https://gitlab.example/group/sub/project"},"object_attributes":{"iid":3,"title":"Nested","state":"opened","draft":false,"action":"open","source_branch":"feature","target_branch":"main","last_commit":{"id":"2222222222222222222222222222222222222222"},"author":{"username":"alice"}}}`)
	event, err := ParseMergeRequestEvent(body)
	if err != nil {
		t.Fatalf("ParseMergeRequestEvent() error = %v", err)
	}
	if event.Repository.FullName != "group/sub/project" {
		t.Fatalf("FullName = %q", event.Repository.FullName)
	}
}
