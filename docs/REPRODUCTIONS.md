# Historical defect reproductions (fixed after v1.0.0)

All five defects below were reproduced at `9b57474` (application code identical to `v1.0.0`) on 2026-12-23 in a scratch copy against disposable PostgreSQL 17, and are now **fixed** in source with permanent regression tests. This file is kept as historical context for the v1.0.0 -> v2.0.0 hardening slices and is no longer an open-defect list.

| Test | Observed at `9b57474` | Status | Owning slice |
| --- | --- | --- | --- |
| `TestReproStaleClaimCannotFinishReplacement` | `stale owner finished replacement claim: err=<nil> state=done` | Fixed (`TestStoreDurableStaleClaimFenced` in [durable_test.go](../internal/store/postgres/durable_test.go)) | [R02-04c](COMPLETION.md#r02-04c-worker-claim-ownership) |
| `TestReproInterruptedClaimsReachDead` | `after 6 interrupted claims state=claimed attempts=6, want dead at 3` | Fixed (`TestStoreDurableInterruptedClaimsReachDead` in [durable_test.go](../internal/store/postgres/durable_test.go)) | [R02-04c](COMPLETION.md#r02-04c-worker-claim-ownership) |
| `TestReproFetchOutageKeepsDeliveryRetryable` | `state=done after outage, want pending; exit=0` | Fixed (`TestWorkerPostgresFetchOutageKeepsDeliveryRetryable` in [durable_worker_test.go](../internal/cli/durable_worker_test.go)) | [R02-04d](COMPLETION.md#r02-04d-lost-delivery-outcomes) |
| `TestReproPullRequestBeforeInstallation` | `state=done before installation arrives, want pending; exit=0` | Fixed (`TestWorkerPostgresPullRequestBeforeInstallation` in [durable_worker_test.go](../internal/cli/durable_worker_test.go)) | [R02-04d](COMPLETION.md#r02-04d-lost-delivery-outcomes) |
| `TestReproReviewMarkerBeyondFirstPage` | `creates=1`, a second review was posted | Fixed (`TestPublishReviewMarkerBeyondFirstPage` in [publish_test.go](../internal/github/publish_test.go)) | [R04-02a](COMPLETION.md#r04-02a-durable-publication) |

## How to use them

1. Start a [disposable Postgres](OPERATIONS.md#start-a-disposable-postgres-without-root) and export its `DIFFOTTER_TEST_DSN`. Without it the first four tests can skip, and a skip proves nothing.
2. Paste only the block for your slice into the file named above it. Run `go test <package> -run Repro -count=1 -v` and confirm the failure message in the table.
3. Fix the code. When the slice changes a store signature, update the call in the test to the new signature. Keep the assertion.
4. Rename `TestRepro...` to a permanent name, move it beside the related tests, and delete the `repro_test.go` file.

## Store claims

File: `internal/store/postgres/repro_test.go`

```go
package postgres

import (
	"context"
	"testing"
	"time"
)

func TestReproStaleClaimCannotFinishReplacement(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	recordDurableDelivery(t, s, "lease-lost")
	first, err := s.ClaimDeliveries(ctx, 1, time.Minute)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim = %v, %v", first, err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE deliveries SET claimed_at = now() - interval '10 minutes'`); err != nil {
		t.Fatal(err)
	}
	if second, err := s.ClaimDeliveries(ctx, 1, time.Minute); err != nil || len(second) != 1 {
		t.Fatalf("second claim = %v, %v", second, err)
	}
	err = s.MarkDeliveryDone(ctx, first[0].ID)
	got, _ := s.GetDelivery(ctx, first[0].ID)
	if err == nil || got.WorkState != "claimed" {
		t.Fatalf("stale owner finished replacement claim: err=%v state=%s", err, got.WorkState)
	}
}

func TestReproInterruptedClaimsReachDead(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	recordDurableDelivery(t, s, "poison")
	for i := 0; i < 6; i++ {
		if _, err := s.ClaimDeliveries(ctx, 1, time.Minute); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE deliveries SET claimed_at = now() - interval '10 minutes' WHERE work_state='claimed'`); err != nil {
			t.Fatal(err)
		}
	}
	var state string
	var attempts int
	if err := s.db.QueryRowContext(ctx, `SELECT work_state, attempts FROM deliveries`).Scan(&state, &attempts); err != nil {
		t.Fatal(err)
	}
	if state != "dead" || attempts > 3 {
		t.Fatalf("after 6 interrupted claims state=%s attempts=%d, want dead at 3", state, attempts)
	}
}
```

## Worker outcomes

File: `internal/cli/repro_test.go`

```go
package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

const reproBase = "1111111111111111111111111111111111111111"
const reproHead = "2222222222222222222222222222222222222222"

func reproState(t *testing.T, ds []*store.Delivery, id string) string {
	t.Helper()
	for _, d := range ds {
		if d.DeliveryID == id {
			return string(d.WorkState)
		}
	}
	t.Fatalf("delivery %s missing", id)
	return ""
}

func TestReproFetchOutageKeepsDeliveryRetryable(t *testing.T) {
	pg, dsn := openTestPostgres(t)
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	t.Cleanup(srv.Close)
	t.Setenv("DIFFOTTER_GITHUB_TOKEN", "fake-token")
	t.Setenv("DIFFOTTER_GITHUB_API_URL", srv.URL)
	recordInstallationEvent(t, pg, ctx, "outage-install", 99, "created", "octo-org", "selected", fullInstallationPermissions, []int64{777})
	if _, err := pg.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: "outage-pr", Body: prPullPayload(99, 777, 42, reproBase, reproHead)}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", dsn)
	ds, _ := pg.ListDeliveries(ctx)
	if got := reproState(t, ds, "outage-pr"); got != "pending" {
		t.Fatalf("state=%s after outage, want pending; exit=%d\n%s\n%s", got, code, out, errOut)
	}
}

func TestReproPullRequestBeforeInstallation(t *testing.T) {
	pg, dsn := openTestPostgres(t)
	ctx := context.Background()
	if _, err := pg.RecordDelivery(ctx, &store.Delivery{Event: "pull_request", DeliveryID: "early-pr", Body: prPullPayload(99, 777, 42, reproBase, reproHead)}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, t.TempDir(), "worker", "--dsn", dsn)
	ds, _ := pg.ListDeliveries(ctx)
	if got := reproState(t, ds, "early-pr"); got != "pending" {
		t.Fatalf("state=%s before installation arrives, want pending; exit=%d\n%s\n%s", got, code, out, errOut)
	}
}
```

## Publisher pagination

File: `internal/github/repro_test.go`

```go
package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestReproReviewMarkerBeyondFirstPage(t *testing.T) {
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
	if creates.Load() != 0 || !out.Reconciled {
		t.Fatalf("creates=%d outcome=%+v, want the existing review 901 reused", creates.Load(), out)
	}
}
```
