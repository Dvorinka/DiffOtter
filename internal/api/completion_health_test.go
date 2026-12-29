package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func TestCompletionHealthAndFullRerun(t *testing.T) {
	ms := NewDemoStore()
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", Workspace: "shadow", Version: "2.3.1"}))
	called := 0
	srv.rerunProviderFn = func(ctx context.Context, repo *store.Repository, snap *store.Snapshot, run *store.Run, pol *policy.Policy, source string) error {
		called++
		return ms.CompleteRun(ctx, run.ID, review.StateCompleted, review.VerdictClean, review.Coverage{FilesSeen: 1, FilesAnalyzed: 1}, nil, nil, nil, nil, nil, nil, nil)
	}
	mux := http.NewServeMux()
	srv.Mux(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/workspace/completion-health?workspace=shadow", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("completion-health status %d: %s", rec.Code, rec.Body.String())
	}
	var health store.CompletionHealth
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatalf("unmarshal completion health: %v", err)
	}
	if health.Total == 0 {
		t.Fatalf("expected demo completion health total > 0, got %+v", health)
	}

	repos, _ := ms.ListRepositories(context.Background(), "")
	var snapID store.ID
	for _, r := range repos {
		snaps, _ := ms.ListSnapshots(context.Background(), r.ID)
		for _, s := range snaps {
			if s.Complete {
				snapID = s.ID
				break
			}
		}
		if snapID != "" {
			break
		}
	}
	if snapID == "" {
		t.Fatal("no complete snapshot in demo store")
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/snapshots/"+string(snapID)+"/runs", bytes.NewBufferString(`{"mode":"full"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("full rerun status %d: %s", rec.Code, rec.Body.String())
	}
	if called != 1 {
		t.Fatalf("expected full rerun provider hook to be called once, got %d", called)
	}

	badReq := httptest.NewRequest(http.MethodPost, "/v1/snapshots/"+string(snapID)+"/runs", bytes.NewBufferString(`{"mode":"invalid"}`))
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid mode, got %d", badRec.Code)
	}
}
