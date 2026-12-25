package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSCIMCredentialIsolation(t *testing.T) {
	operatorToken := strings.Repeat("o", 32)
	scimToken := strings.Repeat("s", 32)
	srv := New(NewMemStore(), WithAPIToken(operatorToken), WithTeamMode(true), WithSCIMToken(scimToken))
	mux := http.NewServeMux()
	srv.Mux(mux)

	for _, token := range []string{"", operatorToken} {
		req := httptest.NewRequest(http.MethodGet, "/scim/v2/ServiceProviderConfig", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("SCIM with operator or missing token = %d, want 401", rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/scim/v2/ServiceProviderConfig", nil)
	req.Header.Set("Authorization", "Bearer "+scimToken)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("SCIM discovery = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/scim+json") {
		t.Fatalf("SCIM content type = %q", got)
	}

	req = httptest.NewRequest(http.MethodGet, "/v1/meta", nil)
	req.Header.Set("Authorization", "Bearer "+scimToken)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("normal route with SCIM token = %d, want 401", rec.Code)
	}
}
