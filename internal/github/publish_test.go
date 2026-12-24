package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPublishGateFailsClosedWithoutHTTPCalls(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	client := testClient(srv.URL)
	ctx := context.Background()

	// Shadow mode default: both off.
	_, err := client.ReconcileCheckRun(ctx, PublishGate{
		GlobalEnabled: false,
		RepoEnabled:   false,
		Permissions:   map[string]string{"checks": "write"},
	}, 99, "octo", "example", 42, "run_1", testHeadSHA, "DiffOtter", "Review", "summary", "neutral")
	if !errors.Is(err, ErrPublishDisabled) {
		t.Fatalf("err = %v, want ErrPublishDisabled", err)
	}

	// Global on, repo opt-in off.
	_, err = client.ReconcilePullReview(ctx, PublishGate{
		GlobalEnabled: true,
		RepoEnabled:   false,
		Permissions:   map[string]string{"pull_requests": "write"},
	}, 99, "octo", "example", 42, "run_1", testHeadSHA, "summary", nil)
	if !errors.Is(err, ErrPublishDisabled) {
		t.Fatalf("err = %v, want ErrPublishDisabled", err)
	}

	// Both on, missing write permission.
	_, err = client.ReconcileCheckRun(ctx, PublishGate{
		GlobalEnabled: true,
		RepoEnabled:   true,
		Permissions:   map[string]string{"checks": "read"},
	}, 99, "octo", "example", 42, "run_1", testHeadSHA, "DiffOtter", "Review", "summary", "neutral")
	if !errors.Is(err, ErrMissingWritePermission) {
		t.Fatalf("err = %v, want ErrMissingWritePermission", err)
	}

	_, err = client.ReconcilePullReview(ctx, PublishGate{
		GlobalEnabled: true,
		RepoEnabled:   true,
		Permissions:   map[string]string{"pull_requests": "read"},
	}, 99, "octo", "example", 42, "run_1", testHeadSHA, "summary", nil)
	if !errors.Is(err, ErrMissingWritePermission) {
		t.Fatalf("err = %v, want ErrMissingWritePermission", err)
	}

	if calls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls when gated, got %d", calls.Load())
	}
}

