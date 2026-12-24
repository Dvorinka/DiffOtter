package bitbucket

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
}

func (s *fakeStore) Record(ctx context.Context, delivery *forge.Delivery) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.deliveries {
		if d.DeliveryID == delivery.DeliveryID {
			return true, nil
		}
	}
	s.deliveries = append(s.deliveries, delivery)
	return false, nil
}

func TestHandlerAccept(t *testing.T) {
	secret := []byte("test-secret")
	store := &fakeStore{}
	h := &Handler{Secret: secret, Store: store}
	req := newBitbucketRequest(secret, "pullrequest:created", "uuid-accept", testPRPayload)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusAccepted, rec.Body.String())
	}
	var resp handlerResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Status != "accepted" {
		t.Errorf("Status = %q, want %q", resp.Status, "accepted")
	}
	if resp.DeliveryID != "uuid-accept" {
		t.Errorf("DeliveryID = %q, want %q", resp.DeliveryID, "uuid-accept")
	}
}

func TestHandlerDuplicate(t *testing.T) {
	secret := []byte("test-secret")
	store := &fakeStore{}
	h := &Handler{Secret: secret, Store: store}
	req1 := newBitbucketRequest(secret, "pullrequest:created", "uuid-dup", testPRPayload)
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusAccepted {
		t.Fatalf("first status = %d, want %d", rec1.Code, http.StatusAccepted)
	}
	req2 := newBitbucketRequest(secret, "pullrequest:created", "uuid-dup", testPRPayload)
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
		t.Errorf("Status = %q, want %q", resp.Status, "duplicate")
	}
}

func TestHandlerRejectBadSignature(t *testing.T) {
	secret := []byte("test-secret")
	store := &fakeStore{}
	h := &Handler{Secret: secret, Store: store}
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/bitbucket", strings.NewReader(testPRPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(EventHeader, "pullrequest:created")
	req.Header.Set(DeliveryHeader, "uuid-bad")
	req.Header.Set(SignatureHeader, signBody([]byte("wrong"), []byte(testPRPayload)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestHandlerRejectMissingSecret(t *testing.T) {
	store := &fakeStore{}
	h := &Handler{Secret: nil, Store: store}
	req := newBitbucketRequest([]byte("secret"), "pullrequest:created", "uuid", testPRPayload)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandlerMethodNotAllowed(t *testing.T) {
	secret := []byte("test-secret")
	store := &fakeStore{}
	h := &Handler{Secret: secret, Store: store}
	req := httptest.NewRequest(http.MethodGet, "/v1/hooks/bitbucket", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestHandlerPayloadTooLarge(t *testing.T) {
	secret := []byte("test-secret")
	store := &fakeStore{}
	h := &Handler{Secret: secret, MaxBytes: 10, Store: store}
	req := newBitbucketRequest(secret, "pullrequest:created", "uuid-large", testPRPayload)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
	}
}
