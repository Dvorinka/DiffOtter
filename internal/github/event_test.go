package github

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

const (
	testBaseSHA = "1111111111111111111111111111111111111111"
	testHeadSHA = "2222222222222222222222222222222222222222"
)

func pullRequestPayload(action string, draft, merged bool, state string) []byte {
	return []byte(fmt.Sprintf(`{
		"action": %q,
		"number": 42,
		"installation": {"id": 99},
		"repository": {"id": 123, "full_name": "octo/example"},
		"pull_request": {
			"number": 42,
			"state": %q,
			"draft": %t,
			"merged": %t,
			"base": {"ref": "main", "sha": %q},
			"head": {"ref": "feature/review", "sha": %q}
		},
		"extra_ignored": {"anything": true}
	}`, action, state, draft, merged, testBaseSHA, testHeadSHA))
}

func TestParsePullRequestEventValid(t *testing.T) {
	event, err := ParsePullRequestEvent(pullRequestPayload("opened", false, false, "open"))
	if err != nil {
		t.Fatalf("ParsePullRequestEvent() error = %v", err)
	}
	want := PullRequestEvent{
		Action:         "opened",
		InstallationID: 99,
		Repository:     Repository{ID: 123, FullName: "octo/example"},
		PullRequest: PullRequest{
			Number:  42,
			State:   "open",
			BaseRef: "main",
			BaseSHA: testBaseSHA,
			HeadRef: "feature/review",
			HeadSHA: testHeadSHA,
		},
	}
	if *event != want {
		t.Fatalf("event = %+v, want %+v", *event, want)
	}
	if !event.ShouldAutoReview() {
		t.Fatal("opened non-draft PR should auto-review")
	}

	longSHA := strings.Repeat("a", 64)
	body := strings.ReplaceAll(string(pullRequestPayload("synchronize", false, false, "open")), testHeadSHA, longSHA)
	event, err = ParsePullRequestEvent([]byte(body))
	if err != nil || event.PullRequest.HeadSHA != longSHA || !event.ShouldAutoReview() {
		t.Fatalf("64-character SHA event = %+v, err = %v", event, err)
	}
}

func TestPullRequestEventAutoReviewLifecycle(t *testing.T) {
	cases := []struct {
		name   string
		action string
		draft  bool
		state  string
		want   bool
	}{
		{"opened", "opened", false, "open", true},
		{"reopened", "reopened", false, "open", true},
		{"ready for review", "ready_for_review", false, "open", true},
		{"synchronize", "synchronize", false, "open", true},
		{"opened draft", "opened", true, "open", false},
		{"synchronize draft", "synchronize", true, "open", false},
		{"converted to draft", "converted_to_draft", true, "open", false},
		{"closed", "closed", false, "closed", false},
		{"closed draft", "closed", true, "closed", false},
		{"edited", "edited", false, "open", false},
		{"labeled", "labeled", false, "open", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			event, err := ParsePullRequestEvent(pullRequestPayload(tc.action, tc.draft, false, tc.state))
			if err != nil {
				t.Fatalf("ParsePullRequestEvent() error = %v", err)
			}
			if got := event.ShouldAutoReview(); got != tc.want {
				t.Fatalf("ShouldAutoReview() = %v, want %v", got, tc.want)
			}
		})
	}
	var nilEvent *PullRequestEvent
	if nilEvent.ShouldAutoReview() {
		t.Fatal("nil event should not auto-review")
	}
}

