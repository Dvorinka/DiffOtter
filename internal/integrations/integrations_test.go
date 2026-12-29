package integrations

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

type fakeIssueForge struct {
	calls int
	issue *forge.IssueSummary
}

func (f *fakeIssueForge) PlanDelivery(*forge.Delivery) (*forge.Plan, error) { return nil, nil }
func (f *fakeIssueForge) FetchPull(context.Context, int64, string, string, int) (*forge.PullState, error) {
	return nil, nil
}
func (f *fakeIssueForge) FetchPullPatch(context.Context, int64, string, string, int, string, string) ([]byte, error) {
	return nil, nil
}
func (f *fakeIssueForge) FetchIssue(context.Context, int64, string, string, int) (*forge.IssueSummary, error) {
	f.calls++
	return f.issue, nil
}
func (f *fakeIssueForge) ReconcileCheckRun(context.Context, forge.PublishGate, int64, string, string, int, string, string, string, string, string, string) (*forge.PublishOutcome, error) {
	return nil, nil
}
func (f *fakeIssueForge) ReconcilePullReview(context.Context, forge.PublishGate, int64, string, string, int, string, string, string, []forge.PullReviewComment) (*forge.PublishOutcome, error) {
	return nil, nil
}

func TestDisabledZeroEgress(t *testing.T) {
	never := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected outbound request when disabled: %s %s", r.Method, r.URL.Path)
	}))
	defer never.Close()

	ff := &fakeIssueForge{}
	if res, err := FetchGitIssues(context.Background(), ff, GitIssuesConfig{Enabled: false}, "Fixes #12"); err != nil || res != nil || ff.calls != 0 {
		t.Fatalf("git issues disabled called forge: res=%v err=%v calls=%d", res, err, ff.calls)
	}
	if res, err := FetchLinearIssues(context.Background(), LinearConfig{Enabled: false, Endpoint: never.URL}, "ENG-1", never.Client()); err != nil || res != nil {
		t.Fatalf("linear disabled unexpected: %v %v", res, err)
	}
	if res, err := FetchSentryErrors(context.Background(), SentryConfig{Enabled: false, BaseURL: never.URL}, []string{"a.go"}, never.Client()); err != nil || res != nil {
		t.Fatalf("sentry disabled unexpected: %v %v", res, err)
	}
	if res, err := FetchJiraIssues(context.Background(), JiraConfig{Enabled: false, BaseURL: never.URL}, "PROJ-1", never.Client()); err != nil || res != nil {
		t.Fatalf("jira disabled unexpected: %v %v", res, err)
	}
}

func TestSSRFRedirectSizeCapAndRedaction(t *testing.T) {
	for _, bad := range []string{
		"http://169.254.169.254/latest/meta-data",
		"http://example.com/api",
		"https://user:pass@example.com/api",
		"https://example.com/api?token=abc",
		"ftp://example.com/api",
	} {
		if _, err := ValidateBaseURL(bad, false); err == nil {
			t.Errorf("ValidateBaseURL(%q) succeeded, want error", bad)
		}
	}

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("redirect target must never be contacted")
	}))
	defer target.Close()

	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redir.Close()

	secret := "sentry-test-token-01"
	if _, err := FetchSentryErrors(context.Background(), SentryConfig{
		Enabled: true, BaseURL: redir.URL, Org: "o", Project: "p", AuthToken: secret,
	}, nil, NewReadOnlyClient(DefaultTimeout)); err == nil || !strings.Contains(err.Error(), "redirect") || strings.Contains(err.Error(), secret) {
		t.Fatalf("expected redacted redirect refusal, got %v", err)
	}

	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`"` + strings.Repeat("x", MaxResponseBytes+10) + `"`))
	}))
	defer big.Close()
	if _, err := FetchSentryErrors(context.Background(), SentryConfig{
		Enabled: true, BaseURL: big.URL, Org: "o", Project: "p", AuthToken: secret,
	}, nil, NewReadOnlyClient(DefaultTimeout)); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected oversized response error, got %v", err)
	}

	unauth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("raw-secret-upstream-body-" + secret))
	}))
	defer unauth.Close()
	if _, err := FetchSentryErrors(context.Background(), SentryConfig{
		Enabled: true, BaseURL: unauth.URL, Org: "o", Project: "p", AuthToken: secret,
	}, nil, NewReadOnlyClient(DefaultTimeout)); err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "raw-secret-upstream-body") {
		t.Fatalf("expected redacted 401 error, got %v", err)
	}
}

