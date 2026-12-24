package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// replyFake is a loopback GitHub API fake counting comment writes and
// serving pull state plus paginated issue comments.
type replyFake struct {
	mu           sync.Mutex
	headSHA      string
	state        string
	draft        bool
	comments     []IssueComment
	postCount    int
	getCount     int
	failPostWith int
	lastPostBody string
}

func (f *replyFake) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.URL.Path == "/repos/octo/api/pulls/12" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number": 12, "state": f.state, "draft": f.draft,
				"head": map[string]any{"sha": f.headSHA, "ref": "feature"},
				"base": map[string]any{"sha": strings.Repeat("1", 40), "ref": "main"},
			})
		case r.URL.Path == "/repos/octo/api/issues/12/comments" && r.Method == http.MethodGet:
			f.getCount++
			page := r.URL.Query().Get("page")
			if page == "" || page == "1" {
				// First page full at 100 items so pagination is exercised.
				full := make([]IssueComment, 100)
				for i := range full {
					full[i] = IssueComment{ID: int64(i + 1), Body: "noise"}
				}
				_ = json.NewEncoder(w).Encode(full)
				return
			}
			_ = json.NewEncoder(w).Encode(f.comments)
		case r.URL.Path == "/repos/octo/api/issues/12/comments" && r.Method == http.MethodPost:
			if f.failPostWith != 0 {
				w.WriteHeader(f.failPostWith)
				return
			}
			var req issueCommentRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			f.postCount++
			f.lastPostBody = req.Body
			comment := IssueComment{ID: 9000 + int64(f.postCount), Body: req.Body, HTMLURL: "https://example.test/comment/1"}
			f.comments = append(f.comments, comment)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(comment)
		default:
			http.NotFound(w, r)
		}
	})
}

func newReplyClient(f *replyFake) (*Client, *httptest.Server) {
	srv := httptest.NewServer(f.handler())
	c := &Client{BaseURL: srv.URL, Token: func(context.Context, int64) (string, error) { return "tok", nil }}
	return c, srv
}

func openReplyGate() forge.PublishGate {
	return forge.PublishGate{
		GlobalEnabled: true,
		RepoEnabled:   true,
		Permissions:   map[string]string{"issues": "write", "pull_requests": "read"},
	}
}

const replyTestHead = "2222222222222222222222222222222222222222"

func TestReconcileIssueCommentPostsExactlyOnce(t *testing.T) {
	f := &replyFake{headSHA: replyTestHead, state: "open"}
	c, srv := newReplyClient(f)
	defer srv.Close()
	marker := forge.CommandReplyMarker(55, "explain", replyTestHead, "fabc123")
	body := "DiffOtter explain reply"

	outcome, err := c.ReconcileIssueComment(context.Background(), openReplyGate(), 7, "octo", "api", 12, replyTestHead, marker, body)
	if err != nil {
		t.Fatalf("ReconcileIssueComment: %v", err)
	}
	if outcome.Reconciled {
		t.Fatal("first post must not be reconciled")
	}
	if !strings.Contains(f.lastPostBody, marker) {
		t.Fatalf("posted body missing marker:\n%s", f.lastPostBody)
	}
	if !strings.Contains(f.lastPostBody, body) {
		t.Fatalf("posted body missing reply text:\n%s", f.lastPostBody)
	}

	// Redelivery with the same marker reconciles instead of duplicating,
	// even though the marker sits on page two of the comment list.
	outcome2, err := c.ReconcileIssueComment(context.Background(), openReplyGate(), 7, "octo", "api", 12, replyTestHead, marker, body)
	if err != nil {
		t.Fatalf("second ReconcileIssueComment: %v", err)
	}
	if !outcome2.Reconciled {
		t.Fatal("second call must reconcile the existing comment")
	}
	if f.postCount != 1 {
		t.Fatalf("post count = %d, want exactly 1", f.postCount)
	}
	if outcome2.ExternalID != outcome.ExternalID {
		t.Fatalf("reconciled external ID %q != posted %q", outcome2.ExternalID, outcome.ExternalID)
	}
}