func TestPublishRefusesSupersededHeadClosedAndDraft(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{"head superseded", `{"number":42,"state":"open","draft":false,"head":{"sha":"3333333333333333333333333333333333333333"},"base":{"sha":"1111111111111111111111111111111111111111"}}`},
		{"closed", `{"number":42,"state":"closed","draft":false,"head":{"sha":"2222222222222222222222222222222222222222"},"base":{"sha":"1111111111111111111111111111111111111111"}}`},
		{"draft", `{"number":42,"state":"open","draft":true,"head":{"sha":"2222222222222222222222222222222222222222"},"base":{"sha":"1111111111111111111111111111111111111111"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var writes atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.payload))
			})
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				writes.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			client := testClient(srv.URL)
			gate := PublishGate{GlobalEnabled: true, RepoEnabled: true, Permissions: map[string]string{"checks": "write", "pull_requests": "write"}}
			if _, err := client.ReconcileCheckRun(context.Background(), gate, 99, "octo", "example", 42, "run_1", testHeadSHA, "DiffOtter", "Review", "summary", "neutral"); !errors.Is(err, ErrHeadSuperseded) {
				t.Fatalf("err = %v, want ErrHeadSuperseded", err)
			}
			if _, err := client.ReconcilePullReview(context.Background(), gate, 99, "octo", "example", 42, "run_1", testHeadSHA, "summary", nil); !errors.Is(err, ErrHeadSuperseded) {
				t.Fatalf("err = %v, want ErrHeadSuperseded", err)
			}
			if writes.Load() != 0 {
				t.Fatalf("expected 0 write/list calls, got %d", writes.Load())
			}
		})
	}
}

func TestPublishReviewMarkerBeyondFirstPage(t *testing.T) {
	var creates atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/octo/example/pulls/42", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"number":42,"state":"open","draft":false,"head":{"sha":"` + testHeadSHA + `"},"base":{"sha":"` + testBaseSHA + `"}}`))
	})
	mux.HandleFunc("GET /repos/octo/example/pulls/42/reviews", func(w http.ResponseWriter, r *http.Request) {
		page := make([]PullReview, 0, 100)
		if r.URL.Query().Get("page") == "2" {
			page = append(page, PullReview{ID: 901, CommitID: testHeadSHA, Body: PublishMarker("run_abc", testHeadSHA)})
		} else {
			w.Header().Set("Link", `<http://`+r.Host+`/repos/octo/example/pulls/42/reviews?per_page=100&page=2>; rel="next"`)
			for i := range 100 {
				page = append(page, PullReview{ID: int64(i + 1), CommitID: testHeadSHA, Body: "human review"})
			}
		}
		_ = json.NewEncoder(w).Encode(page)
	})
	mux.HandleFunc("POST /repos/octo/example/pulls/42/reviews", func(w http.ResponseWriter, _ *http.Request) {
		creates.Add(1)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(PullReview{ID: 902})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	gate := PublishGate{GlobalEnabled: true, RepoEnabled: true, Permissions: map[string]string{"pull_requests": "write"}}
	out, err := testClient(srv.URL).ReconcilePullReview(context.Background(), gate, 99, "octo", "example", 42, "run_abc", testHeadSHA, "body", nil)
	if err != nil {
		t.Fatal(err)
	}
	if creates.Load() != 0 || !out.Reconciled || out.ExternalID != "901" {
		t.Fatalf("creates=%d outcome=%+v, want the existing review 901 reused", creates.Load(), out)
	}
}

func TestPublishCheckMarkerBeyondFirstPage(t *testing.T) {
	var creates atomic.Int32
	var updates atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/octo/example/pulls/42", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"number":42,"state":"open","draft":false,"head":{"sha":"` + testHeadSHA + `"},"base":{"sha":"` + testBaseSHA + `"}}`))
	})
	mux.HandleFunc("GET /repos/octo/example/commits/"+testHeadSHA+"/check-runs", func(w http.ResponseWriter, r *http.Request) {
		page := make([]CheckRun, 0, 100)
		if r.URL.Query().Get("page") == "2" {
			page = append(page, CheckRun{ID: 701, ExternalID: "run_abc", Output: CheckRunOutput{Summary: PublishMarker("run_abc", testHeadSHA)}})
		} else {
			for i := range 100 {
				page = append(page, CheckRun{ID: int64(i + 1), ExternalID: "other", Output: CheckRunOutput{Summary: "other"}})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"check_runs": page})
	})
	mux.HandleFunc("POST /repos/octo/example/check-runs", func(w http.ResponseWriter, _ *http.Request) {
		creates.Add(1)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(CheckRun{ID: 702})
	})
	mux.HandleFunc("PATCH /repos/octo/example/check-runs/701", func(w http.ResponseWriter, _ *http.Request) {
		updates.Add(1)
		_ = json.NewEncoder(w).Encode(CheckRun{ID: 701, HTMLURL: "https://github.com/octo/example/runs/701"})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	gate := PublishGate{GlobalEnabled: true, RepoEnabled: true, Permissions: map[string]string{"checks": "write"}}
	out, err := testClient(srv.URL).ReconcileCheckRun(context.Background(), gate, 99, "octo", "example", 42, "run_abc", testHeadSHA, "DiffOtter", "Review", "summary", "neutral")
	if err != nil {
		t.Fatal(err)
	}
	if creates.Load() != 0 || updates.Load() != 1 || !out.Reconciled || out.ExternalID != "701" {
		t.Fatalf("creates=%d updates=%d outcome=%+v, want existing check 701 updated", creates.Load(), updates.Load(), out)
	}
}

func TestReconcileCheckRunAndReviewIdempotent(t *testing.T) {
	var checkCreates, checkUpdates, reviewCreates atomic.Int32
	var storedChecks []CheckRun
	var storedReviews []PullReview

	mux := http.NewServeMux()
	mux.HandleFunc("/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"number":42,"state":"open","draft":false,"head":{"sha":"` + testHeadSHA + `"},"base":{"sha":"` + testBaseSHA + `"}}`))
	})
	mux.HandleFunc("GET /repos/octo/example/commits/"+testHeadSHA+"/check-runs", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"check_runs": storedChecks})
	})
	mux.HandleFunc("POST /repos/octo/example/check-runs", func(w http.ResponseWriter, r *http.Request) {
		checkCreates.Add(1)
		var req CheckRunRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		cr := CheckRun{
			ID: 700, Name: req.Name, HeadSHA: req.HeadSHA, Status: req.Status,
			Conclusion: req.Conclusion, ExternalID: req.ExternalID,
			HTMLURL: "https://github.com/octo/example/runs/700", Output: req.Output,
		}
		storedChecks = append(storedChecks, cr)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(cr)
	})
	mux.HandleFunc("PATCH /repos/octo/example/check-runs/700", func(w http.ResponseWriter, r *http.Request) {
		checkUpdates.Add(1)
		var req CheckRunRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		storedChecks[0].Conclusion = req.Conclusion
		storedChecks[0].Output = req.Output
		_ = json.NewEncoder(w).Encode(storedChecks[0])
	})
	mux.HandleFunc("GET /repos/octo/example/pulls/42/reviews", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(storedReviews)
	})
	mux.HandleFunc("POST /repos/octo/example/pulls/42/reviews", func(w http.ResponseWriter, r *http.Request) {
		reviewCreates.Add(1)
		var req PullReviewRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		rev := PullReview{
			ID: 901, CommitID: req.CommitID, Body: req.Body, State: "COMMENTED",
			HTMLURL: "https://github.com/octo/example/pull/42#pullrequestreview-901",
		}
		storedReviews = append(storedReviews, rev)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(rev)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := testClient(srv.URL)
	gate := PublishGate{GlobalEnabled: true, RepoEnabled: true, Permissions: map[string]string{"checks": "write", "pull_requests": "write"}}

	// First check run creates.
	out1, err := client.ReconcileCheckRun(context.Background(), gate, 99, "octo", "example", 42, "run_abc", testHeadSHA, "DiffOtter", "Shadow", "1 warning", "neutral")
	if err != nil || out1.Reconciled || out1.ExternalID != "700" || !strings.Contains(storedChecks[0].Output.Summary, PublishMarker("run_abc", testHeadSHA)) {
		t.Fatalf("first check run = (%+v, %v)", out1, err)
	}
	// Retry after ambiguous timeout updates existing instead of creating duplicate.
	out2, err := client.ReconcileCheckRun(context.Background(), gate, 99, "octo", "example", 42, "run_abc", testHeadSHA, "DiffOtter", "Shadow", "0 warnings", "success")
	if err != nil || !out2.Reconciled || out2.ExternalID != "700" {
		t.Fatalf("reconciled check run = (%+v, %v)", out2, err)
	}
	if checkCreates.Load() != 1 || checkUpdates.Load() != 1 {
		t.Fatalf("checkCreates=%d checkUpdates=%d, want 1/1", checkCreates.Load(), checkUpdates.Load())
	}

	// First PR review creates; second reconciles cleanly without duplicate post.
	rev1, err := client.ReconcilePullReview(context.Background(), gate, 99, "octo", "example", 42, "run_abc", testHeadSHA, "Advisory review", []PullReviewComment{{Path: "a.go", Line: 5, Side: "RIGHT", Body: "Check error"}})
	if err != nil || rev1.Reconciled || rev1.ExternalID != "901" {
		t.Fatalf("first review = (%+v, %v)", rev1, err)
	}
	rev2, err := client.ReconcilePullReview(context.Background(), gate, 99, "octo", "example", 42, "run_abc", testHeadSHA, "Advisory review", nil)
	if err != nil || !rev2.Reconciled || rev2.ExternalID != "901" {
		t.Fatalf("reconciled review = (%+v, %v)", rev2, err)
	}
	if reviewCreates.Load() != 1 {
		t.Fatalf("reviewCreates=%d, want 1", reviewCreates.Load())
	}
}

func TestPublishGHESBasePathAndServerHostLinks(t *testing.T) {
	var srvURL string
	checkHeaders := func(r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/api/v3/") {
			t.Errorf("request escaped GHES base path: %s", r.URL.Path)
			return false
		}
		if r.Header.Get("X-GitHub-Api-Version") != APIVersion {
			t.Errorf("%s API version = %q, want %q", r.URL.Path, r.Header.Get("X-GitHub-Api-Version"), APIVersion)
			return false
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("%s missing auth header", r.URL.Path)
			return false
		}
		return true
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v3/repos/octo/example/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		if !checkHeaders(r) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"number":42,"state":"open","draft":false,"head":{"sha":"` + testHeadSHA + `"},"base":{"sha":"` + testBaseSHA + `"}}`))
	})
	mux.HandleFunc("GET /api/v3/repos/octo/example/commits/"+testHeadSHA+"/check-runs", func(w http.ResponseWriter, r *http.Request) {
		if !checkHeaders(r) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"check_runs": []CheckRun{}})
	})
	mux.HandleFunc("POST /api/v3/repos/octo/example/check-runs", func(w http.ResponseWriter, r *http.Request) {
		if !checkHeaders(r) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var req CheckRunRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode check run: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(CheckRun{
			ID: 700, Name: req.Name, HeadSHA: req.HeadSHA, Status: req.Status,
			Conclusion: req.Conclusion, ExternalID: req.ExternalID,
			HTMLURL: srvURL + "/octo/example/runs/700", Output: req.Output,
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected GHES publish request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL

	gate := PublishGate{GlobalEnabled: true, RepoEnabled: true, Permissions: map[string]string{"checks": "write"}}
	out, err := testClient(srv.URL+"/api/v3").ReconcileCheckRun(context.Background(), gate, 99, "octo", "example", 42, "run_ghes", testHeadSHA, "DiffOtter", "GHES", "summary", "neutral")
	if err != nil {
		t.Fatalf("ReconcileCheckRun: %v", err)
	}
	if out.ExternalID != "700" || out.URL != srvURL+"/octo/example/runs/700" {
		t.Fatalf("outcome = %+v, want server-host link", out)
	}
}