func TestLoopbackConnectorsAndAcceptanceEvaluation(t *testing.T) {
	// Git Issues.
	ff := &fakeIssueForge{issue: &forge.IssueSummary{
		Number:      42,
		Title:       "Add webhook timeout",
		State:       "open",
		BodyExcerpt: "- [ ] Enforce 30s timeout on http.Client\n- [ ] Keep TLS verification enabled\n",
	}}
	gIssues, err := FetchGitIssues(context.Background(), ff, GitIssuesConfig{Enabled: true, Owner: "octo", Repo: "pay"}, "Fixes #42")
	if err != nil || len(gIssues) != 1 || len(gIssues[0].Criteria) != 2 {
		t.Fatalf("FetchGitIssues = %+v err=%v", gIssues, err)
	}

	// Linear GraphQL.
	linearSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("expected POST GraphQL, got %s", r.Method)
		}
		var body struct {
			Query string `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if strings.Contains(strings.ToLower(body.Query), "mutation") {
			t.Fatalf("read-only connector sent mutation: %s", body.Query)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"issue": map[string]any{
					"identifier":  "ENG-12",
					"title":       "Retry jitter",
					"description": "## Acceptance Criteria\n- Add exponential backoff jitter\n",
					"url":         "https://linear.example/ENG-12",
					"state":       map[string]string{"name": "In Progress"},
				},
			},
		})
	}))
	defer linearSrv.Close()
	lIssues, err := FetchLinearIssues(context.Background(), LinearConfig{
		Enabled: true, Endpoint: linearSrv.URL, APIKey: "linear-test-token-01", TeamKey: "ENG",
	}, "Relates to ENG-12", NewReadOnlyClient(DefaultTimeout))
	if err != nil || len(lIssues) != 1 || lIssues[0].Key != "ENG-12" || len(lIssues[0].Criteria) != 1 {
		t.Fatalf("FetchLinearIssues = %+v err=%v", lIssues, err)
	}

	// Sentry REST.
	sentrySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"id": "s1", "title": "timeout in webhook/client.go", "culprit": "internal/webhook/client.go",
			"level": "error", "count": "14", "permalink": "https://sentry.example/s1",
		}})
	}))
	defer sentrySrv.Close()
	sErrs, err := FetchSentryErrors(context.Background(), SentryConfig{
		Enabled: true, BaseURL: sentrySrv.URL, Org: "octo", Project: "pay", AuthToken: "sentry-test-token-01",
	}, []string{"internal/webhook/client.go"}, NewReadOnlyClient(DefaultTimeout))
	if err != nil || len(sErrs) != 1 || len(sErrs[0].MatchedOn) != 1 || sErrs[0].Count != 14 {
		t.Fatalf("FetchSentryErrors = %+v err=%v", sErrs, err)
	}

	// Jira REST (ADF description).
	jiraSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"key": "PAY-7",
			"fields": map[string]any{
				"summary": "Fix rounding precision",
				"status":  map[string]string{"name": "Open"},
				"description": map[string]any{
					"type": "doc",
					"content": []any{
						map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "- [ ] Preserve negative cents in RoundCents"}}},
					},
				},
			},
		})
	}))
	defer jiraSrv.Close()
	jIssues, err := FetchJiraIssues(context.Background(), JiraConfig{
		Enabled: true, BaseURL: jiraSrv.URL, ProjectKey: "PAY", APIToken: "jira-test-token-01",
	}, "PAY-7", NewReadOnlyClient(DefaultTimeout))
	if err != nil || len(jIssues) != 1 || jIssues[0].Key != "PAY-7" || len(jIssues[0].Criteria) != 1 {
		t.Fatalf("FetchJiraIssues = %+v err=%v", jIssues, err)
	}

	// Acceptance evaluator: met, partial, missing, no_criteria.
	met := EvaluateDeliveredAsAsked(AcceptanceInput{
		Issue:     IssueContext{Provider: "git_issues", Key: "#42", Criteria: []string{"Enforce 30s timeout on http.Client"}},
		PRTitle:   "Add 30s HTTP timeout",
		PatchText: "+return &http.Client{Timeout: 30 * time.Second}\n",
	})
	if met.Status != "met" || met.Passed != 1 || met.Checked != 1 {
		t.Fatalf("expected met, got %+v", met)
	}
	partial := EvaluateDeliveredAsAsked(AcceptanceInput{
		Issue:     gIssues[0],
		PRTitle:   "Add 30s timeout",
		PatchText: "+return &http.Client{Timeout: 30 * time.Second}\n",
	})
	if partial.Status != "partial" || partial.Passed != 1 || partial.Checked != 2 {
		t.Fatalf("expected partial, got %+v", partial)
	}
	missing := EvaluateDeliveredAsAsked(AcceptanceInput{
		Issue:     IssueContext{Provider: "jira", Key: "PAY-7", Criteria: []string{"Migrate database schema index"}},
		PRTitle:   "Update README typo",
		PatchText: "+fixed spelling\n",
	})
	if missing.Status != "missing" || missing.Passed != 0 {
		t.Fatalf("expected missing, got %+v", missing)
	}
	none := EvaluateDeliveredAsAsked(AcceptanceInput{Issue: IssueContext{Provider: "linear", Key: "ENG-1"}})
	if none.Status != "no_criteria" {
		t.Fatalf("expected no_criteria, got %+v", none)
	}
}