func TestParsePullRequestEventRejectsInvalidPayloads(t *testing.T) {
	valid := string(pullRequestPayload("opened", false, false, "open"))
	cases := []struct {
		name string
		body string
		want string
	}{
		{"malformed json", `{`, "not valid JSON"},
		{"trailing data", valid + ` {}`, "not valid JSON"},
		{"null payload", `null`, "action"},
		{"missing action", strings.Replace(valid, `"action": "opened",`, ``, 1), "action"},
		{"invalid action", strings.Replace(valid, `"action": "opened"`, `"action": "opened!"`, 1), "valid token"},
		{"oversized action", strings.Replace(valid, `"action": "opened"`, `"action": "`+strings.Repeat("a", 65)+`"`, 1), "action must be"},
		{"missing installation", strings.Replace(valid, `"installation": {"id": 99},`, ``, 1), "installation.id"},
		{"zero installation", strings.Replace(valid, `"id": 99`, `"id": 0`, 1), "installation.id"},
		{"missing repository", strings.Replace(valid, `"repository": {"id": 123, "full_name": "octo/example"},`, ``, 1), "repository is required"},
		{"zero repository id", strings.Replace(valid, `"id": 123`, `"id": 0`, 1), "repository.id"},
		{"empty repository name", strings.Replace(valid, `"octo/example"`, `""`, 1), "repository.full_name"},
		{"repository name without owner", strings.Replace(valid, `"octo/example"`, `"example"`, 1), "owner/name"},
		{"repository name with extra slash", strings.Replace(valid, `"octo/example"`, `"octo/example/extra"`, 1), "owner/name"},
		{"repository name with traversal", strings.Replace(valid, `"octo/example"`, `"octo/.."`, 1), "owner/name"},
		{"repository name with space", strings.Replace(valid, `"octo/example"`, `"octo/exa mple"`, 1), "owner/name"},
		{"missing pull request", strings.Replace(valid, `"pull_request": {`, `"ignored_pr": {`, 1), "pull_request is required"},
		{"zero pull request number", strings.Replace(valid, `"number": 42,
			"state"`, `"number": 0,
			"state"`, 1), "pull_request.number"},
		{"invalid state", strings.Replace(valid, `"state": "open"`, `"state": "merged"`, 1), "pull_request.state"},
		{"missing base", strings.Replace(valid, `"base": {"ref": "main", "sha": "`+testBaseSHA+`"},`, ``, 1), "base and head"},
		{"missing base ref", strings.Replace(valid, `"ref": "main"`, `"ref": ""`, 1), "pull_request.base.ref"},
		{"base ref with whitespace", strings.Replace(valid, `"ref": "main"`, `"ref": "ma in"`, 1), "whitespace"},
		{"oversized head ref", strings.Replace(valid, `"ref": "feature/review"`, `"ref": "`+strings.Repeat("a", 256)+`"`, 1), "pull_request.head.ref"},
		{"short base sha", strings.Replace(valid, testBaseSHA, "abcd", 1), "40 or 64"},
		{"non-hex head sha", strings.Replace(valid, testHeadSHA, strings.Repeat("g", 40), 1), "lowercase hex"},
		{"uppercase head sha", strings.Replace(valid, testHeadSHA, strings.Repeat("A", 40), 1), "lowercase hex"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			event, err := ParsePullRequestEvent([]byte(tc.body))
			if event != nil || !errors.Is(err, ErrInvalidEventPayload) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParsePullRequestEvent() = (%+v, %v), want error containing %q", event, err, tc.want)
			}
		})
	}
}

func TestParseInstallationEvent(t *testing.T) {
	body := []byte(`{
		"action": "created",
		"installation": {"id": 99},
		"repository_selection": "selected",
		"repositories": [
			{"id": 123, "full_name": "octo/example"},
			{"id": 456, "full_name": "octo/other"}
		],
		"extra_ignored": true
	}`)
	event, err := ParseInstallationEvent(body)
	if err != nil {
		t.Fatalf("ParseInstallationEvent() error = %v", err)
	}
	if event.Action != "created" || event.InstallationID != 99 ||
		event.RepositorySelection != "selected" || len(event.Repositories) != 2 ||
		event.Repositories[1] != (Repository{ID: 456, FullName: "octo/other"}) {
		t.Fatalf("event = %+v", event)
	}
	if event.ShouldCancelWork() {
		t.Fatal("created installation should not cancel work")
	}

	deleted, err := ParseInstallationEvent([]byte(`{"action":"deleted","installation":{"id":99}}`))
	if err != nil {
		t.Fatalf("deleted ParseInstallationEvent() error = %v", err)
	}
	if !deleted.ShouldCancelWork() || deleted.RepositorySelection != "" || len(deleted.Repositories) != 0 {
		t.Fatalf("deleted event = %+v", deleted)
	}
	suspended, err := ParseInstallationEvent([]byte(`{"action":"suspend","installation":{"id":99}}`))
	if err != nil || !suspended.ShouldCancelWork() {
		t.Fatalf("suspend event = %+v, err = %v", suspended, err)
	}
	var nilEvent *InstallationEvent
	if nilEvent.ShouldCancelWork() {
		t.Fatal("nil installation event should not cancel work")
	}

	var tooMany strings.Builder
	tooMany.WriteString(`{"action":"created","installation":{"id":99},"repositories":[`)
	for i := 1; i <= maxRepositoryLength+1; i++ {
		if i > 1 {
			tooMany.WriteByte(',')
		}
		fmt.Fprintf(&tooMany, `{"id":%d,"full_name":"o/r%d"}`, i, i)
	}
	tooMany.WriteString(`]}`)

	cases := []struct {
		name string
		body string
		want string
	}{
		{"malformed json", `{`, "not valid JSON"},
		{"missing action", `{"installation":{"id":99}}`, "action"},
		{"invalid action", `{"action":"bad action","installation":{"id":99}}`, "valid token"},
		{"missing installation", `{"action":"created"}`, "installation.id"},
		{"zero installation", `{"action":"created","installation":{"id":0}}`, "installation.id"},
		{"bad selection", `{"action":"created","installation":{"id":99},"repository_selection":"some"}`, "repository_selection"},
		{"bad repository", `{"action":"created","installation":{"id":99},"repositories":[{"id":0,"full_name":"o/r"}]}`, "repositories[0].id"},
		{"duplicate repository", `{"action":"created","installation":{"id":99},"repositories":[{"id":1,"full_name":"o/r"},{"id":1,"full_name":"o/s"}]}`, "duplicated"},
		{"too many repositories", tooMany.String(), fmt.Sprintf("exceeds %d", maxRepositoryLength)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			event, err := ParseInstallationEvent([]byte(tc.body))
			if event != nil || !errors.Is(err, ErrInvalidEventPayload) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseInstallationEvent() = (%+v, %v), want error containing %q", event, err, tc.want)
			}
		})
	}
}
