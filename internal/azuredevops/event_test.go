package azuredevops

import (
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

const pullEventJSON = `{"id":"evt-1","eventType":"git.pullrequest.created","resource":{"repository":{"id":"repo-guid-1","name":"repo","project":{"id":"proj-guid","name":"Project"}},"pullRequestId":42,"title":"Azure PR","description":"Fixes #7","status":"active","isDraft":false,"createdBy":{"displayName":"Alice","uniqueName":"alice@example.com"},"sourceRefName":"refs/heads/feature","targetRefName":"refs/heads/main","lastMergeSourceCommit":{"commitId":"2222222222222222222222222222222222222222"},"lastMergeTargetCommit":{"commitId":"1111111111111111111111111111111111111111"}}}`

func TestParsePullRequestEvent(t *testing.T) {
	ev, err := ParsePullRequestEvent([]byte(pullEventJSON), "git.pullrequest.created")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	instID := InstallationIDFromRepositoryID("repo-guid-1")
	if ev.Action != "opened" || ev.InstallationID != instID || ev.Repository.ID != instID || ev.Repository.FullName != "Project/repo" {
		t.Fatalf("event identity = %+v", ev)
	}
	if ev.PullRequest.Number != 42 || ev.PullRequest.Title != "Azure PR" || ev.PullRequest.Author != "Alice" ||
		ev.PullRequest.State != "open" || ev.PullRequest.Draft || ev.PullRequest.BaseSHA != "1111111111111111111111111111111111111111" ||
		ev.PullRequest.HeadSHA != "2222222222222222222222222222222222222222" || ev.PullRequest.BaseRef != "main" || ev.PullRequest.HeadRef != "feature" {
		t.Fatalf("pull request = %+v", ev.PullRequest)
	}
	// Updated with merged motion maps to closed.
	closed := strings.Replace(pullEventJSON, `"status":"active"`, `"status":"completed"`, 1)
	closed = strings.Replace(closed, `"eventType":"git.pullrequest.created"`, `"eventType":"git.pullrequest.merged"`, 1)
	ev, err = ParsePullRequestEvent([]byte(closed), "git.pullrequest.merged")
	if err != nil || ev.Action != "closed" || ev.PullRequest.State != "closed" || !ev.PullRequest.Merged {
		t.Fatalf("merged event = %+v err=%v", ev, err)
	}
	// Draft updated maps to closed action (draft ignored by planner).
	draft := strings.Replace(pullEventJSON, `"isDraft":false`, `"isDraft":true`, 1)
	draft = strings.Replace(draft, `"eventType":"git.pullrequest.created"`, `"eventType":"git.pullrequest.updated"`, 1)
	ev, err = ParsePullRequestEvent([]byte(draft), "git.pullrequest.updated")
	if err != nil || !ev.PullRequest.Draft || ev.Action != "synchronize" {
		t.Fatalf("draft update = %+v err=%v", ev, err)
	}
	// Malformed variants fail closed.
	bad := []string{
		`{`,
		`{"eventType":"git.pullrequest.created","resource":null}`,
		strings.Replace(pullEventJSON, `"pullRequestId":42`, `"pullRequestId":0`, 1),
		strings.Replace(pullEventJSON, `"status":"active"`, `"status":"weird"`, 1),
		strings.Replace(pullEventJSON, `"2222222222222222222222222222222222222222"`, `"short"`, 1),
		strings.Replace(pullEventJSON, `"2222222222222222222222222222222222222222"`, `"`+strings.Repeat("a", 39)+`"`, 1),
		strings.Replace(pullEventJSON, `"2222222222222222222222222222222222222222"`, `"`+strings.Repeat("a", 41)+`"`, 1),
		strings.Replace(pullEventJSON, `"2222222222222222222222222222222222222222"`, `"`+strings.Repeat("a", 63)+`"`, 1),
		strings.Replace(pullEventJSON, `"2222222222222222222222222222222222222222"`, `"`+strings.Repeat("a", 65)+`"`, 1),
		strings.Replace(pullEventJSON, `"2222222222222222222222222222222222222222"`, `"`+strings.Repeat("g", 64)+`"`, 1),
		strings.Replace(pullEventJSON, `"sourceRefName":"refs/heads/feature"`, `"sourceRefName":""`, 1),
		strings.Replace(pullEventJSON, `"eventType":"git.pullrequest.created"`, `"eventType":"other.event"`, 1),
	}
	for _, body := range bad {
		if _, err := ParsePullRequestEvent([]byte(body), "git.pullrequest.created"); err == nil || !strings.Contains(err.Error(), forge.ErrInvalidEventPayload.Error()) {
			t.Errorf("expected invalid payload for %s, err=%v", body, err)
		}
	}
	// SHA-256 (64-char hex) commit IDs are accepted.
	sha256Base := strings.Repeat("a", 64)
	sha256Head := strings.Repeat("b", 64)
	sha256Body := strings.Replace(pullEventJSON, "1111111111111111111111111111111111111111", sha256Base, 1)
	sha256Body = strings.Replace(sha256Body, "2222222222222222222222222222222222222222", sha256Head, 1)
	ev256, err := ParsePullRequestEvent([]byte(sha256Body), "git.pullrequest.created")
	if err != nil {
		t.Fatalf("parse SHA-256 event: %v", err)
	}
	if ev256.PullRequest.BaseSHA != sha256Base || ev256.PullRequest.HeadSHA != sha256Head {
		t.Fatalf("SHA-256 mismatch: %+v", ev256.PullRequest)
	}
}

func TestPlanDeliveryEvents(t *testing.T) {
	delivery := func(event string) *forge.Delivery {
		return &forge.Delivery{Forge: Forge, Event: event, DeliveryID: "evt-1", Body: []byte(pullEventJSON)}
	}
	plan, err := PlanDelivery(delivery("git.pullrequest.created"))
	if err != nil || plan.Action != forge.ActionReview || plan.PullRequest == nil {
		t.Fatalf("created plan = %+v err=%v", plan, err)
	}
	updatedBody := strings.Replace(string(pullEventJSON), `"title":"Azure PR"`, `"title":"Azure PR 2"`, 1)
	updatedBody = strings.Replace(updatedBody, `"eventType":"git.pullrequest.created"`, `"eventType":"git.pullrequest.updated"`, 1)
	plan, err = PlanDelivery(&forge.Delivery{Forge: Forge, Event: "git.pullrequest.updated", DeliveryID: "evt-2", Body: []byte(updatedBody)})
	if err != nil || plan.Action != forge.ActionReview {
		t.Fatalf("updated plan = %+v err=%v", plan, err)
	}
	mergedBody := strings.Replace(string(pullEventJSON), `"status":"active"`, `"status":"completed"`, 1)
	mergedBody = strings.Replace(mergedBody, `"eventType":"git.pullrequest.created"`, `"eventType":"git.pullrequest.merged"`, 1)
	plan, err = PlanDelivery(&forge.Delivery{Forge: Forge, Event: "git.pullrequest.merged", DeliveryID: "evt-3", Body: []byte(mergedBody)})
	if err != nil || plan.Action != forge.ActionIgnore {
		t.Fatalf("merged plan = %+v err=%v", plan, err)
	}
	plan, err = PlanDelivery(&forge.Delivery{Forge: Forge, Event: "build.completed", DeliveryID: "evt-4", Body: []byte(`{}`)})
	if err != nil || plan.Action != forge.ActionIgnore || !strings.Contains(plan.Reason, "unsupported event") {
		t.Fatalf("unsupported plan = %+v err=%v", plan, err)
	}
	if _, err := PlanDelivery(delivery("git.pullrequest.created")); err != nil {
		t.Fatalf("valid plan: %v", err)
	}
	if _, err := PlanDelivery(&forge.Delivery{Forge: Forge, Event: "git.pullrequest.created", DeliveryID: "x", Body: []byte(`{`)}); err == nil {
		t.Fatal("expected malformed body failure")
	}
	if _, err := PlanDelivery(nil); err == nil {
		t.Fatal("expected nil delivery failure")
	}
}