func TestReconcileIssueCommentGateDisabledWritesNothing(t *testing.T) {
	cases := []struct {
		name string
		gate forge.PublishGate
		want error
	}{
		{"global off", forge.PublishGate{GlobalEnabled: false, RepoEnabled: true, Permissions: map[string]string{"issues": "write"}}, forge.ErrPublishDisabled},
		{"repo off", forge.PublishGate{GlobalEnabled: true, RepoEnabled: false, Permissions: map[string]string{"issues": "write"}}, forge.ErrPublishDisabled},
		{"no write permission", forge.PublishGate{GlobalEnabled: true, RepoEnabled: true, Permissions: map[string]string{"issues": "read", "pull_requests": "read"}}, forge.ErrMissingWritePermission},
		{"no permissions recorded", forge.PublishGate{GlobalEnabled: true, RepoEnabled: true}, forge.ErrMissingWritePermission},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &replyFake{headSHA: replyTestHead, state: "open"}
			c, srv := newReplyClient(f)
			defer srv.Close()
			_, err := c.ReconcileIssueComment(context.Background(), tc.gate, 7, "octo", "api", 12, replyTestHead, "<!-- m -->", "body")
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if f.postCount != 0 || f.getCount != 0 {
				t.Fatalf("gate refusal must make zero requests, got posts=%d gets=%d", f.postCount, f.getCount)
			}
		})
	}
}

func TestReconcileIssueCommentPullRequestsWriteAccepted(t *testing.T) {
	f := &replyFake{headSHA: replyTestHead, state: "open"}
	c, srv := newReplyClient(f)
	defer srv.Close()
	gate := forge.PublishGate{
		GlobalEnabled: true,
		RepoEnabled:   true,
		Permissions:   map[string]string{"pull_requests": "write"},
	}
	if _, err := c.ReconcileIssueComment(context.Background(), gate, 7, "octo", "api", 12, replyTestHead, "<!-- m -->", "body"); err != nil {
		t.Fatalf("pull_requests write must be accepted: %v", err)
	}
	if f.postCount != 1 {
		t.Fatalf("post count = %d, want 1", f.postCount)
	}
}

func TestReconcileIssueCommentStaleHeadAndClosedRefused(t *testing.T) {
	cases := []struct {
		name  string
		head  string
		state string
		draft bool
	}{
		{"head moved", "3333333333333333333333333333333333333333", "open", false},
		{"closed", replyTestHead, "closed", false},
		{"draft", replyTestHead, "open", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &replyFake{headSHA: tc.head, state: tc.state, draft: tc.draft}
			c, srv := newReplyClient(f)
			defer srv.Close()
			_, err := c.ReconcileIssueComment(context.Background(), openReplyGate(), 7, "octo", "api", 12, replyTestHead, "<!-- m -->", "body")
			if !errors.Is(err, forge.ErrHeadSuperseded) {
				t.Fatalf("error = %v, want ErrHeadSuperseded", err)
			}
			if f.postCount != 0 {
				t.Fatalf("post count = %d, want 0", f.postCount)
			}
		})
	}
}

func TestReconcileIssueCommentAmbiguousWriteOutcome(t *testing.T) {
	f := &replyFake{headSHA: replyTestHead, state: "open", failPostWith: http.StatusBadGateway}
	c, srv := newReplyClient(f)
	defer srv.Close()
	_, err := c.ReconcileIssueComment(context.Background(), openReplyGate(), 7, "octo", "api", 12, replyTestHead, "<!-- m -->", "body")
	if !errors.Is(err, forge.ErrWriteOutcomeUnknown) {
		t.Fatalf("error = %v, want ErrWriteOutcomeUnknown", err)
	}

	// A 4xx after the write attempt is a definite refusal, not unknown.
	f.mu.Lock()
	f.failPostWith = http.StatusForbidden
	f.mu.Unlock()
	_, err = c.ReconcileIssueComment(context.Background(), openReplyGate(), 7, "octo", "api", 12, replyTestHead, "<!-- m2 -->", "body")
	if !errors.Is(err, forge.ErrWriteOutcomeUnknown) {
		t.Fatalf("error = %v, want wrapped ErrWriteOutcomeUnknown", err)
	}
	var statusErr *forge.StatusError
	if !errors.As(err, &statusErr) || statusErr.Code != http.StatusForbidden {
		t.Fatalf("error = %v, want status 403 preserved", err)
	}
}

func TestCommandReplyMarkerBoundedAndStable(t *testing.T) {
	marker := forge.CommandReplyMarker(55, "explain", replyTestHead, "f20261224120000_0123456789abcdef")
	want := "<!-- diffotter:cmd=55:explain:222222222222:f=f20261224120000_0123456789abcdef -->"
	if marker != want {
		t.Fatalf("marker = %q, want %q", marker, want)
	}
	if again := forge.CommandReplyMarker(55, "explain", replyTestHead, "f20261224120000_0123456789abcdef"); again != marker {
		t.Fatal("marker must be deterministic")
	}
	if other := forge.CommandReplyMarker(56, "explain", replyTestHead, "f20261224120000_0123456789abcdef"); other == marker {
		t.Fatal("different comment IDs must produce different markers")
	}
	if noFinding := forge.CommandReplyMarker(55, "summarize", replyTestHead, ""); strings.Contains(noFinding, ":f=") {
		t.Fatalf("summarize marker must omit the finding segment: %q", noFinding)
	}
}
