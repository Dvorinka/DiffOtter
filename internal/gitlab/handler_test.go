package gitlab

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

type fakeStore struct {
	mu         sync.Mutex
	deliveries []*forge.Delivery
	fail       bool
}

func (s *fakeStore) Record(_ context.Context, d *forge.Delivery) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return false, errFakeStore
	}
	for _, existing := range s.deliveries {
		if existing.DeliveryID == d.DeliveryID {
			return true, nil
		}
	}
	s.deliveries = append(s.deliveries, d)
	return false, nil
}

type fakeStoreError struct{}

func (e fakeStoreError) Error() string { return "store unavailable" }

var errFakeStore = fakeStoreError{}

func newMRRequest(token, event, deliveryID, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/gitlab", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(TokenHeader, token)
	req.Header.Set(EventHeader, event)
	req.Header.Set(DeliveryHeader, deliveryID)
	return req
}

func TestHandlerAcceptsValidDelivery(t *testing.T) {
	store := &fakeStore{}
	h := &Handler{Secret: []byte("secret-token"), Store: store}
	req := newMRRequest("secret-token", "Merge Request Hook", "uuid-1", validMRPayload)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusAccepted, rec.Body.String())
	}
	var resp handlerResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Status != "accepted" {
		t.Errorf("status = %q, want %q", resp.Status, "accepted")
	}
	if resp.DeliveryID != "uuid-1" {
		t.Errorf("deliveryId = %q, want %q", resp.DeliveryID, "uuid-1")
	}
	if len(store.deliveries) != 1 {
		t.Fatalf("stored deliveries = %d, want 1", len(store.deliveries))
	}
	if store.deliveries[0].Forge != Forge {
		t.Errorf("stored forge = %q, want %q", store.deliveries[0].Forge, Forge)
	}
}

func TestHandlerDuplicateDelivery(t *testing.T) {
	store := &fakeStore{}
	h := &Handler{Secret: []byte("secret-token"), Store: store}
	req := newMRRequest("secret-token", "Merge Request Hook", "uuid-1", validMRPayload)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("first status = %d, want %d", rec.Code, http.StatusAccepted)
	}
	// Same delivery ID again.
	req2 := newMRRequest("secret-token", "Merge Request Hook", "uuid-1", validMRPayload)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("duplicate status = %d, want %d", rec2.Code, http.StatusOK)
	}
	var resp handlerResponse
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Status != "duplicate" {
		t.Errorf("status = %q, want %q", resp.Status, "duplicate")
	}
	if len(store.deliveries) != 1 {
		t.Fatalf("stored deliveries = %d, want 1 (deduplicated)", len(store.deliveries))
	}
}

func TestHandlerRejectsInvalidToken(t *testing.T) {
	store := &fakeStore{}
	h := &Handler{Secret: []byte("secret-token"), Store: store}
	req := newMRRequest("wrong-token", "Merge Request Hook", "uuid-1", validMRPayload)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	if len(store.deliveries) != 0 {
		t.Fatalf("stored deliveries = %d, want 0", len(store.deliveries))
	}
}

func TestHandlerRejectsMissingToken(t *testing.T) {
	store := &fakeStore{}
	h := &Handler{Secret: []byte("secret-token"), Store: store}
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/gitlab", strings.NewReader(validMRPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(EventHeader, "Merge Request Hook")
	req.Header.Set(DeliveryHeader, "uuid-1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestHandlerRejectsMissingEvent(t *testing.T) {
	store := &fakeStore{}
	h := &Handler{Secret: []byte("secret-token"), Store: store}
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/gitlab", strings.NewReader(validMRPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(TokenHeader, "secret-token")
	req.Header.Set(DeliveryHeader, "uuid-1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestHandlerRejectsMissingDelivery(t *testing.T) {
	store := &fakeStore{}
	h := &Handler{Secret: []byte("secret-token"), Store: store}
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/gitlab", strings.NewReader(validMRPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(TokenHeader, "secret-token")
	req.Header.Set(EventHeader, "Merge Request Hook")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestHandlerRejectsNonPost(t *testing.T) {
	store := &fakeStore{}
	h := &Handler{Secret: []byte("secret-token"), Store: store}
	req := httptest.NewRequest(http.MethodGet, "/v1/hooks/gitlab", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestHandlerRejectsNonJSON(t *testing.T) {
	store := &fakeStore{}
	h := &Handler{Secret: []byte("secret-token"), Store: store}
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/gitlab", strings.NewReader(validMRPayload))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set(TokenHeader, "secret-token")
	req.Header.Set(EventHeader, "Merge Request Hook")
	req.Header.Set(DeliveryHeader, "uuid-1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestHandlerRejectsInvalidJSON(t *testing.T) {
	store := &fakeStore{}
	h := &Handler{Secret: []byte("secret-token"), Store: store}
	req := newMRRequest("secret-token", "Merge Request Hook", "uuid-1", "{not json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestHandlerRejectsOversizedPayload(t *testing.T) {
	store := &fakeStore{}
	h := &Handler{Secret: []byte("secret-token"), MaxBytes: 10, Store: store}
	req := newMRRequest("secret-token", "Merge Request Hook", "uuid-1", validMRPayload)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
	}
}

func TestHandlerStoreFailure(t *testing.T) {
	store := &fakeStore{fail: true}
	h := &Handler{Secret: []byte("secret-token"), Store: store}
	req := newMRRequest("secret-token", "Merge Request Hook", "uuid-1", validMRPayload)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

func TestHandlerMissingSecret(t *testing.T) {
	store := &fakeStore{}
	h := &Handler{Store: store}
	req := newMRRequest("secret-token", "Merge Request Hook", "uuid-1", validMRPayload)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandlerNilStore(t *testing.T) {
	h := &Handler{Secret: []byte("secret-token")}
	req := newMRRequest("secret-token", "Merge Request Hook", "uuid-1", validMRPayload)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}
