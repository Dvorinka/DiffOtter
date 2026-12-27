package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestIssueCommentCommandsAndAuthz(t *testing.T) {
	makeDelivery := func(action, senderType, senderLogin, assoc, body string, isPR bool) *Delivery {
		issue := map[string]any{"number": 12, "state": "open"}
		if isPR {
			issue["pull_request"] = map[string]any{"url": "https://api.github.com/repos/o/r/pulls/12"}
		}
		raw, _ := json.Marshal(map[string]any{
			"action":       action,
			"installation": map[string]any{"id": 7},
			"repository":   map[string]any{"id": 99, "full_name": "octo/api"},
			"issue":        issue,
			"comment":      map[string]any{"id": 55, "body": body, "author_association": assoc},
			"sender":       map[string]any{"login": senderLogin, "type": senderType},
		})
		return &Delivery{Event: "issue_comment", DeliveryID: "dlv-ic", Body: raw}
	}

	cases := []struct {
		name string
		d    *Delivery
		want Action
	}{
		{"authorized slash review", makeDelivery("created", "User", "alice", "MEMBER", "/diffotter review", true), ActionCommand},
		{"authorized mention rerun", makeDelivery("created", "User", "bob", "OWNER", "Please check\n@diffotter rerun", true), ActionCommand},
		{"authorized explain", makeDelivery("created", "User", "alice", "MEMBER", "/diffotter explain f20261224120000_0123456789abcdef", true), ActionCommand},
		{"authorized why mention", makeDelivery("created", "User", "bob", "COLLABORATOR", "@diffotter why f20261224120000_0123456789abcdef", true), ActionCommand},
		{"authorized summarize", makeDelivery("created", "User", "alice", "OWNER", "/diffotter summarize", true), ActionCommand},
		{"authorized help", makeDelivery("created", "User", "alice", "MEMBER", "/diffotter help", true), ActionCommand},
		{"authorized mention help", makeDelivery("created", "User", "bob", "COLLABORATOR", "@diffotter help", true), ActionCommand},
		{"help with malformed argument ignored", makeDelivery("created", "User", "alice", "MEMBER", "/diffotter help please", true), ActionIgnore},
		{"bot help ignored", makeDelivery("created", "Bot", "renovate[bot]", "MEMBER", "/diffotter help", true), ActionIgnore},
		{"outsider help ignored", makeDelivery("created", "User", "eve", "NONE", "/diffotter help", true), ActionIgnore},
		{"explain with malformed id ignored", makeDelivery("created", "User", "alice", "MEMBER", "/diffotter explain https://evil.example", true), ActionIgnore},
		{"explain inside code fence ignored", makeDelivery("created", "User", "alice", "MEMBER", "```\n/diffotter explain abc\n```", true), ActionIgnore},
		{"summarize with argument ignored", makeDelivery("created", "User", "alice", "MEMBER", "/diffotter summarize please", true), ActionIgnore},
		{"bot ignored", makeDelivery("created", "Bot", "renovate[bot]", "CONTRIBUTOR", "/diffotter review", true), ActionIgnore},
		{"bot explain ignored", makeDelivery("created", "Bot", "renovate[bot]", "MEMBER", "/diffotter explain abc", true), ActionIgnore},
		{"outsider ignored", makeDelivery("created", "User", "eve", "NONE", "/diffotter review", true), ActionIgnore},
		{"outsider summarize ignored", makeDelivery("created", "User", "eve", "NONE", "/diffotter summarize", true), ActionIgnore},
		{"issue not pr ignored", makeDelivery("created", "User", "alice", "OWNER", "/diffotter review", false), ActionIgnore},
		{"edited ignored", makeDelivery("edited", "User", "alice", "OWNER", "/diffotter review", true), ActionIgnore},
		{"edited explain ignored", makeDelivery("edited", "User", "alice", "OWNER", "/diffotter explain abc", true), ActionIgnore},
		{"plain comment ignored", makeDelivery("created", "User", "alice", "OWNER", "looks good", true), ActionIgnore},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := PlanDelivery(tc.d)
			if err != nil {
				t.Fatalf("PlanDelivery: %v", err)
			}
			if plan.Action != tc.want {
				t.Fatalf("action = %s, want %s (reason=%s)", plan.Action, tc.want, plan.Reason)
			}
		})
	}
}

func TestIssueCommentCommandArgumentCarriedThroughPlan(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"action":       "created",
		"installation": map[string]any{"id": 7},
		"repository":   map[string]any{"id": 99, "full_name": "octo/api"},
		"issue": map[string]any{
			"number": 12, "state": "open",
			"pull_request": map[string]any{"url": "https://api.github.com/repos/o/r/pulls/12"},
		},
		"comment": map[string]any{"id": 55, "body": "/diffotter explain F20261224120000_0123456789ABCDEF", "author_association": "MEMBER"},
		"sender":  map[string]any{"login": "alice", "type": "User"},
	})
	plan, err := PlanDelivery(&Delivery{Event: "issue_comment", DeliveryID: "dlv-ic", Body: raw})
	if err != nil {
		t.Fatalf("PlanDelivery: %v", err)
	}
	if plan.Action != ActionCommand {
		t.Fatalf("action = %s, want %s (reason=%s)", plan.Action, ActionCommand, plan.Reason)
	}
	if plan.IssueComment == nil {
		t.Fatal("plan has no issue comment")
	}
	if plan.IssueComment.Command != "explain" {
		t.Fatalf("command = %q, want explain", plan.IssueComment.Command)
	}
	if plan.IssueComment.CommandArg != "f20261224120000_0123456789abcdef" {
		t.Fatalf("command arg = %q, want normalized finding id", plan.IssueComment.CommandArg)
	}
}

func TestClientRetryAndPullMetadata(t *testing.T) {
	var attempts atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"number": 42, "title": "Fix retry loop", "html_url": "https://github.com/octo/api/pull/42",
			"user":  map[string]any{"login": "alice"},
			"state": "open", "draft": false,
			"head": map[string]any{"sha": "2222222222222222222222222222222222222222", "ref": "fix/retry"},
			"base": map[string]any{"sha": "1111111111111111111111111111111111111111", "ref": "main"},
		})
	}))
	defer ts.Close()

	c := &Client{BaseURL: ts.URL, Token: func(context.Context, int64) (string, error) { return "tok", nil }}
	pull, err := c.FetchPull(context.Background(), 1, "octo", "api", 42)
	if err != nil {
		t.Fatalf("FetchPull: %v", err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("attempts = %d, want 2", attempts.Load())
	}
	if pull.Title != "Fix retry loop" || pull.Author != "alice" || pull.HeadRef != "fix/retry" || pull.BaseRef != "main" {
		t.Fatalf("unexpected pull metadata: %+v", pull)
	}
}
